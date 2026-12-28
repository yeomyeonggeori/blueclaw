package postgres

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAQueuePollNeverNeedsToReadTheWholeTable(t *testing.T) {
	connectionString := os.Getenv("BLUECLAW_TEST_POSTGRES_URL")
	if connectionString == "" {
		t.Skip("set BLUECLAW_TEST_POSTGRES_URL to run the disposable PostgreSQL regression")
	}
	database, errorValue := openTestDatabase(context.Background(), connectionString, 0)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer database.Close()
	migrationRunner := MigrationRunner{MigrationDirectoryPath: filepath.Join("..", "..", "..", "migrations")}
	if errorValue := migrationRunner.ApplyMigrations(context.Background(), database); errorValue != nil {
		t.Fatal(errorValue)
	}

	transaction, errorValue := database.SQL.BeginTx(context.Background(), nil)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer transaction.Rollback()
	if _, errorValue := transaction.ExecContext(context.Background(), "SET LOCAL enable_seqscan = off"); errorValue != nil {
		t.Fatal(errorValue)
	}

	now := time.Now().UTC()
	staleStartedAt := now.Add(-time.Minute)
	polls := []struct {
		name      string
		query     string
		arguments []any
	}{
		{"inbox claim", claimPendingConnectorEventsQuery, []any{now, staleStartedAt, 4}},
		{"outbox claim", claimPendingConnectorRepliesQuery, []any{now, staleStartedAt, 1}},
		{"inbox backlog", countOpenRawEventsQuery, nil},
		{"outbox backlog", countOpenConnectorRepliesQuery, nil},
	}
	for _, poll := range polls {
		plan := explainQuery(t, transaction, poll.query, poll.arguments)
		if strings.Contains(plan, "Seq Scan") {
			t.Errorf("expected the %s to read an index of open rows, got\n%s", poll.name, plan)
		}
	}
}

func explainQuery(t *testing.T, transaction *sql.Tx, query string, arguments []any) string {
	t.Helper()
	rows, errorValue := transaction.QueryContext(context.Background(), "EXPLAIN "+query, arguments...)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer rows.Close()
	planLines := []string{}
	for rows.Next() {
		var planLine string
		if errorValue := rows.Scan(&planLine); errorValue != nil {
			t.Fatal(errorValue)
		}
		planLines = append(planLines, planLine)
	}
	if errorValue := rows.Err(); errorValue != nil {
		t.Fatal(errorValue)
	}
	return strings.Join(planLines, "\n")
}
