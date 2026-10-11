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
	"database/sql"
	"errors"
	"testing"

	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/query"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func countItems(t *testing.T, c Interface, entity string) int {
	t.Helper()
	res, err := c.ListItems(context.Background(), entity, nil)
	require.NoError(t, err)
	return *res.TotalCount
}

func TestTransactionCommit(t *testing.T) {
	c := newSqliteBackend(t)
	ctx := context.Background()
	// backend is in-memory SQLite with single connection, and metadata of "pet" are not cached yet,
	// so this also verifies that metadata are loaded through transaction instead of deadlocking.
	err := c.Transaction(ctx, func(ctx context.Context, _ *sql.Tx) error {
		if _, err := c.Create(ctx, "person", api.UntypedDto{"name": "dave", "age": 33}); err != nil {
			return err
		}
		// reads within transaction see its own writes
		if ok, err := c.Exists(ctx, "person", "1"); err != nil || !ok {
			return errors.Join(errors.New("own write not visible"), err)
		}
		// nested bulk operation joins outer transaction
		if err := c.MultiCreate(ctx, "pet", false, []api.UntypedDto{{"pet_id": "x", "kind": "cat"}}); err != nil {
			return err
		}
		return c.UpdateMatching(ctx, "pet", api.UntypedDto{"kind": "tiger"},
			query.SimpleExpr("pet_id", query.OpEq, "x"))
	})
	require.NoError(t, err)
	assert.Equal(t, 1, countItems(t, c, "person"))
	pet, err := c.Get(ctx, "pet", "x")
	require.NoError(t, err)
	assert.Equal(t, "tiger", pet["kind"])
}

func TestTransactionRollback(t *testing.T) {
	c := newSqliteBackend(t)
	ctx := context.Background()
	_, err := c.Create(ctx, "person", api.UntypedDto{"name": "erin", "age": 10})
	require.NoError(t, err)

	err = c.Transaction(ctx, func(ctx context.Context, _ *sql.Tx) error {
		if _, err := c.Create(ctx, "person", api.UntypedDto{"name": "frank"}); err != nil {
			return err
		}
		if err := c.DeleteMatching(ctx, "person", query.SimpleExpr("name", query.OpEq, "erin")); err != nil {
			return err
		}
		// violates UNIQUE constraint, so whole transaction must be rolled back
		_, err := c.Create(ctx, "person", api.UntypedDto{"name": "frank"})
		return err
	})
	require.Error(t, err)
	assert.Equal(t, 1, countItems(t, c, "person"))
	p, err := c.Get(ctx, "person", "1")
	require.NoError(t, err)
	assert.Equal(t, "erin", p["name"])
}

func TestTransactionRollbackOnPanic(t *testing.T) {
	c := newSqliteBackend(t)
	ctx := context.Background()
	assert.Panics(t, func() {
		_ = c.Transaction(ctx, func(ctx context.Context, _ *sql.Tx) error {
			_, _ = c.Create(ctx, "person", api.UntypedDto{"name": "gina"})
			panic("boom")
		})
	})
	// connection was released and data were not committed
	assert.Equal(t, 0, countItems(t, c, "person"))
}

func TestTransactionRespectsPermissions(t *testing.T) {
	c := newSqliteBackend(t)
	c.(*impl).config.Delete = new(false)
	err := c.Transaction(context.Background(), func(ctx context.Context, _ *sql.Tx) error {
		return c.DeleteMatching(ctx, "person", query.SimpleExpr("id", query.OpGt, 0))
	})
	assert.ErrorIs(t, err, errDeleteNotAllowed)
}

func TestFilterValuesAreNotInjectable(t *testing.T) {
	c := newSqliteBackend(t)
	ctx := context.Background()
	for _, n := range []string{"a", "b"} {
		_, err := c.Create(ctx, "person", api.UntypedDto{"name": n})
		require.NoError(t, err)
	}
	require.NoError(t, c.DeleteMatching(ctx, "person", query.SimpleExpr("name", query.OpEq, "a' OR '1'='1")))
	assert.Equal(t, 2, countItems(t, c, "person"))
	assert.Error(t, c.DeleteMatching(ctx, "person", query.SimpleExpr("1=1 OR name", query.OpEq, "a")))
	assert.Equal(t, 2, countItems(t, c, "person"))
}
