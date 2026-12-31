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

package api

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormalizeConfig(t *testing.T) {
	var c *Config
	t.Run("page size limit from be", func(t *testing.T) {
		c = &Config{Backends: map[string]*BackendConfig{
			"A": {
				PageSizeLimit: new(7),
			},
		}}
		assert.NoError(t, c.CheckAndNormalize())
		assert.Equal(t, 7, c.Backends["A"].ApplyPageSizeLimit("x", 100))
	})
	t.Run("page size limit from global", func(t *testing.T) {
		c = &Config{Backends: map[string]*BackendConfig{
			"A": {},
		}}
		assert.NoError(t, c.CheckAndNormalize())
		assert.Equal(t, 20, c.Backends["A"].ApplyPageSizeLimit("x", 200))
	})
	t.Run("page size limit from caller", func(t *testing.T) {
		c = &Config{Backends: Backends{
			"A": &BackendConfig{
				Entities: new(map[string]*EntityConfig{
					"x": {
						PageSizeLimit: new(7),
					},
				}),
			},
		}}
		assert.NoError(t, c.CheckAndNormalize())
		assert.Equal(t, 1, c.Backends["A"].ApplyPageSizeLimit("x", 1))
	})
	t.Run("default driver", func(t *testing.T) {
		c = &Config{Backends: Backends{"A": {}}}
		assert.NoError(t, c.CheckAndNormalize())
		assert.Equal(t, Mysql, *c.Backends["A"].Driver)
	})
	t.Run("unsupported driver", func(t *testing.T) {
		c = &Config{Backends: Backends{"A": {Driver: new(BackendConfigDriver("oracle"))}}}
		assert.Error(t, c.CheckAndNormalize())
	})
}

func TestIsSqliteInMemory(t *testing.T) {
	for dsn, exp := range map[string]bool{
		":memory:":                               true,
		"":                                       true,
		"file::memory:?cache=shared":             true,
		"file:test.db?mode=memory":               true,
		"/var/lib/db2rest/data.db":               false,
		"file:data.db?_pragma=journal_mode(WAL)": false,
	} {
		assert.Equal(t, exp, (&BackendConfig{Driver: new(Sqlite), Dsn: dsn}).isSqliteInMemory(), dsn)
	}
	assert.False(t, (&BackendConfig{Driver: new(Mysql), Dsn: ""}).isSqliteInMemory())
}
