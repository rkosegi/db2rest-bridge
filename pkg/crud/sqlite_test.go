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

package crud

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/query"
	"github.com/rkosegi/db2rest-bridge/pkg/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// newSqliteBackend opens in-memory SQLite backend the same way server does (config normalization + Open).
func newSqliteBackend(t *testing.T) Interface {
	t.Helper()
	cfg := &api.Config{
		Backends: api.Backends{
			"test": {
				Driver: new(api.Sqlite),
				Dsn:    ":memory:",
				Create: new(true),
				Update: new(true),
				Delete: new(true),
				InitQueries: &[]string{
					"CREATE TABLE person (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(64) NOT NULL UNIQUE, " +
						"age INTEGER, born DATE, updated DATETIME, avatar BLOB)",
					"CREATE TABLE pet (pet_id TEXT PRIMARY KEY, kind TEXT)",
				},
				Queries: &map[string]string{
					"older_than": "SELECT * FROM person WHERE age > ? ORDER BY id",
				},
				Entities: &map[string]*api.EntityConfig{
					"pet": {IdColumn: new("pet_id")},
				},
			},
		},
	}
	require.NoError(t, cfg.CheckAndNormalize())
	be := cfg.Backends["test"]
	require.NoError(t, be.Open(context.Background()))
	c := New(be, slog.Default())
	t.Cleanup(func() {
		_ = c.(*impl).Close()
		_ = be.Close()
	})
	return c
}

