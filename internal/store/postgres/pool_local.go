//go:build !js

package postgres

import (
	"database/sql"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func openPool(connectionString string) (*sql.DB, error) {
	return sql.Open("pgx", connectionString)
}
