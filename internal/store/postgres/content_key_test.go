package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/store/sealing"
)

func openTestDatabase(ctx context.Context, connectionString string, maxOpenConnections int) (Database, error) {
	secret := os.Getenv("BLUECLAW_TEST_CONTENT_KEY")
	if secret == "" {
		return OpenDatabase(ctx, connectionString, maxOpenConnections)
	}
	key, errorValue := sealing.NewKey([]byte(secret))
	if errorValue != nil {
		return Database{}, errorValue
	}
	return OpenSealedDatabase(ctx, connectionString, maxOpenConnections, key)
}

func contentKeyForTest(t *testing.T, secret string) sealing.Key {
	t.Helper()
	key, errorValue := sealing.NewKey([]byte(secret))
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return key
}
