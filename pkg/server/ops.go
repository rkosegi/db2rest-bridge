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

package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"

	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/crud"
	"github.com/rkosegi/db2rest-bridge/pkg/query"
	"github.com/rkosegi/db2rest-bridge/pkg/types"
	"github.com/rkosegi/go-http-commons/body"
	"github.com/rkosegi/yaml-toolkit/dom"
	"github.com/rkosegi/yaml-toolkit/fluent"
	"github.com/samber/lo"
)

func (rs *restServer) ListBackends(w http.ResponseWriter, _ *http.Request) {
	bes := lo.Keys(rs.cfg.Backends)
	slices.Sort(bes)
	out.SendWithStatus(w, bes, http.StatusOK)
}

func (rs *restServer) ListEntities(w http.ResponseWriter, r *http.Request, backend string) {
	rs.handleBackend(w, r, backend, func(c crud.Interface, writer http.ResponseWriter, _ *http.Request) {
		if entities, err := c.ListEntities(r.Context()); err != nil {
			out.SendWithStatus(writer, err, http.StatusInternalServerError)
		} else {
			slices.Sort(entities)
			out.SendWithStatus(writer, entities, http.StatusOK)
		}
	})
}

func (rs *restServer) ListItems(w http.ResponseWriter, r *http.Request, backend string, entity string, params api.ListItemsParams) {
	rs.handleEntity(w, r, backend, entity, func(c crud.Interface, entity string, writer http.ResponseWriter, request *http.Request) {
		var (
			err error
			qry query.Interface
			res *api.PagedResult
		)
		if qry, err = query.FromParams(params.PageOffset, params.PageSize, params.Order, params.Filter); err != nil {
			out.SendWithStatus(writer, err, http.StatusBadRequest)
			return
		}
		if res, err = c.ListItems(r.Context(), entity, qry); err != nil {
			out.SendWithStatus(writer, err, http.StatusInternalServerError)
			return
		}
		out.SendWithStatus(writer, res, http.StatusOK)
	})
}

func (rs *restServer) CreateItem(w http.ResponseWriter, r *http.Request, backend string, entity string) {
	rs.handleEntity(w, r, backend, entity, func(c crud.Interface, entity string, writer http.ResponseWriter, request *http.Request) {
		var err error
		input := make(api.UntypedDto)
		if err = json.NewDecoder(request.Body).Decode(&input); err != nil {
			rs.l.Error("can't decode input", "backend", backend, "entity", entity, "error", err)
			out.SendWithStatus(writer, err, http.StatusBadRequest)
			return
		}
		if input, err = c.Create(r.Context(), entity, input); err != nil {
			rs.l.Error("can't create item", "backend", backend, "entity", entity, "error", err)
			out.SendWithStatus(writer, err, http.StatusInternalServerError)
		} else {
			out.SendWithStatus(writer, input, http.StatusCreated)
		}
	})
}

func (rs *restServer) GetItemById(w http.ResponseWriter, r *http.Request, backend string, entity string, id string) {
	rs.handleItem(w, r, backend, entity, id, func(c crud.Interface, entity, id string, writer http.ResponseWriter, _ *http.Request) {
		var (
			obj api.UntypedDto
			err error
		)
		if obj, err = c.Get(r.Context(), entity, id); err != nil {
			out.SendWithStatus(writer, err, http.StatusInternalServerError)
			return
		}

		if obj != nil {
			out.SendWithStatus(writer, obj, http.StatusOK)
		} else {
			out.SendWithStatus(writer, api.ErrorObject{
				Message: fmt.Sprintf("entity of type '%s' with id '%s' was not found", entity, id),
			}, http.StatusNotFound)
		}
	})
}

func (rs *restServer) ExistsItemById(w http.ResponseWriter, r *http.Request, backend string, entity string, id string) {
	rs.handleItem(w, r, backend, entity, id, func(c crud.Interface, entity, id string, writer http.ResponseWriter, _ *http.Request) {
		if exists, err := c.Exists(r.Context(), entity, id); err != nil {
			out.SendWithStatus(writer, err, http.StatusInternalServerError)
		} else {
			if exists {
				writer.WriteHeader(http.StatusNoContent)
			} else {
				writer.WriteHeader(http.StatusNotFound)
			}
		}
	})
}

