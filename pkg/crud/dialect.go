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
	"github.com/rkosegi/db2rest-bridge/pkg/api"
)

// dialect captures differences in SQL syntax between supported database engines.
// Most of generated SQL (backtick-quoted identifiers, "LIMIT offset, count", "REPLACE INTO")
// is understood by all of them, so only the divergent bits live here.
type dialect struct {
	// listTablesQuery is query that returns single column with names of all user tables.
	listTablesQuery string
	// mutationLimit is true when "LIMIT n" is allowed in UPDATE and DELETE statements.
	mutationLimit bool
}

var (
	mysqlDialect = &dialect{
		listTablesQuery: "SHOW TABLES",
		mutationLimit:   true,
	}
	// SQLite only supports LIMIT in UPDATE/DELETE when compiled with SQLITE_ENABLE_UPDATE_DELETE_LIMIT,
	// which is not the case for modernc.org/sqlite.
	sqliteDialect = &dialect{
		listTablesQuery: "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite\\_%' ESCAPE '\\' ORDER BY name",
		mutationLimit:   false,
	}
)

func dialectFor(driver *api.BackendConfigDriver) *dialect {
	if driver != nil && *driver == api.Sqlite {
		return sqliteDialect
	}
	return mysqlDialect
}
