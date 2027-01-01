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

package client

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/query"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const fileId = "/tmp/dir name/50%&x?.txt"

// fakeServer serves single entity instance under ID fileId and records how requests arrived.
func fakeServer(t *testing.T, gotPath, gotFilter *string) *httptest.Server {
	item := api.UntypedDto{"id": fileId, "filename": fileId}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*gotPath = r.URL.EscapedPath()
		*gotFilter = r.URL.Query().Get("filter")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.EscapedPath() {
		case "/api/v1/demo/file/%2Ftmp%2Fdir%20name%2F50%25&x%3F.txt":
			_ = json.NewEncoder(w).Encode(item)
		case "/api/v1/demo/file":
			_ = json.NewEncoder(w).Encode(api.PagedResult{Data: &[]api.UntypedDto{item}, TotalCount: new(1), Offset: new(float32(0))})
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"not found"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func writeConfig(t *testing.T, url string) string {
	p := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(p, []byte("active_client_profile: local\nclient_profiles:\n  local:\n    url: "+
		url+"/api/v1\n"), 0o600))
	return p
}

func runCmd(t *testing.T, args ...string) (string, error) {
	cmd := New()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestGetWithSpecialCharacters(t *testing.T) {
	var gotPath, gotFilter string
	cfg := writeConfig(t, fakeServer(t, &gotPath, &gotFilter).URL)

	for _, args := range [][]string{
		{"get", "--config", cfg, "--backend", "demo", "--entity", "file", "--id", fileId},
		{"get", "--config", cfg, "--backend", "demo", "--entity", "file", fileId},
	} {
		out, err := runCmd(t, args...)
		require.NoError(t, err)
		assert.Equal(t, "/api/v1/demo/file/%2Ftmp%2Fdir%20name%2F50%25&x%3F.txt", gotPath)
		var item api.UntypedDto
		require.NoError(t, json.Unmarshal([]byte(out), &item))
		assert.Equal(t, fileId, item["filename"])
		assert.Contains(t, out, fileId, "output must not escape characters")
	}
}

func TestListWithFilterWithSpecialCharacters(t *testing.T) {
	var gotPath, gotFilter string
	cfg := writeConfig(t, fakeServer(t, &gotPath, &gotFilter).URL)

	flt, err := query.EncodeFilter(query.SimpleExpr("filename", query.OpEq, fileId))
	require.NoError(t, err)
	out, err := runCmd(t, "list", "--config", cfg, "--backend", "demo", "--entity", "file", "--filter", string(flt))
	require.NoError(t, err)

	fe, err := query.DecodeFilter(gotFilter)
	require.NoError(t, err)
	assert.Equal(t, query.SimpleExpr("filename", query.OpEq, fileId).String(), fe.String())

	var res api.PagedResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	assert.Equal(t, fileId, (*res.Data)[0]["id"])
}

func TestClientErrors(t *testing.T) {
	var gotPath, gotFilter string
	cfg := writeConfig(t, fakeServer(t, &gotPath, &gotFilter).URL)
	for name, args := range map[string][]string{
		"missing id":      {"get", "--config", cfg, "--backend", "demo", "--entity", "file"},
		"missing backend": {"get", "--config", cfg, "--entity", "file", "--id", "1"},
		"missing entity":  {"list", "--config", cfg, "--backend", "demo"},
		"bad filter":      {"list", "--config", cfg, "--backend", "demo", "--entity", "file", "--filter", "{"},
		"unknown profile": {"backends", "--config", cfg, "--profile", "nope"},
		"not found":       {"get", "--config", cfg, "--backend", "demo", "--entity", "file", "--id", "other"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := runCmd(t, args...)
			assert.Error(t, err)
		})
	}
}
