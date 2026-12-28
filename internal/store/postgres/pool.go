package postgres

import (
	"database/sql"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/yeomyeonggeori/blueclaw/internal/store/login"
	"github.com/yeomyeonggeori/blueclaw/internal/store/sealing"
)

type Protection struct {
	ContentKey sealing.Key
	Login      login.Source
}

func openPool(connectionString string, protection Protection) (*sql.DB, error) {
	configuration, errorValue := pgx.ParseConfig(connectionString)
	if errorValue != nil {
		return nil, errorValue
	}
	dialThroughTheHost(configuration)
	connector := protection.Login.Around(stdlib.GetConnector(*configuration))
	return sql.OpenDB(protection.ContentKey.Around(connector)), nil
}
