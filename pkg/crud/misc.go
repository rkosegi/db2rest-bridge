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
	"database/sql"
	"slices"
	"strings"

	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/samber/lo"
)

const (
	sqlWhereFragment = "WHERE "
)

// baseTypeName normalizes database type name, so it can be compared regardless of driver.
// MySQL driver reports bare names ("VARCHAR"), while SQLite reports type as it was declared ("varchar(32)").
func baseTypeName(ct *sql.ColumnType) string {
	name := ct.DatabaseTypeName()
	if i := strings.IndexByte(name, '('); i >= 0 {
		name = name[:i]
	}
	return strings.ToUpper(strings.TrimSpace(name))
}

func mapValue(ct *sql.ColumnType, val any) any {
	switch baseTypeName(ct) {
	case "DATETIME", "TIMESTAMP":
		x := &sql.NullTime{}
		if err := x.Scan(val); err == nil {
			return x.Time
		}
	case "DECIMAL":
		x := &sql.NullFloat64{}
		if err := x.Scan(val); err == nil {
			return x.Float64
		}
	case "VARCHAR", "ENUM", "CHAR", "TEXT":
		x := &sql.NullString{}
		if err := x.Scan(val); err == nil {
			return x.String
		}
	}
	// TODO: more types?
	return val
}

func getRowMetadata(rows *sql.Rows) ([]string, []*sql.ColumnType, error) {
	var (
		err      error
		cols     []string
		colTypes []*sql.ColumnType
	)
	if cols, err = rows.Columns(); err != nil {
		return nil, nil, err
	}
	if colTypes, err = rows.ColumnTypes(); err != nil {
		return nil, nil, err
	}
	return cols, colTypes, nil
}

func mapEntity(rows *sql.Rows, columns []string, columnTypes []*sql.ColumnType) (res api.UntypedDto, err error) {
	values := make([]any, len(columns))
	for i := range values {
		values[i] = new(any)
	}
	res = make(api.UntypedDto, len(values))
	if err = rows.Scan(values...); err != nil {
		return nil, err
	}
	for i, column := range columns {
		res[column] = mapValue(columnTypes[i], *(values[i].(*any)))
	}
	return res, nil
}

func makeReplaceQuery(entity string, body api.UntypedDto) (string, []any) {
	return makeInsertOrReplaceQuery("REPLACE", entity, body)
}

func makeInsertQuery(entity string, body api.UntypedDto) (string, []any) {
	return makeInsertOrReplaceQuery("INSERT", entity, body)
}

func makeInsertOrReplaceQuery(verb, entity string, body api.UntypedDto) (string, []any) {
	sb := strings.Builder{}
	csb := strings.Builder{}
	vsb := strings.Builder{}
	sb.WriteString(verb)
	sb.WriteString(" INTO `")
	sb.WriteString(entity)
	sb.WriteString("` ")
	cols := lo.Keys(body)
	slices.Sort(cols)
	colCount := len(cols)
	values := make([]any, 0)
	csb.WriteRune('(')
	vsb.WriteString(" VALUES(")
	for i := range colCount {
		col := cols[i]
		csb.WriteRune('`')
		csb.WriteString(col)
		csb.WriteRune('`')
		vsb.WriteRune('?')
		if i < colCount-1 {
			csb.WriteRune(',')
			vsb.WriteRune(',')
		}
		values = append(values, body[col])
	}
	csb.WriteRune(')')
	vsb.WriteRune(')')
	sb.WriteString(csb.String())
	sb.WriteString(vsb.String())
	return sb.String(), values
}

func makeUpdateByIdQuery(d *dialect, entity, idColumn string, body api.UntypedDto) (string, []any) {
	sb, values := makeUpdateQuery(entity, body)
	sb.WriteString(makeByIdFilter(idColumn, d.mutationLimit))
	return sb.String(), values
}

