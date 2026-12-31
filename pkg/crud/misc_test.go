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
	"testing"

	"github.com/rkosegi/db2rest-bridge/pkg/query"
	"github.com/stretchr/testify/assert"
)

var (
	testBody = map[string]any{
		"name": "my-name",
		"age":  30,
	}
	testEnt = "myentity"
	testId  = "id"
)

func TestUpdateQuery(t *testing.T) {
	t.Run("by single id", func(t *testing.T) {
		sql, vals := makeUpdateByIdQuery(mysqlDialect, testEnt, "ent_id", testBody)
		assert.Equal(t, "UPDATE `myentity` SET `age` = ?, `name` = ? WHERE `ent_id` = ? LIMIT 1", sql)
		assert.NotNil(t, vals)
		assert.Equal(t, 30, vals[0])
		assert.Equal(t, "my-name", vals[1])
	})
	t.Run("by single id (sqlite)", func(t *testing.T) {
		sql, _ := makeUpdateByIdQuery(sqliteDialect, testEnt, "ent_id", testBody)
		assert.Equal(t, "UPDATE `myentity` SET `age` = ?, `name` = ? WHERE `ent_id` = ?", sql)
	})
	t.Run("by filter", func(t *testing.T) {
		sql, vals := makeUpdateByFilterQuery(testEnt, testBody, "age > 5")
		assert.NotNil(t, vals)
		assert.Equal(t, "UPDATE `myentity` SET `age` = ?, `name` = ? WHERE age > 5", sql)
	})
}

func TestInsertOrReplaceQuery(t *testing.T) {
	t.Run("insert", func(t *testing.T) {
		sql, vals := makeInsertQuery(testEnt, testBody)
		assert.Equal(t, "INSERT INTO `myentity` (`age`,`name`) VALUES(?,?)", sql)
		assert.NotNil(t, vals)
	})
	t.Run("replace", func(t *testing.T) {
		sql, vals := makeReplaceQuery(testEnt, testBody)
		assert.Equal(t, "REPLACE INTO `myentity` (`age`,`name`) VALUES(?,?)", sql)
		assert.NotNil(t, vals)
	})
}

func TestDeleteQuery(t *testing.T) {
	t.Run("by id", func(t *testing.T) {
		sql := makeDeleteByIdQuery(mysqlDialect, testEnt, testId)
		assert.Equal(t, "DELETE FROM `myentity` WHERE `id` = ? LIMIT 1", sql)
	})
	t.Run("by id (sqlite)", func(t *testing.T) {
		sql := makeDeleteByIdQuery(sqliteDialect, testEnt, testId)
		assert.Equal(t, "DELETE FROM `myentity` WHERE `id` = ?", sql)
	})
	t.Run("by multiple id", func(t *testing.T) {
		sql := makeDeleteByMultiIdQuery(testEnt, testId, 3)
		assert.Equal(t, "DELETE FROM `myentity` WHERE `id` IN (?,?,?)", sql)
	})
	t.Run("by filter", func(t *testing.T) {
		sql := makeDeleteByFilterQuery(testEnt, (&query.FilterExpressionWrapper{
			Un: &query.FilterUnExpression{
				Name: testId,
				Op:   string(query.OpIsNotNull),
			},
		}).AsFilterExpression().String())
		assert.Equal(t, "DELETE FROM `myentity` WHERE id IS NOT NULL", sql)
	})
}

func TestSelectQuery(t *testing.T) {
	sql := makeSelectById(testEnt, testId)
	assert.Equal(t, "SELECT * FROM `myentity` WHERE `id` = ? LIMIT 1", sql)
}
