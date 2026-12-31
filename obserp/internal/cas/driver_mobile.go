//go:build mobileembed || cas_sqlite

package cas

import (
	"database/sql"

	_ "github.com/ncruces/go-sqlite3/driver"
)

const (
	dbDriverName  = "sqlite3"
	isMobileEmbed = true
)

func openIndexDB(path string) (*sql.DB, error) {
	return sql.Open(dbDriverName, path)
}
