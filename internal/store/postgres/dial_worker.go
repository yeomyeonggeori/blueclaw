//go:build js

package postgres

import (
	"context"
	"net"

	"github.com/jackc/pgx/v5"
	"github.com/yeomyeonggeori/blueclaw/internal/workerhost"
)

func dialThroughTheHost(configuration *pgx.ConnConfig) {
	configuration.LookupFunc = leaveNameToTheWorker
	configuration.DialFunc = func(ctx context.Context, _ string, address string) (net.Conn, error) {
		return workerhost.Connect(ctx, address)
	}
}

func leaveNameToTheWorker(_ context.Context, name string) ([]string, error) {
	return []string{name}, nil
}
