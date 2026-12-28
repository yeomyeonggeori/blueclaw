//go:build js

package postgres

import (
	"context"
	"database/sql"
	"net"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/yeomyeonggeori/blueclaw/internal/workerhost"
)

func openPool(connectionString string) (*sql.DB, error) {
	configuration, errorValue := pgx.ParseConfig(connectionString)
	if errorValue != nil {
		return nil, errorValue
	}
	configuration.LookupFunc = leaveNameToTheWorker
	configuration.DialFunc = func(ctx context.Context, _ string, address string) (net.Conn, error) {
		return workerhost.Connect(ctx, address)
	}
	return stdlib.OpenDB(*configuration), nil
}

func leaveNameToTheWorker(_ context.Context, name string) ([]string, error) {
	return []string{name}, nil
}
