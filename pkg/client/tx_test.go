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
	"context"
	"encoding/json"
	"net/http"
	"testing"

	. "github.com/jarcoal/httpmock"
	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/query"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTxExecuteTemplate(t *testing.T) {
	Activate()
	defer DeactivateAndReset()
	var got api.UntypedDto
	RegisterResponder("POST", "http://loopback/geo/_transaction/delete_country",
		func(r *http.Request) (*http.Response, error) {
			require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
			return NewStringResponse(http.StatusOK, ""), nil
		})
	RegisterResponder("POST", "http://loopback/geo/_transaction/missing",
		NewStringResponder(http.StatusNotFound, "no such transaction template: missing"))

	tx, err := NewTx("http://loopback", "geo", api.WithHTTPClient(&mockDoer{}))
	require.NoError(t, err)
	require.NoError(t, tx.ExecuteTemplate(context.Background(), "delete_country", api.UntypedDto{"id": 1}))
	assert.Equal(t, api.UntypedDto{"id": float64(1)}, got)

	err = tx.ExecuteTemplate(context.Background(), "missing", nil)
	assert.ErrorContains(t, err, "404")
}

func TestTxExecute(t *testing.T) {
	Activate()
	defer DeactivateAndReset()
	var got api.TransactionTemplate
	RegisterResponder("POST", "http://loopback/geo/_transaction",
		func(r *http.Request) (*http.Response, error) {
			require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
			return NewStringResponse(http.StatusOK, ""), nil
		})

	del, err := TxDelete("city", query.SimpleExpr("country_id", query.OpEq, 3))
	require.NoError(t, err)
	upd, err := TxUpdate("country", api.UntypedDto{"name": "x"}, query.In("id", []any{3, 4}))
	require.NoError(t, err)

	tx, err := NewTx("http://loopback", "geo", api.WithHTTPClient(&mockDoer{}))
	require.NoError(t, err)
	require.NoError(t, tx.Execute(context.Background(), api.TransactionTemplate{
		Operations: []api.TransactionOperation{TxCreate("country", api.UntypedDto{"name": "y"}), upd, del},
	}))
	require.Len(t, got.Operations, 3)
	assert.Equal(t, api.TransactionOperationTypeCREATE, got.Operations[0].Type)
	assert.Equal(t, api.UntypedDto{"in": map[string]any{"name": "id", "val": []any{float64(3), float64(4)}}},
		*got.Operations[1].Filter)
	assert.Equal(t, api.UntypedDto{"simple": map[string]any{"name": "country_id", "op": "=", "val": float64(3)}},
		*got.Operations[2].Filter)
}
