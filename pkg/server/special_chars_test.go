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
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/client"
	"github.com/rkosegi/db2rest-bridge/pkg/query"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// values that have special meaning in URL (path or query) and must survive round-trip unchanged
var specialValues = map[string]string{
	"slash":             "/tmp/file.txt",
	"slash in middle":   "dir/file.txt",
	"parent dir":        "../etc/passwd",
	"space and plus":    "a b+c",
	"query delimiters":  "x?y#z&w=1",
	"percent":           "50%",
	"encoded sequence":  "100%2F%20",
	"backslash":         `C:\dir\file`,
	"semicolon":         "a;b,c",
	"quotes":            `it's "quoted"`,
	"unicode":           "ščťž €",
	"sql like wildcard": "under_score",
}

func listByFilename(t *testing.T, h http.Handler, filename string) api.PagedResult {
	t.Helper()
	flt, err := query.EncodeFilter(query.SimpleExpr("filename", query.OpEq, filename))
	require.NoError(t, err)
	code, body := call(t, h, http.MethodGet, "/geo/file?filter="+url.QueryEscape(string(flt)), nil)
	require.Equal(t, http.StatusOK, code, body)
	var res api.PagedResult
	require.NoError(t, json.Unmarshal([]byte(body), &res))
	return res
}

func TestSpecialCharactersREST(t *testing.T) {
	h := newTestServer(t)
	for name, val := range specialValues {
		t.Run(name, func(t *testing.T) {
			p := "/geo/file/" + url.PathEscape(val)

			code, body := call(t, h, http.MethodPost, "/geo/file", map[string]any{"id": val, "filename": val})
			require.Equal(t, http.StatusCreated, code, body)
			var created api.UntypedDto
			require.NoError(t, json.Unmarshal([]byte(body), &created))
			assert.Equal(t, val, created["id"], "created item must be returned")

			code, body = call(t, h, http.MethodHead, p, nil)
			assert.Equal(t, http.StatusNoContent, code, body)

			code, body = call(t, h, http.MethodGet, p, nil)
			require.Equal(t, http.StatusOK, code, body)
			var item api.UntypedDto
			require.NoError(t, json.Unmarshal([]byte(body), &item))
			assert.Equal(t, val, item["id"])
			assert.Equal(t, val, item["filename"])

			res := listByFilename(t, h, val)
			require.Equal(t, 1, *res.TotalCount)
			assert.Equal(t, val, (*res.Data)[0]["id"])

			code, body = call(t, h, http.MethodPut, p, map[string]any{"filename": val + "/new"})
			require.Equal(t, http.StatusAccepted, code, body)
			assert.Equal(t, 1, *listByFilename(t, h, val+"/new").TotalCount)

			code, body = call(t, h, http.MethodDelete, p, nil)
			require.Equal(t, http.StatusNoContent, code, body)
			code, body = call(t, h, http.MethodGet, p, nil)
			assert.Equal(t, http.StatusNotFound, code, body)
		})
	}
}

func TestSpecialCharactersClient(t *testing.T) {
	srv := httptest.NewServer(newTestServer(t))
	t.Cleanup(srv.Close)
	c, err := client.New[api.UntypedDto](srv.URL+"/api/v1", "geo", "file")
	require.NoError(t, err)
	ctx := context.Background()

	for name, val := range specialValues {
		t.Run(name, func(t *testing.T) {
			created, err := c.Create(ctx, &api.UntypedDto{"id": val, "filename": val})
			require.NoError(t, err)
			require.NotNil(t, created)
			assert.Equal(t, val, (*created)["id"])

			item, err := c.Get(ctx, val)
			require.NoError(t, err)
			assert.Equal(t, val, (*item)["filename"])

			items, total, err := c.List(ctx, query.NewBuilder().
				Filter(query.SimpleExpr("filename", query.OpEq, val)).Build())
			require.NoError(t, err)
			require.Equal(t, 1, total)
			assert.Equal(t, val, (*items[0])["id"])

			_, err = c.Update(ctx, val, &api.UntypedDto{"id": val, "filename": "updated"})
			require.NoError(t, err)
			item, err = c.Get(ctx, val)
			require.NoError(t, err)
			assert.Equal(t, "updated", (*item)["filename"])

			require.NoError(t, c.Delete(ctx, val))
			_, err = c.Get(ctx, val)
			assert.Error(t, err)
		})
	}
}