func TestSqliteCrud(t *testing.T) {
	ctx := context.Background()
	c := newSqliteBackend(t)

	ents, err := c.ListEntities(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"person", "pet"}, ents)

	// create
	p, err := c.Create(ctx, "person", api.UntypedDto{"name": "alice", "age": 30, "born": "1996-05-01"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), p["id"])
	assert.Equal(t, "alice", p["name"])
	assert.Equal(t, time.Date(1996, 5, 1, 0, 0, 0, 0, time.UTC), p["born"])

	_, err = c.Create(ctx, "person", api.UntypedDto{"name": "bob", "age": 20})
	require.NoError(t, err)
	_, err = c.Create(ctx, "person", api.UntypedDto{"name": "carol", "age": 40})
	require.NoError(t, err)

	// duplicate key is reported as sqlite constraint error (mapped to 409 by server)
	_, err = c.Create(ctx, "person", api.UntypedDto{"name": "bob"})
	var se *sqlite.Error
	require.True(t, errors.As(err, &se))
	assert.Equal(t, sqlite3.SQLITE_CONSTRAINT_UNIQUE, se.Code())

	// get / exists
	p, err = c.Get(ctx, "person", "2")
	require.NoError(t, err)
	assert.Equal(t, "bob", p["name"])
	ok, err := c.Exists(ctx, "person", "42")
	require.NoError(t, err)
	assert.False(t, ok)

	// list with filter, ordering and paging
	res, err := c.ListItems(ctx, "person", query.NewBuilder().
		Filter(query.SimpleExpr("age", query.OpGt, 25)).
		OrderBy("age", false).
		Paging(0, 1).
		Build())
	require.NoError(t, err)
	assert.Equal(t, 2, *res.TotalCount)
	require.Len(t, *res.Data, 1)
	assert.Equal(t, "carol", (*res.Data)[0]["name"])

	res, err = c.ListItems(ctx, "person", nil)
	require.NoError(t, err)
	assert.Equal(t, 3, *res.TotalCount)

	// update by id, including string -> DATETIME and base64 -> BLOB remapping
	p, err = c.Update(ctx, "person", "1", api.UntypedDto{
		"age": 31, "updated": "2026-01-02T03:04:05Z", "avatar": "AQID",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(31), p["age"])
	assert.Equal(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), p["updated"].(time.Time).UTC())
	assert.Equal(t, []byte{1, 2, 3}, p["avatar"])

	// update matching
	require.NoError(t, c.UpdateMatching(ctx, "person", api.UntypedDto{"age": 99},
		query.SimpleExpr("name", query.OpEq, "bob")))
	p, err = c.Get(ctx, "person", "2")
	require.NoError(t, err)
	assert.Equal(t, int64(99), p["age"])

	// named query
	res, err = c.QueryNamed(ctx, "older_than", query.NewBuilder().Paging(0, 10).Build(), 35)
	require.NoError(t, err)
	assert.Equal(t, 2, *res.TotalCount)

	// bulk ops on entity with custom, non-numeric ID column
	require.NoError(t, c.MultiCreate(ctx, "pet", false, []api.UntypedDto{
		{"pet_id": "a", "kind": "cat"}, {"pet_id": "b", "kind": "dog"}, {"pet_id": "c", "kind": "fish"},
	}))
	require.NoError(t, c.MultiCreate(ctx, "pet", true, []api.UntypedDto{{"pet_id": "a", "kind": "lion"}}))
	require.NoError(t, c.MultiUpdate(ctx, "pet", []api.UntypedDto{{"pet_id": "b", "kind": "wolf"}}))
	pet, err := c.Get(ctx, "pet", "a")
	require.NoError(t, err)
	assert.Equal(t, "lion", pet["kind"])
	pet, err = c.Get(ctx, "pet", "b")
	require.NoError(t, err)
	assert.Equal(t, "wolf", pet["kind"])

	// bulk update with numeric IDs, as they come from JSON payload (float64)
	require.NoError(t, c.MultiUpdate(ctx, "person", []api.UntypedDto{
		{"id": float64(1), "age": 50}, {"id": float64(3), "age": 60},
	}))
	p, err = c.Get(ctx, "person", "3")
	require.NoError(t, err)
	assert.Equal(t, int64(60), p["age"])

	// bulk update with missing or null ID is rejected without touching any row
	var ews *types.ErrorWithStatus
	for _, bad := range []api.UntypedDto{{"age": 1}, {"id": nil, "age": 1}} {
		err = c.MultiUpdate(ctx, "person", []api.UntypedDto{{"id": float64(1), "age": 1}, bad})
		require.True(t, errors.As(err, &ews))
		assert.Equal(t, http.StatusBadRequest, ews.Status)
	}
	p, err = c.Get(ctx, "person", "1")
	require.NoError(t, err)
	assert.Equal(t, int64(50), p["age"])

	// failure inside bulk op rolls back whole transaction
	require.Error(t, c.MultiCreate(ctx, "pet", false, []api.UntypedDto{
		{"pet_id": "d", "kind": "bird"}, {"pet_id": "a", "kind": "duplicate"},
	}))
	ok, err = c.Exists(ctx, "pet", "d")
	require.NoError(t, err)
	assert.False(t, ok)

	// deletes
	require.NoError(t, c.Delete(ctx, "pet", "c"))
	require.NoError(t, c.MultiDelete(ctx, "pet", []any{"a", "b"}))
	res, err = c.ListItems(ctx, "pet", nil)
	require.NoError(t, err)
	assert.Equal(t, 0, *res.TotalCount)

	// ages are now alice=50, bob=99, carol=60
	require.NoError(t, c.DeleteMatching(ctx, "person", query.SimpleExpr("age", query.OpGt, 50)))
	res, err = c.ListItems(ctx, "person", nil)
	require.NoError(t, err)
	require.Equal(t, 1, *res.TotalCount)
	assert.Equal(t, "alice", (*res.Data)[0]["name"])
}

func TestCreateWithNaturalKeyReturnsCreatedItem(t *testing.T) {
	c := newSqliteBackend(t)
	ctx := context.Background()
	// pet_id is not auto-increment key, LastInsertId would return SQLite rowid instead
	for _, id := range []string{"/tmp/file.txt", "42"} {
		res, err := c.Create(ctx, "pet", api.UntypedDto{"pet_id": id, "kind": "dog"})
		require.NoError(t, err)
		require.NotNil(t, res)
		assert.Equal(t, id, res["pet_id"])
	}
	// auto-increment key still works when ID is not provided
	res, err := c.Create(ctx, "person", api.UntypedDto{"name": "zoe"})
	require.NoError(t, err)
	assert.Equal(t, "zoe", res["name"])
}