func makeUpdateByFilterQuery(entity string, body api.UntypedDto, filter string) (string, []any) {
	sb, values := makeUpdateQuery(entity, body)
	sb.WriteString(sqlWhereFragment)
	sb.WriteString(filter)
	return sb.String(), values
}

// makeUpdateQuery assembles `UPDATE <entity> SET k1=?, .... ` query, without where expression.
// body is decomposed to sequence of SET statements and value is appended to slice which is returned from function.
func makeUpdateQuery(entity string, body api.UntypedDto) (*strings.Builder, []any) {
	sb := strings.Builder{}
	sb.WriteString("UPDATE `")
	sb.WriteString(entity)
	sb.WriteString("` SET ")
	cols := lo.Keys(body)
	slices.Sort(cols)
	colCount := len(cols)
	values := make([]any, 0)
	for i := range colCount {
		col := cols[i]
		sb.WriteRune('`')
		sb.WriteString(col)
		sb.WriteString("` = ?")
		values = append(values, body[col])
		if i < colCount-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteRune(' ')
	return &sb, values
}

// makeDeleteQueryPrefix generates `DELETE FROM <entity> `
func makeDeleteQueryPrefix(entity string) string {
	sb := strings.Builder{}
	sb.WriteString("DELETE FROM `")
	sb.WriteString(entity)
	sb.WriteString("` ")
	return sb.String()
}

// makeDeleteByIdQuery generates `DELETE FROM <entity> WHERE <id> = ? LIMIT 1` query
// (LIMIT is omitted when dialect does not support it)
func makeDeleteByIdQuery(d *dialect, entity, idColumn string) string {
	sb := strings.Builder{}
	sb.WriteString(makeDeleteQueryPrefix(entity))
	sb.WriteString(makeByIdFilter(idColumn, d.mutationLimit))
	return sb.String()
}

// makeDeleteByFilterQuery generates `DELETE FROM <entity> WHERE <filter>` query
func makeDeleteByFilterQuery(entity, filter string) string {
	sb := strings.Builder{}
	sb.WriteString(makeDeleteQueryPrefix(entity))
	sb.WriteString(sqlWhereFragment)
	sb.WriteString(filter)
	return sb.String()
}

// makeDeleteByMultiIdQuery generates `DELETE FROM <entity> WHERE <id> IN (?,?,?....?)` query.
// idsCount should be > 1
func makeDeleteByMultiIdQuery(entity, idColumn string, idsCount int) string {
	sb := strings.Builder{}
	sb.WriteString(makeDeleteQueryPrefix(entity))
	sb.WriteString(makeMultiIdFilter(idColumn, idsCount))
	return sb.String()
}

func makeSelectById(entity, idColumn string) string {
	sb := strings.Builder{}
	sb.WriteString("SELECT * FROM `")
	sb.WriteString(entity)
	sb.WriteString("` ")
	sb.WriteString(makeByIdFilter(idColumn, true))
	return sb.String()
}

func makeByIdFilter(idColumn string, limit bool) string {
	sb := strings.Builder{}
	sb.WriteString(sqlWhereFragment)
	sb.WriteRune('`')
	sb.WriteString(idColumn)
	sb.WriteRune('`')
	sb.WriteString(" = ?")
	if limit {
		sb.WriteString(" LIMIT 1")
	}
	return sb.String()
}

// makeMultiIdFilter generates `WHERE <id> IN (?,?,...?)` filter.
// caller must ensure that idsCount > 1, either by falling back to makeByIdFilter for (idsCount==1) or
// by reporting error.
func makeMultiIdFilter(idColumn string, idsCount int) string {
	sb := strings.Builder{}
	sb.WriteString(sqlWhereFragment)
	sb.WriteRune('`')
	sb.WriteString(idColumn)
	sb.WriteRune('`')
	sb.WriteString(" IN (")
	sb.WriteString(strings.Repeat("?,", idsCount-1))
	sb.WriteString("?)")
	return sb.String()
}
