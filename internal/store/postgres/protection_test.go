package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/store/login"
	"github.com/yeomyeonggeori/blueclaw/internal/store/sealing"
)

func openTestDatabase(ctx context.Context, connectionString string, maxOpenConnections int) (Database, error) {
	protection, errorValue := protectionOfThisRun()
	if errorValue != nil {
		return Database{}, errorValue
	}
	return OpenProtectedDatabase(ctx, connectionString, maxOpenConnections, protection)
}

func protectionOfThisRun() (Protection, error) {
	protection := Protection{}
	if token := os.Getenv("BLUECLAW_TEST_LOGIN"); token != "" {
		protection.Login = func() (string, error) { return token, nil }
	}
	secret := os.Getenv("BLUECLAW_TEST_CONTENT_KEY")
	if secret == "" {
		return protection, nil
	}
	key, errorValue := sealing.NewKey([]byte(secret))
	protection.ContentKey = key
	return protection, errorValue
}

func contentKeyForTest(t *testing.T, secret string) sealing.Key {
	t.Helper()
	key, errorValue := sealing.NewKey([]byte(secret))
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return key
}

func databaseNaming(t *testing.T, ctx context.Context, connectionString string, source login.Source) Database {
	t.Helper()
	database, errorValue := OpenProtectedDatabase(ctx, connectionString, 1, Protection{Login: source})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	t.Cleanup(func() { database.Close() })
	return database
}
