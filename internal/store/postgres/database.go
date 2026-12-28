package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type Database struct {
	ConnectionString string
	SQL              *sql.DB
}

const (
	connectionMaxIdleTime = 10 * time.Minute
	connectionMaxLifetime = 30 * time.Minute
)

func OpenDatabase(ctx context.Context, connectionString string, maxOpenConnections int) (Database, error) {
	return OpenProtectedDatabase(ctx, connectionString, maxOpenConnections, Protection{})
}

func OpenProtectedDatabase(ctx context.Context, connectionString string, maxOpenConnections int, protection Protection) (Database, error) {
	if strings.TrimSpace(connectionString) == "" {
		return Database{}, errors.New("postgres connection string is required")
	}
	sqlDatabase, errorValue := openPool(connectionString, protection)
	if errorValue != nil {
		return Database{}, errorValue
	}
	if errorValue := sqlDatabase.PingContext(ctx); errorValue != nil {
		_ = sqlDatabase.Close()
		return Database{}, errorValue
	}
	if maxOpenConnections <= 0 {
		maxOpenConnections, errorValue = connectionsTheServerAllows(ctx, sqlDatabase)
		if errorValue != nil {
			_ = sqlDatabase.Close()
			return Database{}, errorValue
		}
	}
	boundToTheConnectionBudget(sqlDatabase, maxOpenConnections)
	return Database{ConnectionString: connectionString, SQL: sqlDatabase}, nil
}

// MaxIdleConns matches MaxOpenConns because an idle count at or below the
// agent's steady background load never has a connection to hand a burst back,
// and a connection costs about a millisecond to establish: measured on loopback
// behind a floor of eight held connections, a burst of twenty-two costs 176ms
// at an idle count of 2 against 5.6ms at 30. connectionMaxIdleTime is what then
// releases them, which is the shape the messenger's own pool already runs
// against this server (buzz-db's DbConfig records 51 idle out of 50 in staging,
// reaped at a ten-minute idle timeout).
func boundToTheConnectionBudget(sqlDatabase *sql.DB, maxOpenConnections int) {
	sqlDatabase.SetMaxOpenConns(maxOpenConnections)
	sqlDatabase.SetMaxIdleConns(maxOpenConnections)
	sqlDatabase.SetConnMaxIdleTime(connectionMaxIdleTime)
	sqlDatabase.SetConnMaxLifetime(connectionMaxLifetime)
}

func connectionsTheServerAllows(ctx context.Context, sqlDatabase *sql.DB) (int, error) {
	var allowed int
	errorValue := sqlDatabase.QueryRowContext(ctx,
		`SELECT current_setting('max_connections')::int - current_setting('superuser_reserved_connections')::int`,
	).Scan(&allowed)
	if errorValue != nil {
		return 0, fmt.Errorf("ask postgres how many connections it allows: %w", errorValue)
	}
	if allowed < 1 {
		return 0, fmt.Errorf("postgres allows %d connections beyond the ones it reserves for a superuser", allowed)
	}
	return allowed, nil
}

func (database Database) Close() error {
	if database.SQL == nil {
		return nil
	}
	return database.SQL.Close()
}

func (database Database) Exec(ctx context.Context, query string, arguments ...any) error {
	if database.SQL == nil {
		return errors.New("postgres database is not open")
	}
	_, errorValue := database.SQL.ExecContext(ctx, query, arguments...)
	return errorValue
}

const migrationAdvisoryLockKey int64 = 0x626c7565636c6177

func (migrationRunner MigrationRunner) ApplyMigrations(ctx context.Context, database Database) error {
	if database.SQL == nil {
		return errors.New("postgres database is not open")
	}
	isCurrent, errorValue := migrationRunner.isCurrent(ctx, database)
	if errorValue != nil || isCurrent {
		return errorValue
	}
	lockConnection, errorValue := database.SQL.Conn(ctx)
	if errorValue != nil {
		return fmt.Errorf("hold a connection for the migration lock: %w", errorValue)
	}
	defer lockConnection.Close()
	if _, errorValue := lockConnection.ExecContext(ctx, "SELECT pg_advisory_lock($1)", migrationAdvisoryLockKey); errorValue != nil {
		return fmt.Errorf("wait for the migration lock: %w", errorValue)
	}
	defer releaseMigrationLock(lockConnection)
	return migrationRunner.applyHostMigrations(ctx, database)
}

func (migrationRunner MigrationRunner) isCurrent(ctx context.Context, database Database) (bool, error) {
	hasHistory, errorValue := database.hasMigrationHistory(ctx)
	if errorValue != nil || !hasHistory {
		return false, errorValue
	}
	migrationPaths, errorValue := migrationRunner.ListMigrationPath()
	if errorValue != nil {
		return false, errorValue
	}
	applied, errorValue := database.appliedMigrationFileNames(ctx)
	if errorValue != nil {
		return false, errorValue
	}
	isPending := func(path string) bool { return !applied[filepath.Base(path)] }
	return !slices.ContainsFunc(migrationPaths, isPending), nil
}

func releaseMigrationLock(lockConnection *sql.Conn) {
	_, _ = lockConnection.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", migrationAdvisoryLockKey)
}

