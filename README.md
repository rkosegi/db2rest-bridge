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

## REST API

All endpoints are relative to `api_prefix` (default `/api/v1`). Backend is configured in `backends` section,
entity is name of table (or view) within backend. Full specification is served at `/spec/openapi.v1.json`.

Examples below use this configuration:

```yaml
backends:
  demo:
    dsn: "demo:demo@tcp(localhost)/demo?parseTime=true"
    create: true
    update: true
    delete: true
    page_size_limit: 100          # max page size for all entities of this backend
    entities:
      employee_property:
        id_column: prop_id        # when ID column is not "id"
        page_size_limit: 50       # per-entity limit, takes precedence
    queries:
      salary_by_department: >-
        SELECT department, SUM(salary) AS total FROM employee
        WHERE salary >= ? GROUP BY department ORDER BY department
```

```sql
CREATE TABLE employee (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    name VARCHAR(200) NOT NULL,
    salary INT UNSIGNED NOT NULL,
    department VARCHAR(200) NOT NULL
);
```

| Method   | Endpoint                          | Requires | Success | Description                                  |
|----------|-----------------------------------|----------|---------|----------------------------------------------|
| `GET`    | `/backends`                       |          | `200`   | list configured backends                     |
| `GET`    | `/version`                        |          | `200`   | server version                               |
| `GET`    | `/{backend}/_entities/`           |          | `200`   | list entities (tables) within backend        |
| `POST`   | `/{backend}/{entity}`             | `create` | `201`   | create item                                  |
| `GET`    | `/{backend}/{entity}/{id}`        | `read`   | `200`   | get item by ID                               |
| `HEAD`   | `/{backend}/{entity}/{id}`        | `read`   | `204`   | check whether item exists                    |
| `PUT`    | `/{backend}/{entity}/{id}`        | `update` | `202`   | update item by ID                            |
| `DELETE` | `/{backend}/{entity}/{id}`        | `delete` | `204`   | delete item by ID                            |
| `GET`    | `/{backend}/{entity}`             | `read`   | `200`   | list items (paging, ordering, filtering)     |
| `POST`   | `/{backend}/{entity}/mutate`      | `update`/`delete` | `204` | update or delete all items matching filter |
| `POST`   | `/{backend}/{entity}/bulk`        | depends on mode | `200` | insert/replace/update/delete many items |
| `GET`    | `/{backend}/_query/{name}`        | `read`   | `200`   | execute named query                          |
| `POST`   | `/{backend}/_transaction[/{name}]`| `tx`     | `200`   | see [Transactions](#transactions)            |

`read` is enabled by default, `create`, `update` and `delete` are disabled by default.
Operation that is not allowed by backend configuration is rejected with `405`.

Go client used in examples below:

```go
type Employee struct {
    Id         int    `json:"id,omitempty"`
    Name       string `json:"name,omitempty"`
    Salary     int    `json:"salary,omitempty"`
    Department string `json:"department,omitempty"`
}

employees, err := client.New[Employee]("http://localhost:22001/api/v1", "demo", "employee")
```

Use `client.New[api.UntypedDto](...)` when you don't have (or want) a struct.
Each client also provides `Raw()` for untyped access and `Api()` for the generated OpenAPI client.

### Discovery

```shell
curl http://localhost:22001/api/v1/backends
["demo"]

curl http://localhost:22001/api/v1/demo/_entities/
["employee", "employee_property"]

curl http://localhost:22001/api/v1/version
{"build-time": "...", "build-user": "...", "revision": "...", "version": "..."}
```

Go client:

```go
a, _ := client.NewApi("http://localhost:22001/api/v1")
backends, _ := a.ListBackendsWithResponse(ctx)       // *backends.JSON200
entities, _ := a.ListEntitiesWithResponse(ctx, "demo") // *entities.JSON200
```

### Create

Request body is an object with column values. Response contains the item as stored in database,
including generated values (auto-increment ID, defaults).

```shell
curl -X POST -H 'Content-Type: application/json' \
    -d '{"name": "Alice", "salary": 500, "department": "HR"}' \
    http://localhost:22001/api/v1/demo/employee
```

```json
{"id": 1, "name": "Alice", "salary": 500, "department": "HR"}
```

- `400` - missing mandatory (`NOT NULL`) column
- `409` - duplicate key or invalid reference to other table (foreign key)

Go client:

```go
alice, err := employees.Create(ctx, &Employee{Name: "Alice", Salary: 500, Department: "HR"})
```

### Get by ID, check existence

```shell
curl http://localhost:22001/api/v1/demo/employee/1
{"id": 1, "name": "Alice", "salary": 500, "department": "HR"}

curl -I http://localhost:22001/api/v1/demo/employee/1    # 204 when exists, 404 otherwise
```

Item that doesn't exist results in `404` and `{"message": "entity of type 'employee' with id '99' was not found"}`.

Go client:

```go
e, err := employees.Get(ctx, "1")
resp, err := employees.Api().ExistsItemByIdWithResponse(ctx, "demo", "employee", "1")
exists := resp.StatusCode() == http.StatusNoContent
```

### Update by ID

Only columns present in body are updated. Response contains updated item.

```shell
curl -X PUT -H 'Content-Type: application/json' -d '{"salary": 700}' \
    http://localhost:22001/api/v1/demo/employee/1
```

```json
{"id": 1, "name": "Alice", "salary": 700, "department": "HR"}
```

Go client:

```go
// fields with zero value are omitted thanks to "omitempty", so only salary is updated
e, err := employees.Update(ctx, "1", &Employee{Salary: 700})
// or untyped
res, err := employees.Raw().Update(ctx, "1", api.UntypedDto{"salary": 700})
```

### Delete by ID

```shell
curl -X DELETE http://localhost:22001/api/v1/demo/employee/1    # 204
```

Delete is idempotent, `204` is returned even when item doesn't exist.
`409` is returned when item is still referenced from other table (foreign key).

Go client:

```go
err := employees.Delete(ctx, "1")
```

### List

| Query parameter | Default | Description                                                                             |
|-----------------|---------|-----------------------------------------------------------------------------------------|
| `page-offset`   | `0`     | number of items to skip                                                                 |
| `page-size`     | `20`    | number of items to return, capped by `page_size_limit` (entity, backend, global)        |
| `order[]`       |         | `column=asc` or `column=desc`, can be repeated                                          |
| `filter`        |         | filter expression as JSON, see [Filters](#filters)                                      |

Values must be URL-encoded, `curl -G --data-urlencode` does that.

```shell
curl -G http://localhost:22001/api/v1/demo/employee \
    --data-urlencode 'filter={"simple":{"name":"department","op":"=","val":"Eng"}}' \
    --data-urlencode 'order[]=salary=desc' \
    -d page-offset=0 -d page-size=10
```

```json
{
  "data": [
    {"id": 3, "name": "Carol", "salary": 400, "department": "Eng"},
    {"id": 2, "name": "Bob", "salary": 300, "department": "Eng"}
  ],
  "offset": 0,
  "total_count": 2
}
```

`total_count` is number of all items matching filter, regardless of paging.

Go client:

```go
items, total, err := employees.List(ctx, query.NewBuilder().
    Filter(query.SimpleExpr("department", query.OpEq, "Eng")).
    OrderBy("salary", false).
    Paging(0, 10).
    Build())

// load all matching items, page by page
all, err := client.LoadAll(ctx, employees, query.SimpleExpr("department", query.OpEq, "Eng"),
    query.OrderBy("name", true))
```

### Filters

Filters are used by list, mutate and transactions. Values are always sent to database as bound parameters,
column names must be plain identifiers (`name` or `table.name`).

| Expression | JSON                                                              | Go                                                    |
|------------|-------------------------------------------------------------------|-------------------------------------------------------|
| simple     | `{"simple": {"name": "salary", "op": ">=", "val": 300}}`          | `query.SimpleExpr("salary", ">=", 300)`               |
| in         | `{"in": {"name": "department", "val": ["HR", "Sales"]}}`          | `query.In("department", []any{"HR", "Sales"})`        |
| between    | `{"between": {"name": "salary", "left": 100, "right": 500}}`      | `query.BetweenExpr("salary", 100, 500)`               |
| unary      | `{"un": {"name": "department", "op": "IS NULL"}}`                 | `query.UnaryExpr("department", query.OpIsNull)`       |
| not        | `{"not": {"simple": {"name": "name", "op": "LIKE", "val": "A%"}}}`| `query.Not(query.SimpleExpr("name", query.OpLike, "A%"))` |
| junction   | `{"junction": {"op": "AND", "sub": [<expr>, <expr>]}}`            | `query.Junction(query.OpAnd, expr1, expr2)`           |

Supported operators:

- simple: `=`, `<>`, `!=`, `>`, `<`, `>=`, `<=`, `LIKE`, `NOT LIKE`
- unary: `IS NULL`, `IS NOT NULL`
- junction: `AND`, `OR`

Unknown operator or invalid column name is rejected with `400`. Expressions can be nested:

```json
{"junction": {"op": "OR", "sub": [
  {"in": {"name": "department", "val": ["HR", "Sales"]}},
  {"between": {"name": "salary", "left": 350, "right": 450}}
]}}
```

### Mutate

Updates or deletes all items matching filter in single SQL statement.

| Field    | Description                                   |
|----------|-----------------------------------------------|
| `mode`   | `UPDATE` (requires `update`) or `DELETE` (requires `delete`) |
| `filter` | which items to change, see [Filters](#filters) |
| `object` | column values to set, mandatory for `UPDATE`  |

```shell
# move everyone from "Eng" to "Engineering"
curl -X POST -H 'Content-Type: application/json' http://localhost:22001/api/v1/demo/employee/mutate -d '{
  "mode": "UPDATE",
  "filter": {"simple": {"name": "department", "op": "=", "val": "Eng"}},
  "object": {"department": "Engineering"}
}'

# delete everyone earning less than 200
curl -X POST -H 'Content-Type: application/json' http://localhost:22001/api/v1/demo/employee/mutate -d '{
  "mode": "DELETE",
  "filter": {"simple": {"name": "salary", "op": "<", "val": 200}}
}'
```

Both return `204`.

Go client:

```go
err := employees.Raw().Mutate(ctx, query.SimpleExpr("department", query.OpEq, "Eng"),
    &api.UntypedDto{"department": "Engineering"}, api.MutateModeUPDATE)
err = employees.Raw().Mutate(ctx, query.SimpleExpr("salary", query.OpLt, 200), nil, api.MutateModeDELETE)
```

### Bulk

Processes many items at once, all of them in single transaction.

| Mode      | Requires  | Description                                                                     |
|-----------|-----------|---------------------------------------------------------------------------------|
| `INSERT`  | `create`  | items are inserted, conflict causes an error                                    |
| `REPLACE` | `create`  | existing items (by primary key) are removed prior to insert, keys are mandatory |
| `UPDATE`  | `update`  | items are updated by ID, ID is mandatory, non-existent items are ignored        |
| `DELETE`  | `delete`  | items are deleted by ID, ID is mandatory                                        |

```shell
curl -X POST -H 'Content-Type: application/json' http://localhost:22001/api/v1/demo/employee/bulk -d '{
  "mode": "INSERT",
  "objects": [
    {"name": "Bob", "salary": 300, "department": "Eng"},
    {"name": "Carol", "salary": 400, "department": "Eng"}
  ]
}'

curl -X POST -H 'Content-Type: application/json' http://localhost:22001/api/v1/demo/employee/bulk -d '{
  "mode": "UPDATE",
  "objects": [{"id": 2, "salary": 350}, {"id": 3, "salary": 450}]
}'

curl -X POST -H 'Content-Type: application/json' http://localhost:22001/api/v1/demo/employee/bulk -d '{
  "mode": "DELETE",
  "objects": [{"id": 2}, {"id": 3}]
}'
```

All return `200` with empty body.

Go client:

```go
err := employees.BulkUpdate(ctx, []*Employee{
    {Name: "Bob", Salary: 300, Department: "Eng"},
    {Name: "Carol", Salary: 400, Department: "Eng"},
}, api.BulkUpdateModeINSERT)

err = employees.BulkUpdate(ctx, []*Employee{{Id: 2}, {Id: 3}}, api.BulkUpdateModeDELETE)
```

### Named queries

Queries are defined in backend's `queries` section and executed by name. Positional parameters (`?`)
are provided by repeated `arg` query parameter. Query must not contain `LIMIT`,
paging is applied by server using `page-offset` and `page-size`.

```shell
curl -G http://localhost:22001/api/v1/demo/_query/salary_by_department -d arg=200
```

```json
{
  "data": [
    {"department": "Eng", "total": 700},
    {"department": "HR", "total": 700}
  ],
  "offset": 0,
  "total_count": 2
}
```

Unknown query name results in `404`.

Go client:

```go
res, err := employees.Raw().Query(ctx, "salary_by_department", query.DefaultQuery, []string{"200"})
// *res.Data, *res.TotalCount
```

### Errors

| Status | Meaning                                                                                  |
|--------|------------------------------------------------------------------------------------------|
| `400`  | invalid input: unknown backend, invalid entity name or filter, missing mandatory column  |
| `404`  | item, named query or transaction template doesn't exist                                  |
| `405`  | operation is not allowed by backend configuration                                        |
| `409`  | constraint violation: duplicate key, foreign key                                         |
| `500`  | any other error                                                                          |

Go client returns `*types.ErrorWithStatus` for non-success responses. `Get`, `Create` and `Delete` carry
HTTP status from server in `Status`, other operations report `502` with server's status and message in `Msg`.

### Other endpoints

Outside of `api_prefix`:

- `GET /health` - returns `OK`, suitable for liveness/readiness probes
- `GET /spec/openapi.v1.json` - OpenAPI specification
- `GET /metrics` - Prometheus metrics, when `server.telemetry.enabled` is `true` (path is configurable)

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
