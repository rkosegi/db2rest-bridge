/*
Copyright 2024 Richard Kosegi

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package crud

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jellydator/ttlcache/v3"
	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/query"
	"github.com/rkosegi/db2rest-bridge/pkg/types"
	"github.com/samber/lo"
)

var (
	errNoObj        = errors.New("require at least one object")
	dateTimeLayouts = []string{time.RFC3339, time.DateOnly}
)

type impl struct {
	config  *api.BackendConfig
	d       *dialect
	l       *slog.Logger
	mdCache *ttlcache.Cache[string, map[string]*sql.ColumnType]
}

// querier is common subset of *sql.DB and *sql.Tx
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// txKey is context key of transaction in progress. It's bound to backend instance,
// so transaction of one backend can never leak into another one.
type txKey struct{ be *impl }

// q gets transaction carried by context, if any, otherwise connection pool.
func (be *impl) q(ctx context.Context) querier {
	if tx, ok := ctx.Value(txKey{be}).(*sql.Tx); ok {
		return tx
	}
	return be.config.DB()
}

type Opt func(*impl)

func WithLogger(l *slog.Logger) Opt {
	return func(i *impl) {
		i.l = l
	}
}

func newImpl(be *api.BackendConfig, opts ...Opt) Interface {
	i := &impl{config: be, d: dialectFor(be.Driver)}
	for _, opt := range append([]Opt{
		WithLogger(slog.Default()),
	}, opts...) {
		opt(i)
	}
	i.mdCache = ttlcache.New[string, map[string]*sql.ColumnType](
		ttlcache.WithTTL[string, map[string]*sql.ColumnType](1*time.Hour),
		ttlcache.WithCapacity[string, map[string]*sql.ColumnType](250),
		ttlcache.WithLoader[string, map[string]*sql.ColumnType](i),
	)
	go i.mdCache.Start()
	return i
}

// Load implements ttlcache.Loader, used on cache miss outside any transaction.
func (be *impl) Load(c *ttlcache.Cache[string, map[string]*sql.ColumnType], key string) *ttlcache.Item[string, map[string]*sql.ColumnType] {
	return be.loadMetadata(context.Background(), c, key)
}

// metadata gets column metadata of entity from cache. On cache miss, metadata are loaded using same connection
// (or transaction) as rest of the operation, so it can't deadlock on exhausted connection pool.
func (be *impl) metadata(ctx context.Context, entity string) *ttlcache.Item[string, map[string]*sql.ColumnType] {
	return be.mdCache.Get(entity, ttlcache.WithLoader[string, map[string]*sql.ColumnType](
		ttlcache.LoaderFunc[string, map[string]*sql.ColumnType](
			func(c *ttlcache.Cache[string, map[string]*sql.ColumnType], key string) *ttlcache.Item[string, map[string]*sql.ColumnType] {
				return be.loadMetadata(ctx, c, key)
			})))
}

func (be *impl) loadMetadata(ctx context.Context, c *ttlcache.Cache[string, map[string]*sql.ColumnType], key string) *ttlcache.Item[string, map[string]*sql.ColumnType] {
	be.l.Debug("loading entity metadata into cache", "entity", key)
	qry := makeSelectById(key, be.config.IdColumn(key))
	be.l.Debug("SQL", "query", qry)
	rows, err := be.q(ctx).QueryContext(ctx, qry, "0")
	if err != nil {
		return nil
	}
	defer func(rows *sql.Rows) {
		_ = rows.Close()
	}(rows)

	var colTypes []*sql.ColumnType
	if _, colTypes, err = getRowMetadata(rows); err != nil {
		be.l.Warn("unable to fetch row metadata", "entity", key, "err", err)
		return nil
	}
	return c.Set(key, lo.Associate(colTypes, func(item *sql.ColumnType) (string, *sql.ColumnType) {
		return item.Name(), item
	}), ttlcache.DefaultTTL)
}

func (be *impl) fetchOneItem(ctx context.Context, entity, id string, retrieve bool) (res api.UntypedDto, err error) {
	qry := makeSelectById(entity, be.config.IdColumn(entity))
	be.l.Debug("SQL", "query", qry)
	rows, err := be.q(ctx).QueryContext(ctx, qry, id)
	if err != nil {
		return nil, types.WrapError("failed to fetch single row", err)
	}
	defer func(rows *sql.Rows) {
		_ = rows.Close()
	}(rows)

	if rows.Next() {
		if retrieve {
			var (
				cols     []string
				colTypes []*sql.ColumnType
			)
			if cols, colTypes, err = getRowMetadata(rows); err != nil {
				return nil, types.WrapError("failed to get row metadata", err)
			}
			return mapEntity(rows, cols, colTypes)
		}

		res = make(api.UntypedDto, 1)
	}
	return res, nil
}

func (be *impl) ListItems(ctx context.Context, entity string, qe query.Interface) (*api.PagedResult, error) {
	if !*be.config.Read {
		return nil, errReadNotAllowed
	}
	var (
		cnt int
		err error
		qry string
	)

	if qe == nil {
		qe = query.DefaultQuery
	}
	var (
		whereExpr string
		orderExpr string
		args      []any
	)
	if flt := qe.Filter(); flt != nil {
		var fltSql string
		if fltSql, args, err = query.ToSQL(flt); err != nil {
			return nil, err
		}
		whereExpr = " WHERE " + fltSql
	}
	if len(qe.Orders()) > 0 {
		if orderExpr, err = query.OrdersToSQL(qe.Orders()); err != nil {
			return nil, err
		}
		orderExpr = " ORDER BY " + orderExpr
	}
	var pageOffset uint64
	pageSize := query.DefaultPageSize
	if qe.Paging() != nil {
		pageOffset = qe.Paging().Offset()
		pageSize = qe.Paging().Size()
	}
	pageSize = be.config.ApplyPageSizeLimit(entity, pageSize)
	qry = fmt.Sprintf("SELECT COUNT(1) FROM `%s`%s", entity, whereExpr)
	be.l.Debug("SQL", "query", qry)
	row := be.q(ctx).QueryRowContext(ctx, qry, args...)
	if err = row.Scan(&cnt); err != nil {
		return nil, types.WrapError("failed to determine resultset size", err)
	}
	res := []api.UntypedDto{}
	if cnt > 0 {
		qry = fmt.Sprintf("SELECT * FROM `%s`%s%s LIMIT %d, %d", entity, whereExpr, orderExpr, pageOffset, pageSize)
		be.l.Debug("SQL", "query", qry)
		if res, err = be.fetchRows(ctx, qry, args...); err != nil {
			return nil, types.WrapError("failed to fetch rows", err)
		}
	}
	return &api.PagedResult{
		Data:       &res,
		TotalCount: &cnt,
		Offset:     new(float32(pageOffset)),
	}, nil
}

func (be *impl) QueryNamed(ctx context.Context, name string, qry query.Interface, args ...any) (*api.PagedResult, error) {
	if !*be.config.Read {
		return nil, errReadNotAllowed
	}
	if qry == nil {
		qry = query.DefaultQuery
	}
	var err error
	items := make([]api.UntypedDto, 0)
	savedQry, ok := (*be.config.Queries)[name]
	if !ok {
		return nil, types.NewErrorWithStatus("no such query: "+name, http.StatusNotFound)
	}

	countQry := fmt.Sprintf("SELECT COUNT(1) FROM (%s) AS wrapper", savedQry)
	be.l.Debug("SQL", "query", countQry)
	row := be.q(ctx).QueryRowContext(ctx, countQry, args...)
	var cnt int
	if err = row.Scan(&cnt); err != nil {
		return nil, types.WrapError("failed to determine resultset size", err)
	}

	var offset uint64
	if qry.Paging() != nil {
		savedQry += " LIMIT " + qry.Paging().String()
		offset = qry.Paging().Offset()
	}

	be.l.Debug("SQL", "query", savedQry)
	if items, err = be.fetchRows(ctx, savedQry, args...); err != nil {
		return nil, types.WrapError("failed to execute query "+name, err)
	}
	return &api.PagedResult{
		TotalCount: &cnt,
		Data:       &items,
		Offset:     new(float32(offset)),
	}, nil
}

func (be *impl) fetchRows(ctx context.Context, qry string, args ...any) ([]api.UntypedDto, error) {
	rows, err := be.q(ctx).QueryContext(ctx, qry, args...)
	if err != nil {
		return nil, err
	}
	defer func(rows *sql.Rows) {
		_ = rows.Close()
	}(rows)
	var (
		cols     []string
		colTypes []*sql.ColumnType
	)

	if cols, colTypes, err = getRowMetadata(rows); err != nil {
		return nil, types.WrapError("failed to get row metadata", err)
	}

	res := []api.UntypedDto{}
	for rows.Next() {
		var item api.UntypedDto
		if item, err = mapEntity(rows, cols, colTypes); err != nil {
			return nil, types.WrapError("failed to map row to entity", err)
		}
		res = append(res, item)
	}
	return res, nil
}

func (be *impl) ListEntities(ctx context.Context) ([]string, error) {
	if !*be.config.Read {
		return nil, errReadNotAllowed
	}
	var (
		err error
		res []string
	)
	qry := be.d.listTablesQuery
	be.l.Debug("SQL", "query", qry)
	rows, err := be.q(ctx).QueryContext(ctx, qry)
	if err != nil {
		return nil, types.WrapError("failed to list entity tables", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	for rows.Next() {
		var t string
		if err = rows.Scan(&t); err != nil {
			return nil, types.WrapError("failed to scan table name", err)
		}
		res = append(res, t)
	}
	return res, nil
}

func (be *impl) Exists(ctx context.Context, entity, id string) (bool, error) {
	if !*be.config.Read {
		return false, errReadNotAllowed
	}
	r, err := be.fetchOneItem(ctx, entity, id, false)
	return r != nil, err
}

func (be *impl) Get(ctx context.Context, entity, id string) (res api.UntypedDto, err error) {
	if !*be.config.Read {
		return nil, errReadNotAllowed
	}
	return be.fetchOneItem(ctx, entity, id, true)
}

func (be *impl) Delete(ctx context.Context, entity, id string) (err error) {
	if !*be.config.Delete {
		return errDeleteNotAllowed
	}
	qry := makeDeleteByIdQuery(be.d, entity, be.config.IdColumn(entity))
	be.l.Debug("SQL", "query", qry)
	_, err = be.q(ctx).ExecContext(ctx, qry, id)
	return err
}

func (be *impl) Update(ctx context.Context, entity, id string, body api.UntypedDto) (api.UntypedDto, error) {
	if !*be.config.Update {
		return nil, errUpdateNotAllowed
	}
	if md := be.metadata(ctx, entity); md != nil {
		body = remapBody(md, body)
	}
	qry, values := makeUpdateByIdQuery(be.d, entity, be.config.IdColumn(entity), body)
	values = append(values, id)
	be.l.Debug("SQL", "query", qry)
	if _, err := be.q(ctx).ExecContext(ctx, qry, values...); err != nil {
		return nil, types.WrapError("failed to update entity", err)
	}
	return be.fetchOneItem(ctx, entity, id, true)
}

func remapValue(v any, ct *sql.ColumnType) any {
	switch v := v.(type) {
	case string:
		tn := baseTypeName(ct)
		if tn == "DATETIME" || tn == "TIMESTAMP" || tn == "DATE" {
			for _, layout := range dateTimeLayouts {
				t, err := time.Parse(layout, v)
				if err == nil {
					return t
				}
			}
			return v
		}
		if tn == "BLOB" {
			bytes, err := base64.StdEncoding.DecodeString(v)
			if err != nil {
				return v
			}
			return bytes
		}
	}
	return v
}

func remapBody(md *ttlcache.Item[string, map[string]*sql.ColumnType], body api.UntypedDto) api.UntypedDto {
	for key, val := range body {
		if ct, ok := md.Value()[key]; ok {
			body[key] = remapValue(val, ct)
		}
	}
	return body
}

func (be *impl) Create(ctx context.Context, entity string, body api.UntypedDto) (api.UntypedDto, error) {
	if !*be.config.Create {
		return nil, errCreateNotAllowed
	}
	var (
		err error
		id  int64
		res sql.Result
	)
	if md := be.metadata(ctx, entity); md != nil {
		body = remapBody(md, body)
	}
	qry, values := makeInsertQuery(entity, body)
	be.l.Debug("SQL", "query", qry)
	if res, err = be.q(ctx).ExecContext(ctx, qry, values...); err != nil {
		return nil, err
	}
	// ID provided by caller (natural key, such as file path) takes precedence.
	// LastInsertId is meaningful for auto-increment keys only (MySQL returns 0 otherwise, SQLite returns rowid).
	if v, ok := body[be.config.IdColumn(entity)]; ok && v != nil {
		return be.fetchOneItem(ctx, entity, fmt.Sprintf("%v", v), true)
	}
	if id, err = res.LastInsertId(); err != nil {
		return nil, types.WrapError("failed to retrieve last insert ID", err)
	}
	return be.fetchOneItem(ctx, entity, strconv.FormatInt(id, 10), true)
}

func (be *impl) MultiDelete(ctx context.Context, entity string, ids []any) error {
	if !*be.config.Delete {
		return errDeleteNotAllowed
	}
	switch ic := len(ids); ic {
	case 0:
		return errNoObj
	case 1:
		return be.Delete(ctx, entity, fmt.Sprintf("%v", ids[0]))
	default:
		qry := makeDeleteByMultiIdQuery(entity, be.config.IdColumn(entity), ic)
		be.l.Debug("SQL", "query", qry)
		_, err := be.q(ctx).ExecContext(ctx, qry, ids...)
		return err
	}
}

func (be *impl) DeleteMatching(ctx context.Context, entity string, flt query.FilterExpression) error {
	if !*be.config.Delete {
		return errDeleteNotAllowed
	}
	fltSql, args, err := query.ToSQL(flt)
	if err != nil {
		return err
	}
	qry := makeDeleteByFilterQuery(entity, fltSql)
	be.l.DebugContext(ctx, "SQL", "query", qry)
	_, err = be.q(ctx).ExecContext(ctx, qry, args...)
	return err
}

func (be *impl) MultiUpdate(ctx context.Context, entity string, objs []api.UntypedDto) (err error) {
	if !*be.config.Update {
		return errUpdateNotAllowed
	}
	idCol := be.config.IdColumn(entity)
	// validate all objects upfront, so that no transaction is started for invalid input.
	// ID is passed to driver as-is (it can be number or string, depending on column type and JSON payload).
	ids := make([]any, len(objs))
	for i, obj := range objs {
		if id, ok := obj[idCol]; ok && id != nil {
			ids[i] = id
		} else {
			return types.NewErrorWithStatus(fmt.Sprintf("object at index %d is missing ID column '%s'", i, idCol),
				http.StatusBadRequest)
		}
	}
	return be.Transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		md := be.metadata(ctx, entity)
		for i, obj := range objs {
			if md != nil {
				obj = remapBody(md, obj)
			}
			qry, values := makeUpdateByIdQuery(be.d, entity, idCol, obj)
			values = append(values, ids[i])
			be.l.Debug("SQL", "query", qry)
			if _, err := tx.ExecContext(ctx, qry, values...); err != nil {
				return err
			}
		}
		return nil
	})
}

func (be *impl) UpdateMatching(ctx context.Context, entity string, obj api.UntypedDto, flt query.FilterExpression) error {
	if !*be.config.Update {
		return errUpdateNotAllowed
	}
	if len(obj) == 0 {
		return types.NewErrorWithStatus("nothing to update", http.StatusBadRequest)
	}
	fltSql, args, err := query.ToSQL(flt)
	if err != nil {
		return err
	}
	if md := be.metadata(ctx, entity); md != nil {
		obj = remapBody(md, obj)
	}
	qry, values := makeUpdateByFilterQuery(entity, obj, fltSql)
	be.l.Debug("SQL", "query", qry)
	_, err = be.q(ctx).ExecContext(ctx, qry, append(values, args...)...)
	return err
}

func (be *impl) MultiCreate(ctx context.Context, entity string, replace bool, objs []api.UntypedDto) (err error) {
	if !*be.config.Create {
		return errCreateNotAllowed
	}

	return be.Transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		md := be.metadata(ctx, entity)
		for _, obj := range objs {
			if md != nil {
				obj = remapBody(md, obj)
			}
			var (
				qry    string
				values []any
			)
			if replace {
				qry, values = makeReplaceQuery(entity, obj)
			} else {
				qry, values = makeInsertQuery(entity, obj)
			}
			be.l.Debug("SQL", "query", qry)
			if _, err := tx.ExecContext(ctx, qry, values...); err != nil {
				return types.WrapErrorWithStatus("query failed: "+qry, err, http.StatusInternalServerError)
			}
		}
		return nil
	})
}

// Transaction runs fn within database transaction. Every operation of this Interface invoked with context
// passed to fn participates in the transaction. Transaction is committed when fn returns nil and rolled back
// when it returns an error (or panics). When called with context that already carries transaction of this backend,
// fn simply joins it, so bulk operations can be composed into larger transactions.
func (be *impl) Transaction(ctx context.Context, fn func(ctx context.Context, tx *sql.Tx) error) (err error) {
	if tx, ok := ctx.Value(txKey{be}).(*sql.Tx); ok {
		return fn(ctx, tx)
	}
	tx, err := be.config.DB().BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return types.WrapError("failed to start transaction", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()
	if err = fn(context.WithValue(ctx, txKey{be}, tx), tx); err != nil {
		be.l.WarnContext(ctx, "rolling back transaction", "err", err)
		if rbErr := tx.Rollback(); rbErr != nil {
			return errors.Join(err, rbErr)
		}
		return err
	}
	return tx.Commit()
}

func (be *impl) Close() error {
	if be.mdCache != nil {
		be.mdCache.Stop()
		be.mdCache = nil
	}
	return nil
}