func (migrationRunner MigrationRunner) applyHostMigrations(ctx context.Context, database Database) error {
	migrationPaths, errorValue := migrationRunner.ListMigrationPath()
	if errorValue != nil {
		return errorValue
	}
	migrationRunner.log("migration.phase", "phase", "listed", "count", len(migrationPaths))
	if errorValue := database.ensureMigrationHistory(ctx); errorValue != nil {
		return errorValue
	}
	migrationRunner.log("migration.phase", "phase", "history_ready")
	appliedMigrationFileNames, errorValue := database.appliedMigrationFileNames(ctx)
	if errorValue != nil {
		return errorValue
	}
	migrationRunner.log("migration.phase", "phase", "history_loaded", "count", len(appliedMigrationFileNames))
	if len(appliedMigrationFileNames) == 0 {
		hasCurrentSchema, errorValue := database.hasCurrentSchema(ctx)
		if errorValue != nil {
			return errorValue
		}
		migrationRunner.log("migration.phase", "phase", "current_schema_checked", "hasCurrentSchema", hasCurrentSchema)
		if hasCurrentSchema {
			migrationRunner.log("migration.phase", "phase", "baseline_start")
			return migrationRunner.baselineMigrations(ctx, database, migrationPaths)
		}
	}
	for _, migrationPath := range migrationPaths {
		fileName := filepath.Base(migrationPath)
		if appliedMigrationFileNames[fileName] {
			migrationRunner.log("migration.file", "file", fileName, "action", "skip")
			continue
		}
		migrationRunner.log("migration.file", "file", fileName, "action", "read")
		document, errorValue := os.ReadFile(migrationPath)
		if errorValue != nil {
			return errorValue
		}
		if strings.TrimSpace(string(document)) == "" {
			migrationRunner.log("migration.file", "file", fileName, "action", "record_empty")
			if errorValue := database.recordMigration(ctx, fileName); errorValue != nil {
				return errorValue
			}
			continue
		}
		migrationRunner.log("migration.file", "file", fileName, "action", "apply")
		if errorValue := database.Exec(ctx, string(document)); errorValue != nil {
			return fmt.Errorf("apply migration %s: %w", fileName, errorValue)
		}
		migrationRunner.log("migration.file", "file", fileName, "action", "record")
		if errorValue := database.recordMigration(ctx, fileName); errorValue != nil {
			return errorValue
		}
	}
	migrationRunner.log("migration.phase", "phase", "done")
	return nil
}

func (database Database) ensureMigrationHistory(ctx context.Context) error {
	hasHistory, errorValue := database.hasMigrationHistory(ctx)
	if errorValue != nil || hasHistory {
		return errorValue
	}
	return database.Exec(ctx, `
CREATE TABLE IF NOT EXISTS schema_migration (
  file_name text PRIMARY KEY,
  applied_at timestamptz NOT NULL DEFAULT now()
)`)
}

func (database Database) hasMigrationHistory(ctx context.Context) (bool, error) {
	var hasHistory bool
	errorValue := database.SQL.QueryRowContext(ctx, "SELECT to_regclass('schema_migration') IS NOT NULL").Scan(&hasHistory)
	return hasHistory, errorValue
}

func (database Database) appliedMigrationFileNames(ctx context.Context) (map[string]bool, error) {
	rows, errorValue := database.SQL.QueryContext(ctx, `
SELECT file_name
FROM schema_migration`)
	if errorValue != nil {
		return nil, errorValue
	}
	defer rows.Close()
	fileNames := map[string]bool{}
	for rows.Next() {
		var fileName string
		if errorValue := rows.Scan(&fileName); errorValue != nil {
			return nil, errorValue
		}
		fileNames[fileName] = true
	}
	return fileNames, rows.Err()
}

func (database Database) hasCurrentSchema(ctx context.Context) (bool, error) {
	row := database.SQL.QueryRowContext(ctx, `
SELECT
  to_regclass('person') IS NOT NULL
  AND to_regclass('raw_event') IS NOT NULL
  AND to_regclass('connector_outbox') IS NOT NULL
  AND to_regclass('task_attempt') IS NOT NULL
  AND to_regclass('schedule') IS NOT NULL
  AND to_regclass('graphiti_episode') IS NULL`)
	var hasCurrentSchema bool
	errorValue := row.Scan(&hasCurrentSchema)
	return hasCurrentSchema, errorValue
}

func (migrationRunner MigrationRunner) baselineMigrations(ctx context.Context, database Database, migrationPaths []string) error {
	for _, migrationPath := range migrationPaths {
		migrationRunner.log("migration.file", "file", filepath.Base(migrationPath), "action", "baseline_record")
		if errorValue := database.recordMigration(ctx, filepath.Base(migrationPath)); errorValue != nil {
			return errorValue
		}
	}
	migrationRunner.log("migration.phase", "phase", "baseline_done")
	return nil
}

func (database Database) recordMigration(ctx context.Context, fileName string) error {
	return database.Exec(ctx, `
INSERT INTO schema_migration (file_name)
VALUES ($1)
ON CONFLICT (file_name) DO NOTHING`, fileName)
}

func (migrationRunner MigrationRunner) log(message string, arguments ...any) {
	if migrationRunner.Logger == nil {
		return
	}
	migrationRunner.Logger.Info(message, arguments...)
}

func (migrationRunner MigrationRunner) warn(message string, arguments ...any) {
	if migrationRunner.Logger == nil {
		return
	}
	migrationRunner.Logger.Warn(message, arguments...)
}
