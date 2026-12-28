package postgres

import (
	"database/sql"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/yeomyeonggeori/blueclaw/internal/store/sealing"
)

func openPool(connectionString string, key sealing.Key) (*sql.DB, error) {
	configuration, errorValue := pgx.ParseConfig(connectionString)
	if errorValue != nil {
		return nil, errorValue
	}
	dialThroughTheHost(configuration)
	return sql.OpenDB(key.Around(stdlib.GetConnector(*configuration))), nil
}
