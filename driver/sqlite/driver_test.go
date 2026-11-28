package sqlite_test

import (
	"github.com/brian-nunez/bkit/rdb"
	rdbsqlite "github.com/brian-nunez/bkit/rdb/drivers/sqlite"
)

// sqliteDriver opens raw connections for golden and corruption tests.
func sqliteDriver() rdb.Option {
	return rdbsqlite.Driver()
}
