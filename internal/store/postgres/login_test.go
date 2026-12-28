package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/yeomyeonggeori/blueclaw/internal/store/login"
)

const (
	firstLogin  = "header.first.signature"
	secondLogin = "header.second.signature"
	namedLogin  = "SELECT coalesce(current_setting('agent_store.login', true), '')"
)

func loginSeenBy(t *testing.T, ctx context.Context, database Database, query string) string {
	t.Helper()
	var seen string
	if errorValue := database.SQL.QueryRowContext(ctx, query).Scan(&seen); errorValue != nil {
		t.Fatal(errorValue)
	}
	return seen
}

func visitDatabase(t *testing.T, ctx context.Context, source login.Source) Database {
	t.Helper()
	unprotected, _ := isolatedIntegrationDatabase(t, ctx)
	database := databaseNaming(t, ctx, unprotected.ConnectionString, source)
	failOnError(t, database.Exec(ctx, "CREATE TABLE visit (seen text NOT NULL DEFAULT current_setting('agent_store.login', true), place text PRIMARY KEY)"))
	return database
}

func TestEveryQueryNamesTheLoginItIsMadeWith(t *testing.T) {
	ctx := context.Background()
	current := firstLogin
	database := visitDatabase(t, ctx, func() (string, error) { return current, nil })

	if seen := loginSeenBy(t, ctx, database, namedLogin); seen != firstLogin {
		t.Errorf("a query named %q", seen)
	}
	current = secondLogin
	failOnError(t, database.Exec(ctx, "INSERT INTO visit (place) VALUES ('statement')"))
	if seen := loginSeenBy(t, ctx, database, "INSERT INTO visit (place) VALUES ('returning') RETURNING seen"); seen != secondLogin {
		t.Errorf("a write that answers named %q", seen)
	}
	transaction, errorValue := database.SQL.BeginTx(ctx, nil)
	failOnError(t, errorValue)
	_, errorValue = transaction.ExecContext(ctx, "INSERT INTO visit (place) VALUES ('transaction')")
	failOnError(t, errorValue, transaction.Commit())
	if kept := loginSeenBy(t, ctx, database, "SELECT string_agg(place, ',' ORDER BY place) FROM visit WHERE seen = '"+secondLogin+"'"); kept != "returning,statement,transaction" {
		t.Errorf("kept %q under the second login", kept)
	}
}

type rememberingConnector struct {
	driver.Connector
	opened *stdlib.Conn
}

func (connector *rememberingConnector) Connect(ctx context.Context) (driver.Conn, error) {
	connection, errorValue := connector.Connector.Connect(ctx)
	connector.opened, _ = connection.(*stdlib.Conn)
	return connection, errorValue
}

func TestAConnectionKeepsNoLoginBetweenQueries(t *testing.T) {
	ctx := context.Background()
	unprotected, _ := isolatedIntegrationDatabase(t, ctx)
	configuration, errorValue := pgx.ParseConfig(unprotected.ConnectionString)
	failOnError(t, errorValue)
	dialThroughTheHost(configuration)
	remembered := &rememberingConnector{Connector: stdlib.GetConnector(*configuration)}
	source := login.Source(func() (string, error) { return firstLogin, nil })
	database := Database{SQL: sql.OpenDB(source.Around(remembered))}
	defer database.Close()
	if seen := loginSeenBy(t, ctx, database, namedLogin); seen != firstLogin {
		t.Fatalf("a query named %q", seen)
	}

	var left string
	failOnError(t, remembered.opened.Conn().QueryRow(ctx, namedLogin).Scan(&left))
	if left != "" {
		t.Fatalf("the connection still names %q", left)
	}
}

func TestAWriteThatFailsLeavesTheConnectionUsable(t *testing.T) {
	ctx := context.Background()
	database := visitDatabase(t, ctx, func() (string, error) { return firstLogin, nil })
	failOnError(t, database.Exec(ctx, "INSERT INTO visit (place) VALUES ('taken')"))
	if errorValue := database.Exec(ctx, "INSERT INTO visit (place) VALUES ('taken')"); errorValue == nil {
		t.Fatal("a second row took the same place")
	}
	var place string
	if errorValue := database.SQL.QueryRowContext(ctx, "INSERT INTO visit (place) VALUES ('taken') RETURNING place").Scan(&place); errorValue == nil {
		t.Fatal("a second row took the same place and answered")
	}
	if seen := loginSeenBy(t, ctx, database, namedLogin); seen != firstLogin {
		t.Fatalf("after two failures a query named %q", seen)
	}
}

func TestALoginThatIsMissingOrMalformedReachesNoQuery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "login")
	failOnError(t, os.WriteFile(path, []byte(firstLogin+"\n"), 0o600))
	database := visitDatabase(t, ctx, login.FromFile(path))

	for name, prepare := range map[string]func() error{
		"malformed": func() error { return os.WriteFile(path, []byte("x'; reset role; --"), 0o600) },
		"missing":   func() error { return os.Remove(path) },
	} {
		failOnError(t, os.WriteFile(path, []byte(firstLogin), 0o600), prepare())
		errorValue := database.Exec(ctx, "INSERT INTO visit (place) VALUES ('"+name+"')")
		if errorValue == nil {
			t.Errorf("a %s login reached the database", name)
		}
		if errorValue != nil && strings.Contains(errorValue.Error(), "reset role") {
			t.Errorf("the error repeats the login: %v", errorValue)
		}
	}
}
