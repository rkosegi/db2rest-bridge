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

package query

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestToSQL(t *testing.T) {
	for name, tc := range map[string]struct {
		fe   FilterExpression
		sql  string
		args []any
	}{
		"simple": {SimpleExpr("age", OpGt, 5), "`age` > ?", []any{5}},
		"simple with lowercase op": {SimpleExpr("name", Op("like"), "A%"),
			"`name` LIKE ?", []any{"A%"}},
		"qualified column": {SimpleExpr("t.age", OpEq, 1), "`t`.`age` = ?", []any{1}},
		"default filter":   {DefaultFilter, "1 = 1", nil},
		"junction": {Junction(OpOr, SimpleExpr("a", OpEq, 1), UnaryExpr("b", OpIsNull)),
			"(`a` = ?) OR (`b` IS NULL)", []any{1}},
		"not":     {Not(SimpleExpr("a", OpLt, 3)), "NOT (`a` < ?)", []any{3}},
		"in":      {In("id", []any{1, "x", 3}), "`id` IN (?,?,?)", []any{1, "x", 3}},
		"between": {BetweenExpr("n", 1, 9), "`n` BETWEEN ? AND ?", []any{1, 9}},
		"value with quotes is just bound": {SimpleExpr("id", OpEq, "1' OR '1'='1"),
			"`id` = ?", []any{"1' OR '1'='1"}},
	} {
		t.Run(name, func(t *testing.T) {
			sql, args, err := ToSQL(tc.fe)
			assert.NoError(t, err)
			assert.Equal(t, tc.sql, sql)
			assert.Equal(t, tc.args, args)
		})
	}
}

func TestToSQLRejectsInvalid(t *testing.T) {
	for name, fe := range map[string]FilterExpression{
		"nil":                   nil,
		"injection in column":   SimpleExpr("id = 1 OR 1", OpEq, 1),
		"backtick in column":    SimpleExpr("id`", OpEq, 1),
		"injection in operator": SimpleExpr("id", Op("= 1 OR 1 ="), 1),
		"unknown operator":      SimpleExpr("id", Op("eq"), 1),
		"bad junction op":       Junction(Op("XOR"), SimpleExpr("a", OpEq, 1)),
		"empty junction":        Junction(OpAnd),
		"empty in":              In("id", []any{}),
		"non-scalar value":      SimpleExpr("id", OpEq, map[string]any{"x": 1}),
		"bad unary op":          UnaryExpr("id", OpEq),
		"nested invalid":        Not(SimpleExpr("1x", OpEq, 1)),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := ToSQL(fe)
			assert.Error(t, err)
		})
	}
}

func TestOrdersToSQL(t *testing.T) {
	s, err := OrdersToSQL(Orders{OrderBy("a", true), OrderBy("b", false)})
	assert.NoError(t, err)
	assert.Equal(t, "`a` ASC, `b` DESC", s)
	_, err = OrdersToSQL(Orders{OrderBy("a; DROP TABLE x", true)})
	assert.Error(t, err)
}
