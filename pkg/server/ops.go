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
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/crud"
	"github.com/rkosegi/db2rest-bridge/pkg/query"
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
