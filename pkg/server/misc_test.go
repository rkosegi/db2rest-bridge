/*
Copyright 2025 Richard Kosegi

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
	"testing"

	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/query"
	"github.com/stretchr/testify/assert"
)

func TestExtractIds(t *testing.T) {
	var (
		ids []any
		err error
	)
	ids, err = extractIds([]api.UntypedDto{
		{
			"col1": 1,
			"id":   4,
		},
	}, "id")
	assert.NoError(t, err)
	assert.Equal(t, []any{4}, ids)

	_, err = extractIds([]api.UntypedDto{
		{
			"col1": 1,
		},
	}, "id")
	assert.Error(t, err)
}

func TestTextCap(t *testing.T) {
	assert.Equal(t, "a ...", textCap("abcdefghijkl", 5))
	assert.Equal(t, "", textCap("", 5))
	assert.Equal(t, "", textCap("", 0))
	assert.Equal(t, "", textCap("012345", 0))
	assert.Equal(t, "abc", textCap("abc", 3))
	assert.Equal(t, "a", textCap("a", 2))
	assert.Equal(t, "ab", textCap("abcdef", 2))
}

func TestRenderString(t *testing.T) {
	vars := map[string]any{"monde": "World", "id": float64(5), "flag": true, "nothing": nil}
	for in, exp := range map[string]any{
		"Hello":             "Hello",
		"Hello {{.monde }}": "Hello World",
		"{{ .monde }}":      "World",
		// single variable reference keeps type of value
		"{{ .id }}":        float64(5),
		"{{.flag}}":        true,
		"{{ .nothing }}":   nil,
		"id-{{ .id }}":     "id-5",
		"{{ .id }}{{.id}}": "55",
	} {
		v, err := renderString(in, vars)
		assert.NoError(t, err, in)
		assert.Equal(t, exp, v, in)
	}
	for _, in := range []string{"Hello {{.xyz }}", "{{ .xyz }}", "Hello {{", "{{ .id | nofunc }}"} {
		_, err := renderString(in, vars)
		assert.Error(t, err, in)
	}
}

func TestRenderMap(t *testing.T) {
	in := map[string]any{
		"simple": map[string]any{"name": "{{ .col }}", "op": "=", "val": "{{ .id }}"},
		"in":     map[string]any{"val": []any{"{{ .id }}", 7, "x"}},
		"num":    1,
	}
	out, err := renderMap(in, map[string]any{"id": 3, "col": "country_id"})
	assert.NoError(t, err)
	assert.Equal(t, api.UntypedDto{
		"simple": api.UntypedDto{"name": "country_id", "op": "=", "val": 3},
		"in":     api.UntypedDto{"val": []any{3, 7, "x"}},
		"num":    1,
	}, out)
	// input is not modified
	assert.Equal(t, "{{ .id }}", in["simple"].(map[string]any)["val"])

	_, err = renderMap(map[string]any{"{{ .missing }}": 1}, nil)
	assert.Error(t, err)
}

func TestResolveVars(t *testing.T) {
	declared := &map[string]any{"id": map[string]any{}, "salary": nil, "currency": "EUR"}
	vars, err := resolveVars(declared, api.UntypedDto{"id": 1, "salary": 1000})
	assert.NoError(t, err)
	assert.Equal(t, map[string]any{"id": 1, "salary": 1000, "currency": "EUR"}, vars)

	// default can be overridden
	vars, err = resolveVars(declared, api.UntypedDto{"id": 1, "salary": 1000, "currency": "USD"})
	assert.NoError(t, err)
	assert.Equal(t, "USD", vars["currency"])

	// required variable is missing
	_, err = resolveVars(declared, api.UntypedDto{"id": 1})
	assert.ErrorContains(t, err, "'salary' is required")

	// undeclared variable
	_, err = resolveVars(declared, api.UntypedDto{"id": 1, "salary": 1, "bonus": 2})
	assert.ErrorContains(t, err, "'bonus' is not declared")

	// nothing declared, nothing supplied
	vars, err = resolveVars(nil, nil)
	assert.NoError(t, err)
	assert.Empty(t, vars)
}

func TestPrepareTxValidation(t *testing.T) {
	flt := &api.UntypedDto{"simple": map[string]any{"name": "id", "op": "=", "val": "{{ .id }}"}}
	obj := &api.UntypedDto{"name": "x"}
	vars := map[string]any{"id": 1}
	for name, op := range map[string]api.TransactionOperation{
		"create without object": {Type: api.TransactionOperationTypeCREATE, Entity: "e"},
		"update without filter": {Type: api.TransactionOperationTypeUPDATE, Entity: "e", Object: obj},
		"update without object": {Type: api.TransactionOperationTypeUPDATE, Entity: "e", Filter: flt},
		"delete without filter": {Type: api.TransactionOperationTypeDELETE, Entity: "e"},
		"unknown type":          {Type: "TRUNCATE", Entity: "e", Filter: flt},
		"empty entity":          {Type: api.TransactionOperationTypeDELETE, Filter: flt},
		"entity with backtick":  {Type: api.TransactionOperationTypeDELETE, Entity: "e`; DROP TABLE x; --", Filter: flt},
		"undefined var":         {Type: api.TransactionOperationTypeDELETE, Entity: "{{ .table }}", Filter: flt},
		"empty filter":          {Type: api.TransactionOperationTypeDELETE, Entity: "e", Filter: &api.UntypedDto{}},
		"invalid filter op":     {Type: api.TransactionOperationTypeDELETE, Entity: "e", Filter: &api.UntypedDto{"simple": map[string]any{"name": "id", "op": "eq", "val": 1}}},
		"invalid filter column": {Type: api.TransactionOperationTypeDELETE, Entity: "e", Filter: &api.UntypedDto{"simple": map[string]any{"name": "1=1 OR id", "op": "=", "val": 1}}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := prepareTx(api.TransactionTemplate{Operations: []api.TransactionOperation{op}}, vars)
			assert.Error(t, err)
		})
	}
	_, err := prepareTx(api.TransactionTemplate{}, vars)
	assert.Error(t, err)

	ops, err := prepareTx(api.TransactionTemplate{Operations: []api.TransactionOperation{
		{Type: api.TransactionOperationTypeUPDATE, Entity: "e", Object: obj, Filter: flt},
	}}, vars)
	assert.NoError(t, err)
	assert.Len(t, ops, 1)
	assert.Equal(t, "`id` = ?", func() string { s, _, _ := query.ToSQL(ops[0].flt); return s }())
}