func (rs *restServer) UpdateItemById(w http.ResponseWriter, r *http.Request, backend string, entity string, id string) {
	rs.handleItem(w, r, backend, entity, id, func(c crud.Interface, entity, id string, writer http.ResponseWriter, req *http.Request) {
		var (
			err    error
			exists bool
		)
		input := make(api.UntypedDto)
		if err = json.NewDecoder(req.Body).Decode(&input); err != nil {
			out.SendWithStatus(writer, err, http.StatusBadRequest)
			return
		}
		if exists, err = c.Exists(r.Context(), entity, id); err != nil {
			out.SendWithStatus(writer, err, http.StatusInternalServerError)
			return
		}
		if !exists {
			out.SendWithStatus(writer, api.ErrorObject{
				Message: fmt.Sprintf("entity of type '%s' with id '%s' was not found", entity, id),
			}, http.StatusNotFound)
			return
		}
		if input, err = c.Update(r.Context(), entity, id, input); err != nil {
			out.SendWithStatus(writer, err, http.StatusInternalServerError)
			return
		}
		out.SendWithStatus(w, input, http.StatusAccepted)
	})
}

func (rs *restServer) DeleteItemById(w http.ResponseWriter, r *http.Request, backend string, entity string, id string) {
	rs.handleItem(w, r, backend, entity, id, func(c crud.Interface, entity, id string, writer http.ResponseWriter, _ *http.Request) {
		if err := c.Delete(r.Context(), entity, id); err != nil {
			out.SendWithStatus(writer, err, http.StatusInternalServerError)
		} else {
			writer.WriteHeader(http.StatusNoContent)
		}
	})
}

func (rs *restServer) BulkUpdate(w http.ResponseWriter, r *http.Request, backend api.Backend, entity api.Entity) {
	rs.handleEntity(w, r, backend, entity, func(c crud.Interface, entity string, writer http.ResponseWriter, req *http.Request) {
		var (
			err   error
			input api.BulkUpdateRequest
			ids   []any
		)
		if err = json.NewDecoder(req.Body).Decode(&input); err != nil {
			out.SendWithStatus(writer, err, http.StatusBadRequest)
			return
		}
		idCol := rs.cfg.Backends[backend].IdColumn(entity)
		switch input.Mode {
		case api.BulkUpdateModeDELETE:
			if ids, err = extractIds(input.Objects, idCol); err == nil {
				err = c.MultiDelete(r.Context(), entity, ids)
			}
		case api.BulkUpdateModeUPDATE:
			err = c.MultiUpdate(r.Context(), entity, input.Objects)
		case api.BulkUpdateModeREPLACE, api.BulkUpdateModeINSERT:
			err = c.MultiCreate(r.Context(), entity, input.Mode == api.BulkUpdateModeREPLACE, input.Objects)
		}

		if err != nil {
			out.SendWithStatus(writer, err, http.StatusInternalServerError)
			return
		}
	})
}

func (rs *restServer) QueryNamed(w http.ResponseWriter, r *http.Request, backend api.Backend, name string, params api.QueryNamedParams) {
	rs.handleBackend(w, r, backend, func(c crud.Interface, writer http.ResponseWriter, request *http.Request) {
		var (
			res *api.PagedResult
			err error
		)
		var args []any
		if params.Arg != nil {
			for _, arg := range *params.Arg {
				args = append(args, arg)
			}
		}
		var qry query.Interface
		if qry, err = query.FromParams(params.PageOffset, params.PageSize, nil, nil); err != nil {
			out.SendWithStatus(writer, err, http.StatusBadRequest)
			return
		}

		if res, err = c.QueryNamed(request.Context(), name, qry, args...); err != nil {
			out.SendWithStatus(writer, err, http.StatusInternalServerError)
		} else {
			out.SendWithStatus(writer, res, http.StatusOK)
		}
	})
}

