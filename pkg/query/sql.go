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
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/rkosegi/db2rest-bridge/pkg/types"
)

var (
	// identifierRE matches plain column name, optionally qualified by table name (table.column)
	identifierRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]*(\.[A-Za-z_][A-Za-z0-9_$]*)?$`)

	simpleOps = map[Op]bool{
		OpEq: true, OpNe: true, OpNe2: true, OpGt: true, OpLt: true, Op(">="): true, Op("<="): true,
		OpLike: true, OpNotLike: true,
	}
	junctionOps = map[Op]bool{OpAnd: true, OpOr: true}
	unaryOps    = map[Op]bool{OpIsNull: true, OpIsNotNull: true}
)

func errInvalidFilter(format string, args ...any) error {
	return types.NewErrorWithStatus("invalid filter: "+fmt.Sprintf(format, args...), http.StatusBadRequest)
}

// ValidEntityName checks that entity (table) name can be safely enclosed in backticks.
func ValidEntityName(name string) bool {
	return name != "" && len(name) <= 64 && !strings.ContainsAny(name, "`\x00")
}

// QuoteIdentifier validates and quotes column name (or table.column) using backticks.
// Backticks are understood by both MySQL and SQLite.
func QuoteIdentifier(name string) (string, error) {
	if !identifierRE.MatchString(name) {
		return "", errInvalidFilter("illegal column name '%s'", name)
	}
	return "`" + strings.ReplaceAll(name, ".", "`.`") + "`", nil
}

func normalizeOp(op Op, allowed map[Op]bool) (Op, error) {
	n := Op(strings.ToUpper(strings.Join(strings.Fields(string(op)), " ")))
	if !allowed[n] {
		return "", errInvalidFilter("unsupported operator '%s'", op)
	}
	return n, nil
}

func checkScalar(v any) error {
	switch v.(type) {
	case map[string]any, []any:
		return errInvalidFilter("value must be scalar, got %T", v)
	}
	return nil
}

// ToSQL renders filter expression as SQL fragment (without WHERE keyword) with placeholders ("?")
// in place of all values, which are returned as second value in order of appearance.
// Column names and operators are validated, so the result is safe to concatenate into query.
// Unlike String(), which is meant for logging, this is what should be sent to database.
func ToSQL(fe FilterExpression) (string, []any, error) {
	var args []any
	sql, err := toSQL(fe, &args)
	return sql, args, err
}

func toSQL(fe FilterExpression, args *[]any) (string, error) {
	if fe == nil {
		return "", errInvalidFilter("empty expression")
	}
	if fe == DefaultFilter {
		return "1 = 1", nil
	}
	switch e := fe.(type) {
	case *simpleExpr:
		col, err := QuoteIdentifier(e.name)
		if err != nil {
			return "", err
		}
		op, err := normalizeOp(e.op, simpleOps)
		if err != nil {
			return "", err
		}
		if err = checkScalar(e.val); err != nil {
			return "", err
		}
		*args = append(*args, e.val)
		return fmt.Sprintf("%s %s ?", col, op), nil

	case *junctionExpr:
		op, err := normalizeOp(e.op, junctionOps)
		if err != nil {
			return "", err
		}
		if len(e.sub) == 0 {
			return "", errInvalidFilter("junction requires at least one sub-expression")
		}
		parts := make([]string, len(e.sub))
		for i, sub := range e.sub {
			if parts[i], err = toSQL(sub, args); err != nil {
				return "", err
			}
			parts[i] = "(" + parts[i] + ")"
		}
		return strings.Join(parts, " "+string(op)+" "), nil

	case *notExpr:
		sub, err := toSQL(e.expr, args)
		if err != nil {
			return "", err
		}
		return "NOT (" + sub + ")", nil

	case *inExpr:
		col, err := QuoteIdentifier(e.name)
		if err != nil {
			return "", err
		}
		if len(e.val) == 0 {
			return "", errInvalidFilter("IN requires at least one value")
		}
		for _, v := range e.val {
			if err = checkScalar(v); err != nil {
				return "", err
			}
		}
		*args = append(*args, e.val...)
		return fmt.Sprintf("%s IN (%s)", col, strings.TrimSuffix(strings.Repeat("?,", len(e.val)), ",")), nil

	case *unExpr:
		col, err := QuoteIdentifier(e.name)
		if err != nil {
			return "", err
		}
		op, err := normalizeOp(e.op, unaryOps)
		if err != nil {
			return "", err
		}
		return col + " " + string(op), nil

	case *betweenExpr:
		col, err := QuoteIdentifier(e.name)
		if err != nil {
			return "", err
		}
		if err = checkScalar(e.left); err != nil {
			return "", err
		}
		if err = checkScalar(e.right); err != nil {
			return "", err
		}
		*args = append(*args, e.left, e.right)
		return col + " BETWEEN ? AND ?", nil
	}
	return "", errInvalidFilter("unsupported expression type %T", fe)
}

// OrdersToSQL renders ORDER BY items (without ORDER BY keyword), with validated column names.
func OrdersToSQL(orders Orders) (string, error) {
	parts := make([]string, len(orders))
	for i, o := range orders {
		col, err := QuoteIdentifier(o.Name())
		if err != nil {
			return "", err
		}
		dir := "ASC"
		if !o.Asc() {
			dir = "DESC"
		}
		parts[i] = col + " " + dir
	}
	return strings.Join(parts, ", "), nil
}
