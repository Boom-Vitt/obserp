//go:build !mobileembed && !cas_sqlite

package cas

import (
	"database/sql"

	_ "turso.tech/database/tursogo"
)

const (
	dbDriverName  = "turso"
	isMobileEmbed = false
)

func openIndexDB(path string) (*sql.DB, error) {
	return sql.Open(dbDriverName, path)
}