func (rs *restServer) Mutate(w http.ResponseWriter, r *http.Request, backend api.Backend, entity api.Entity) {
	rs.handleEntity(w, r, backend, entity, func(c crud.Interface, entity string, writer http.ResponseWriter, req *http.Request) {
		var (
			err   error
			flt   *query.FilterExpressionWrapper
			input api.MutateRequest
		)
		if err = json.NewDecoder(req.Body).Decode(&input); err != nil {
			out.SendWithStatus(writer, err, http.StatusBadRequest)
			return
		}

		if flt, err = fluent.Transform[query.FilterExpressionWrapper](input.Filter, dom.DefaultJsonCodec()); err != nil {
			out.SendWithStatus(writer, err, http.StatusBadRequest)
			return
		}

		switch input.Mode {
		case api.MutateModeDELETE:
			err = c.DeleteMatching(r.Context(), entity, flt.AsFilterExpression())
		case api.MutateModeUPDATE:
			if input.Object == nil {
				out.SendWithStatus(w, api.ErrorObject{
					Message: "UPDATE operation requires object",
				}, http.StatusBadRequest)
				return
			}
			err = c.UpdateMatching(r.Context(), entity, *input.Object, flt.AsFilterExpression())

		default:
			out.SendWithStatus(writer, err, http.StatusBadRequest)
			return
		}

		if err != nil {
			out.SendWithStatus(writer, err, http.StatusInternalServerError)
			return
		}
		writer.WriteHeader(http.StatusNoContent)
	})
}

// DoTransaction executes transaction defined by caller in request body.
// This requires both "tx" and "tx_arbitrary" to be enabled on backend.
func (rs *restServer) DoTransaction(w http.ResponseWriter, r *http.Request, backend api.Backend) {
	rs.handleBackend(w, r, backend, func(c crud.Interface, writer http.ResponseWriter, request *http.Request) {
		if !rs.cfg.Backends[backend].TxArbitraryAllowed() {
			out.SendWithStatus(writer, errArbitraryTxNotAllowed, http.StatusMethodNotAllowed)
			return
		}
		tt, err := body.ConsumeAs[api.TransactionTemplate](request)
		if err != nil {
			out.SendWithStatus(writer, err, http.StatusBadRequest)
			return
		}
		rs.l.DebugContext(request.Context(), "executing arbitrary transaction", "backend", backend)
		if err = rs.executeTx(request.Context(), c, *tt, nil); err != nil {
			out.SendWithStatus(writer, err, http.StatusInternalServerError)
			return
		}
		writer.WriteHeader(http.StatusOK)
	})
}

// DoTransactionFromTemplate executes transaction template from server configuration,
// using variables from request body. This requires "tx" to be enabled on backend.
func (rs *restServer) DoTransactionFromTemplate(w http.ResponseWriter, r *http.Request, backend api.Backend, name string) {
	rs.handleBackend(w, r, backend, func(c crud.Interface, writer http.ResponseWriter, request *http.Request) {
		if !rs.cfg.Backends[backend].TxAllowed() {
			out.SendWithStatus(writer, errTxNotAllowed, http.StatusMethodNotAllowed)
			return
		}
		tt, ok := (*rs.cfg.TransactionTemplates)[name]
		if !ok {
			out.SendWithStatus(writer, types.NewErrorWithStatus("no such transaction template: "+name,
				http.StatusNotFound), http.StatusNotFound)
			return
		}
		var vars api.UntypedDto
		// empty body is fine, template might not need any variable
		if err := json.NewDecoder(request.Body).Decode(&vars); err != nil && !errors.Is(err, io.EOF) {
			out.SendWithStatus(writer, err, http.StatusBadRequest)
			return
		}
		rs.l.DebugContext(request.Context(), "executing transaction", "backend", backend, "template", name)
		if err := rs.executeTx(request.Context(), c, tt, vars); err != nil {
			out.SendWithStatus(writer, err, http.StatusInternalServerError)
			return
		}
		writer.WriteHeader(http.StatusOK)
	})
}

// txOp is single, fully rendered and validated operation of transaction.
type txOp struct {
	typ    api.TransactionOperationType
	entity string
	obj    api.UntypedDto
	flt    query.FilterExpression
}

// resolveVars merges variables declared in template with values supplied by caller.
// Caller can only supply variables that are declared in template.
// Declared variable with null or empty object ({}) value has no default, so caller must supply it.
func resolveVars(declared *map[string]any, supplied api.UntypedDto) (map[string]any, error) {
	res := make(map[string]any)
	if declared != nil {
		maps.Copy(res, *declared)
	}
	for k, v := range supplied {
		if _, ok := res[k]; !ok {
			return nil, badTxRequest("variable '%s' is not declared in transaction template", k)
		}
		res[k] = v
	}
	for k, v := range res {
		if _, isSupplied := supplied[k]; isSupplied {
			continue
		}
		if m, isMap := v.(map[string]any); v == nil || (isMap && len(m) == 0) {
			return nil, badTxRequest("variable '%s' is required", k)
		}
	}
	return res, nil
}

