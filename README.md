# Database to REST API bridge

This project aims to provide generic REST API to perform simple CRUD operations against database backend.
Supported backends (selected per backend via `driver` property):

- `mysql` (default) - MySQL/MariaDB server
- `sqlite` - embedded [SQLite](https://sqlite.org) database (pure-Go driver [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite), no CGO needed)

### Example config

```yaml
---
server:
  api_prefix: /api/v1
  listen_address: 0.0.0.0:22001
  cors:
    allowed_origins: ["*"]
    max_age: 1200
backends:
  demo:
    create: true # default value of `create` is false
    update: true # default value of `update` is false
    delete: true # default value of `delete` is false
    dsn: "demo:demo@tcp(localhost)/demo?parseTime=true"
  demo-ro:
    dsn: "demo:demo@tcp(localhost)/demo?parseTime=true"

```

### Embedded database (SQLite)

```yaml
---
backends:
  local:
    driver: sqlite
    # path to database file, created when it does not exist.
    # Pragmas can be passed as query parameters, WAL mode and busy timeout are recommended
    # when there are concurrent writers.
    dsn: "file:/var/lib/db2rest/local.db?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
    create: true
    update: true
    delete: true
    # optional, can be used to bootstrap schema
    init_queries:
      - CREATE TABLE IF NOT EXISTS note (id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT NOT NULL, created DATETIME)
  scratch:
    driver: sqlite
    # in-memory database, content is lost when process exits
    dsn: ":memory:"
```

Notes:

- every connection to in-memory database (`:memory:`) gets its own private database,
  so when `max_open_connections` is not set, it defaults to `1` for such DSN.
  Avoid setting `conn_max_lifetime`/`conn_max_idle_time` for in-memory database, as closing connection discards data.
- Use column types `DATETIME`, `DATE` or `TIMESTAMP` for date/time values and `BLOB` for binary data (base64-encoded in JSON),
  same as with MySQL.
- Constraint violations are mapped to HTTP status codes (unique/primary/foreign key - `409`, not null/check - `400`).

## Transactions

Multiple create/update/delete operations can be executed in single database transaction:
either all of them succeed, or none of them has any effect.
Transactions are disabled by default and are enabled per backend:

```yaml
backends:
  demo:
    dsn: "demo:demo@tcp(localhost)/demo?parseTime=true"
    create: true
    update: true
    delete: true
    tx: true            # allow execution of transaction templates
    tx_arbitrary: true  # also allow callers to submit their own transactions (requires tx)
transaction_templates:
  delete_country_with_cities:
    vars:
      id: {}            # {} or null = no default value, caller must provide it
      reason: cleanup   # any other value is default, caller can override it
    operations:
      - type: DELETE
        entity: city
        filter:
          simple: {name: country_id, op: '=', val: '{{ .id }}'}
      - type: DELETE
        entity: country
        filter:
          simple: {name: id, op: '=', val: '{{ .id }}'}
```

| Endpoint                                  | Requires             | Body                                         |
|-------------------------------------------|----------------------|----------------------------------------------|
| `POST /{backend}/_transaction/{template}` | `tx`                 | variables, e.g. `{"id": 42}` (can be empty)  |
| `POST /{backend}/_transaction`            | `tx`, `tx_arbitrary` | whole transaction (`vars` and `operations`)  |

Each operation has `type` (`CREATE`, `UPDATE` or `DELETE`), `entity` and, depending on type,
`object` (`CREATE`, `UPDATE`) and `filter` (`UPDATE`, `DELETE`, same format as in `mutate` endpoint).

- Entity name, keys and all string values within `object` and `filter` are rendered as
  [Go templates](https://pkg.go.dev/text/template) with variables as data.
  Template consisting of single variable reference (`'{{ .id }}'`) keeps the type of the value (number, boolean, null),
  any other template renders to string.
- Caller can only provide variables that are declared in `vars`, referencing undeclared variable is an error.
- Rendered values are always sent to database as bound parameters, so variables can't alter structure of SQL statements.
- Whole transaction is rendered and validated before anything is sent to the database.
  Invalid input is rejected with `400`, constraint violation causes rollback and `409`.
- Operations still need to be permitted by backend's `create`/`update`/`delete` flags.
- Templates are validated during startup.

Go client:

```go
tx, _ := client.NewTx("http://localhost:22001/api/v1", "demo")
err := tx.ExecuteTemplate(ctx, "delete_country_with_cities", api.UntypedDto{"id": 42})

del, _ := client.TxDelete("city", query.SimpleExpr("country_id", query.OpEq, 42))
err = tx.Execute(ctx, api.TransactionTemplate{
    Operations: []api.TransactionOperation{del, client.TxCreate("audit_log", api.UntypedDto{"msg": "deleted"})},
})
```

## CLI client

CLI client uses `client_profiles` from configuration file (`active_client_profile`, or one given by `--profile`).
Results are printed as JSON.

```shell
db2rest client --config config.yaml backends
db2rest client --config config.yaml get --backend demo --entity file /tmp/file.txt
db2rest client --config config.yaml list --backend demo --entity file \
    --filter '{"simple":{"name":"filename","op":"=","val":"/tmp/file.txt"}}'
```

## Special characters

IDs and filter values may contain any characters, including those reserved in URL.
Clients must URL-encode them, e.g. entity with ID `/tmp/file.txt` is available at `/api/v1/demo/file/%2Ftmp%2Ffile.txt`.
Go client and CLI client do that automatically.

## Security

Security is hard, so I won't even pretend :innocent:.
To secure this thing, use your favorite reverse proxy, such as nginx.

You can limit what CRUD methods are allowed.
By default, anything other than read is **NOT** allowed.

## Integration tests

Integration tests are written in [robotframework](https://robotframework.org/).
Have a database MySQL/MariaDB server ready. Test suite does not create database,
but it will populate (and drop afterward) the tables.

Here are environment variables that control how suite connect to database:

| Variable name    | Default values | Description                                                                                                      |
|------------------|----------------|------------------------------------------------------------------------------------------------------------------|
| `MYSQL_HOST`     | `localhost`    | Hostname where database server is running                                                                        |
| `MYSQL_PORT`     | `3306`         | TCP port on which DB server is listening on                                                                      |
| `MYSQL_DDL_USER` | `root`         | User that is used to create and drop tables                                                                      |
| `MYSQL_DDL_PASS` | `123456`       | Password for `MYSQL_DDL_USER` user                                                                               |
| `MYSQL_APP_USER` | `demo`         | User that application will use                                                                                   |
| `MYSQL_APP_PASS` | `123456`       | Password for `MYSQL_DDL_PASS` user                                                                               |
| `MYSQL_DB`       | `demo`         | Name of database that applciation will use. <br/>It's also name of _backend_ in configuration and API endpoints. |

To install all RF dependencies you can use `make prepare`, which will set up [virtualenv](https://docs.python.org/3/library/venv.html) for you.
To run actual suite, use `make it`
