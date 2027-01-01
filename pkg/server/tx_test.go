/*
Copyright 2026 Richard Kosegi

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
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/crud"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var geoSchema = []string{
	"CREATE TABLE country (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(200) NOT NULL)",
	"CREATE TABLE city (id INTEGER PRIMARY KEY AUTOINCREMENT, country_id INTEGER NOT NULL REFERENCES country(id), " +
		"name VARCHAR(200) NOT NULL)",
	"INSERT INTO country (id, name) VALUES (1, 'Slovakia'), (2, 'Czechia')",
	"INSERT INTO city (country_id, name) VALUES (1, 'Bratislava'), (1, 'Kosice'), (2, 'Praha')",
	"CREATE TABLE file (id VARCHAR(200) PRIMARY KEY, filename VARCHAR(200) NOT NULL)",
}

func simpleFilter(name, op string, val any) *api.UntypedDto {
	return &api.UntypedDto{"simple": map[string]any{"name": name, "op": op, "val": val}}
}

func sqliteBackend(tx, arbitrary bool) *api.BackendConfig {
	return &api.BackendConfig{
		Driver:      new(api.Sqlite),
		Dsn:         "file::memory:?_pragma=foreign_keys(1)",
		Create:      new(true),
		Update:      new(true),
		Delete:      new(true),
		Tx:          new(tx),
		TxArbitrary: new(arbitrary),
		InitQueries: &geoSchema,
	}
}

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	cfg := &api.Config{
		Backends: api.Backends{
			"geo":       sqliteBackend(true, false),
			"geo_any":   sqliteBackend(true, true),
			"geo_no_tx": sqliteBackend(false, false),
		},
		TransactionTemplates: &map[string]api.TransactionTemplate{
			"delete_country": {
				Vars: &map[string]any{"id": map[string]any{}},
				Operations: []api.TransactionOperation{
					{Type: api.TransactionOperationTypeDELETE, Entity: "city", Filter: simpleFilter("country_id", "=", "{{ .id }}")},
					{Type: api.TransactionOperationTypeDELETE, Entity: "country", Filter: simpleFilter("id", "=", "{{ .id }}")},
				},
			},
			// 2nd operation violates foreign key, so city created by 1st operation must be rolled back
			"broken": {
				Vars: &map[string]any{"id": map[string]any{}},
				Operations: []api.TransactionOperation{
					{Type: api.TransactionOperationTypeCREATE, Entity: "city", Object: &api.UntypedDto{"country_id": "{{ .id }}", "name": "Nitra"}},
					{Type: api.TransactionOperationTypeDELETE, Entity: "country", Filter: simpleFilter("id", "=", "{{ .id }}")},
				},
			},
			"rename_cities": {
				Vars: &map[string]any{"suffix": " (city)"},
				Operations: []api.TransactionOperation{
					{Type: api.TransactionOperationTypeUPDATE, Entity: "city", Object: &api.UntypedDto{"name": "renamed{{ .suffix }}"},
						Filter: simpleFilter("country_id", "=", 2)},
				},
			},
		},
	}
	require.NoError(t, cfg.CheckAndNormalize())
	rs := &restServer{cfg: cfg, crudMap: make(crud.NameToCrudMap), l: slog.Default()}
	for n, be := range cfg.Backends {
		require.NoError(t, be.Open(context.Background()))
		rs.crudMap[n] = crud.New(be, slog.Default())
	}
	t.Cleanup(func() {
		_ = rs.Close()
		for _, be := range cfg.Backends {
			_ = be.Close()
		}
	})
	return api.HandlerWithOptions(rs, api.GorillaServerOptions{BaseURL: "/api/v1", BaseRouter: newRouter()})
}

func call(t *testing.T, h http.Handler, method, path string, body any) (int, string) {
	t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		data, err := json.Marshal(body)
		require.NoError(t, err)
		rd = bytes.NewReader(data)
	}
	req := httptest.NewRequest(method, "/api/v1"+path, rd)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func count(t *testing.T, h http.Handler, backend, entity string) int {
	t.Helper()
	code, body := call(t, h, http.MethodGet, "/"+backend+"/"+entity, nil)
	require.Equal(t, http.StatusOK, code, body)
	var res api.PagedResult
	require.NoError(t, json.Unmarshal([]byte(body), &res))
	return *res.TotalCount
}

func TestTransactionTemplateEndpoint(t *testing.T) {
	h := newTestServer(t)

	t.Run("commit", func(t *testing.T) {
		code, body := call(t, h, http.MethodPost, "/geo/_transaction/delete_country", map[string]any{"id": 1})
		require.Equal(t, http.StatusOK, code, body)
		assert.Equal(t, 1, count(t, h, "geo", "country"))
		assert.Equal(t, 1, count(t, h, "geo", "city"))
	})

	t.Run("rollback on constraint violation", func(t *testing.T) {
		code, body := call(t, h, http.MethodPost, "/geo/_transaction/broken", map[string]any{"id": 2})
		assert.Equal(t, http.StatusConflict, code, body)
		assert.Contains(t, body, "FOREIGN KEY")
		assert.Equal(t, 1, count(t, h, "geo", "country"))
		assert.Equal(t, 1, count(t, h, "geo", "city"), "city created in failed transaction must be rolled back")
	})

	t.Run("template with defaults and empty body", func(t *testing.T) {
		code, body := call(t, h, http.MethodPost, "/geo/_transaction/rename_cities", nil)
		require.Equal(t, http.StatusOK, code, body)
		_, body = call(t, h, http.MethodGet, "/geo/city", nil)
		assert.Contains(t, body, "renamed (city)")
	})

	t.Run("injection through variable has no effect", func(t *testing.T) {
		code, body := call(t, h, http.MethodPost, "/geo/_transaction/delete_country",
			map[string]any{"id": "0' OR '1'='1"})
		require.Equal(t, http.StatusOK, code, body)
		assert.Equal(t, 1, count(t, h, "geo", "country"))
	})

	t.Run("client errors", func(t *testing.T) {
		for name, tc := range map[string]struct {
			path   string
			body   any
			status int
		}{
			"missing variable":    {"/geo/_transaction/delete_country", map[string]any{}, http.StatusBadRequest},
			"undeclared variable": {"/geo/_transaction/delete_country", map[string]any{"id": 2, "x": 1}, http.StatusBadRequest},
			"unknown template":    {"/geo/_transaction/nope", nil, http.StatusNotFound},
			"unknown backend":     {"/nope/_transaction/delete_country", nil, http.StatusBadRequest},
			"tx disabled":         {"/geo_no_tx/_transaction/delete_country", map[string]any{"id": 2}, http.StatusMethodNotAllowed},
		} {
			t.Run(name, func(t *testing.T) {
				code, body := call(t, h, http.MethodPost, tc.path, tc.body)
				assert.Equal(t, tc.status, code, body)
			})
		}
		assert.Equal(t, 1, count(t, h, "geo", "country"))
	})
}

func TestArbitraryTransactionEndpoint(t *testing.T) {
	h := newTestServer(t)
	tt := api.TransactionTemplate{
		Vars: &map[string]any{"name": "Hungary"},
		Operations: []api.TransactionOperation{
			{Type: api.TransactionOperationTypeCREATE, Entity: "country", Object: &api.UntypedDto{"id": 3, "name": "{{ .name }}"}},
			{Type: api.TransactionOperationTypeCREATE, Entity: "city", Object: &api.UntypedDto{"country_id": 3, "name": "Budapest"}},
		},
	}

	// only templates are enabled on this backend
	code, body := call(t, h, http.MethodPost, "/geo/_transaction", tt)
	assert.Equal(t, http.StatusMethodNotAllowed, code, body)
	assert.Equal(t, 2, count(t, h, "geo", "country"))

	code, body = call(t, h, http.MethodPost, "/geo_any/_transaction", tt)
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, 3, count(t, h, "geo_any", "country"))
	assert.Equal(t, 4, count(t, h, "geo_any", "city"))

	code, body = call(t, h, http.MethodPost, "/geo_any/_transaction", api.TransactionTemplate{})
	assert.Equal(t, http.StatusBadRequest, code, body)
}

func TestInvalidEntityNameIsRejected(t *testing.T) {
	h := newTestServer(t)
	code, _ := call(t, h, http.MethodGet, "/geo/city%60%20WHERE%201%3D1%20--", nil)
	assert.Equal(t, http.StatusBadRequest, code)
}