func badTxRequest(format string, args ...any) error {
	return types.NewErrorWithStatus(fmt.Sprintf(format, args...), http.StatusBadRequest)
}

// prepareTx renders and validates all operations of template, so that nothing is sent to database
// unless whole transaction is well-formed.
func prepareTx(tt api.TransactionTemplate, vars map[string]any) ([]txOp, error) {
	if len(tt.Operations) == 0 {
		return nil, badTxRequest("no operations defined in transaction")
	}
	ops := make([]txOp, 0, len(tt.Operations))
	for idx, op := range tt.Operations {
		var (
			err error
			o   = txOp{typ: op.Type}
		)
		if o.entity, err = renderKey(op.Entity, vars); err != nil {
			return nil, badTxRequest("operation %d: %v", idx, err)
		}
		if !query.ValidEntityName(o.entity) {
			return nil, badTxRequest("operation %d: invalid entity name '%s'", idx, o.entity)
		}
		if op.Object != nil {
			if o.obj, err = renderMap(*op.Object, vars); err != nil {
				return nil, badTxRequest("operation %d: %v", idx, err)
			}
		}
		if op.Filter != nil {
			var (
				f   api.UntypedDto
				few *query.FilterExpressionWrapper
			)
			if f, err = renderMap(*op.Filter, vars); err != nil {
				return nil, badTxRequest("operation %d: %v", idx, err)
			}
			if few, err = fluent.Transform[query.FilterExpressionWrapper](f, dom.DefaultJsonCodec()); err != nil {
				return nil, badTxRequest("operation %d: invalid filter: %v", idx, err)
			}
			if o.flt = few.AsFilterExpression(); o.flt == nil {
				return nil, badTxRequest("operation %d: empty filter", idx)
			}
			// fail early on invalid column names/operators/values
			if _, _, err = query.ToSQL(o.flt); err != nil {
				return nil, badTxRequest("operation %d: %v", idx, err)
			}
		}
		switch op.Type {
		case api.TransactionOperationTypeCREATE:
			if len(o.obj) == 0 {
				return nil, badTxRequest("operation %d: CREATE requires object", idx)
			}
		case api.TransactionOperationTypeUPDATE:
			if len(o.obj) == 0 || o.flt == nil {
				return nil, badTxRequest("operation %d: UPDATE requires both object and filter", idx)
			}
		case api.TransactionOperationTypeDELETE:
			if o.flt == nil {
				return nil, badTxRequest("operation %d: DELETE requires filter", idx)
			}
		default:
			return nil, badTxRequest("operation %d: unsupported operation type '%s'", idx, op.Type)
		}
		ops = append(ops, o)
	}
	return ops, nil
}

// executeTx executes all operations of transaction template atomically: either all of them succeed,
// or none of them has any effect.
func (rs *restServer) executeTx(ctx context.Context, c crud.Interface, tt api.TransactionTemplate, supplied api.UntypedDto) error {
	vars, err := resolveVars(tt.Vars, supplied)
	if err != nil {
		return err
	}
	ops, err := prepareTx(tt, vars)
	if err != nil {
		return err
	}
	return c.Transaction(ctx, func(ctx context.Context, _ *sql.Tx) error {
		for idx, op := range ops {
			var opErr error
			switch op.typ {
			case api.TransactionOperationTypeCREATE:
				_, opErr = c.Create(ctx, op.entity, op.obj)
			case api.TransactionOperationTypeUPDATE:
				opErr = c.UpdateMatching(ctx, op.entity, op.obj, op.flt)
			case api.TransactionOperationTypeDELETE:
				opErr = c.DeleteMatching(ctx, op.entity, op.flt)
			}
			if opErr != nil {
				rs.l.WarnContext(ctx, "transaction operation failed", "index", idx, "type", op.typ,
					"entity", op.entity, "error", opErr)
				return opErr
			}
		}
		return nil
	})
}

var (
	errTxNotAllowed = types.NewErrorWithStatus("transactions are not allowed by configuration",
		http.StatusMethodNotAllowed)
	errArbitraryTxNotAllowed = types.NewErrorWithStatus("arbitrary transactions are not allowed by configuration",
		http.StatusMethodNotAllowed)
)
