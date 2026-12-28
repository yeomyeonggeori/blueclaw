package postgres

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
)

func TestReconcileMorningBriefingsPersistsLifecycleAndGuardsGenericMutations(t *testing.T) {
	ctx := context.Background()
	database, cleanup := isolatedIntegrationDatabase(t, ctx)
	defer cleanup()
	var errorValue error
	repository := NewScheduleRepository(database)
	personID := "morning-briefing-test-person"
	scheduleID := task.BriefingScheduleID(task.BriefingKindMorning, personID)
	now := time.Date(2026, 9, 7, 1, 0, 0, 0, time.UTC)
	defer func() {
		_, _ = database.SQL.ExecContext(ctx, "DELETE FROM briefing_schedule WHERE person_id = $1", personID)
		_, _ = database.SQL.ExecContext(ctx, "DELETE FROM schedule WHERE schedule_id = $1", scheduleID)
		_, _ = database.SQL.ExecContext(ctx, "DELETE FROM person WHERE person_id = $1", personID)
	}()
	_, errorValue = database.SQL.ExecContext(ctx, `
INSERT INTO person (person_id, display_name, created_at, updated_at)
VALUES ($1, '이샘플', $2, $2)`, personID, now)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	desired := morningBriefingTestSchedule(personID, scheduleID, timePointer(now.Add(time.Hour)))
	if errorValue := repository.ReconcileBriefings(ctx, task.BriefingKindMorning, []task.Schedule{desired}, nil, now); errorValue != nil {
		t.Fatal(errorValue)
	}
	var storedNextRunAt time.Time
	if errorValue := database.SQL.QueryRowContext(ctx, "SELECT next_run_at FROM schedule WHERE schedule_id = $1", scheduleID).Scan(&storedNextRunAt); errorValue != nil {
		t.Fatal(errorValue)
	}
	if !storedNextRunAt.Equal(*desired.NextRunAt) {
		t.Fatalf("expected initial next run %v, got %v", *desired.NextRunAt, storedNextRunAt)
	}
	if _, errorValue := database.SQL.ExecContext(ctx, "UPDATE schedule SET last_run_at = $1, completed_run_count = 4, failure_count = 2 WHERE schedule_id = $2", now, scheduleID); errorValue != nil {
		t.Fatal(errorValue)
	}
	desired.NextRunAt = timePointer(now.Add(2 * time.Hour))
	if errorValue := repository.ReconcileBriefings(ctx, task.BriefingKindMorning, []task.Schedule{desired}, nil, now); errorValue != nil {
		t.Fatal(errorValue)
	}
	if errorValue := database.SQL.QueryRowContext(ctx, "SELECT next_run_at FROM schedule WHERE schedule_id = $1", scheduleID).Scan(&storedNextRunAt); errorValue != nil {
		t.Fatal(errorValue)
	}
	if !storedNextRunAt.Equal(*timePointer(now.Add(time.Hour))) {
		t.Fatalf("expected unchanged due time, got %v", storedNextRunAt)
	}
	if _, errorValue := repository.UpdateSchedule(task.ScheduleUpdateRequest{ScheduleID: scheduleID, RequesterPersonID: personID}); errorValue != nil {
		t.Fatal(errorValue)
	}
	deleted, errorValue := repository.DeleteSchedule(task.ScheduleDeleteRequest{ScheduleID: scheduleID, RequesterPersonID: personID})
	if errorValue != nil || deleted.IsFound {
		t.Fatalf("expected managed delete guard, got %+v (%v)", deleted, errorValue)
	}
	cancelled, errorValue := repository.CancelSchedules(task.ScheduleCancelRequest{Scope: task.ScheduleCancelScopeMine, RequesterPersonID: personID, CancelledAt: now})
	if errorValue != nil || len(cancelled.Schedules) != 0 {
		t.Fatalf("expected managed cancel guard, got %+v (%v)", cancelled, errorValue)
	}
	desired.NextRunAt = nil
	if errorValue := repository.ReconcileBriefings(ctx, task.BriefingKindMorning, []task.Schedule{desired}, nil, now); errorValue != nil {
		t.Fatal(errorValue)
	}
	var isDisabled bool
	if errorValue := database.SQL.QueryRowContext(ctx, "SELECT next_run_at IS NULL FROM schedule WHERE schedule_id = $1", scheduleID).Scan(&isDisabled); errorValue != nil {
		t.Fatal(errorValue)
	}
	if !isDisabled {
		t.Fatalf("expected disabled schedule to have no next run")
	}
	desired.NextRunAt = timePointer(now.Add(3 * time.Hour))
	if errorValue := repository.ReconcileBriefings(ctx, task.BriefingKindMorning, []task.Schedule{desired}, nil, now); errorValue != nil {
		t.Fatal(errorValue)
	}
	if errorValue := database.SQL.QueryRowContext(ctx, "SELECT next_run_at IS NOT NULL FROM schedule WHERE schedule_id = $1", scheduleID).Scan(&isDisabled); errorValue != nil || !isDisabled {
		t.Fatalf("expected re-enabled schedule, got active=%v (%v)", isDisabled, errorValue)
	}
	if _, errorValue := database.SQL.ExecContext(ctx, "UPDATE schedule SET expires_at = $1, next_run_at = NULL WHERE schedule_id = $2", now.Add(-time.Minute), scheduleID); errorValue != nil {
		t.Fatal(errorValue)
	}
	if errorValue := repository.ReconcileBriefings(ctx, task.BriefingKindMorning, []task.Schedule{desired}, nil, now); errorValue != nil {
		t.Fatal(errorValue)
	}
	var isUnexpired bool
	if errorValue := database.SQL.QueryRowContext(ctx, "SELECT expires_at IS NULL, next_run_at IS NOT NULL FROM schedule WHERE schedule_id = $1", scheduleID).Scan(&isUnexpired, &isDisabled); errorValue != nil || !isUnexpired || !isDisabled {
		t.Fatalf("expected expired schedule recovery, got unexpired=%v active=%v (%v)", isUnexpired, isDisabled, errorValue)
	}
	if errorValue := repository.UpsertSchedule(desired); errorValue != errManagedScheduleMutation {
		t.Fatalf("expected generic upsert guard, got %v", errorValue)
	}
	if errorValue := repository.ReconcileBriefings(ctx, task.BriefingKindMorning, nil, nil, now); errorValue != nil {
		t.Fatal(errorValue)
	}
	if errorValue := database.SQL.QueryRowContext(ctx, "SELECT next_run_at IS NULL FROM schedule WHERE schedule_id = $1", scheduleID).Scan(&isDisabled); errorValue != nil {
		t.Fatal(errorValue)
	}
	if !isDisabled {
		t.Fatalf("expected removed person schedule to stay disabled")
	}
	if _, errorValue := database.SQL.ExecContext(ctx, "UPDATE schedule SET lease_owner = 'new-worker', leased_until = $1, next_run_at = $2 WHERE schedule_id = $3", now.Add(time.Hour), now, scheduleID); errorValue != nil {
		t.Fatal(errorValue)
	}
	stale := desired
	stale.LeaseOwner = "old-worker"
	stale.LeasedUntil = timePointer(now.Add(30 * time.Minute))
	if errorValue := repository.RetireBriefingOccurrence(stale, "old worker failure", now); errorValue != errStaleBriefingLease {
		t.Fatalf("expected stale retirement rejection, got %v", errorValue)
	}
	leaseUntil := now.Add(time.Hour)
	if _, errorValue := database.SQL.ExecContext(ctx, "UPDATE schedule SET lease_owner = 'current-worker', leased_until = $1, next_run_at = $2, failure_count = 4, completed_run_count = 2 WHERE schedule_id = $3", leaseUntil, now, scheduleID); errorValue != nil {
		t.Fatal(errorValue)
	}
	claimed := desired
	claimed.NextRunAt = timePointer(now)
	claimed.LeaseOwner = "current-worker"
	claimed.LeasedUntil = &leaseUntil
	if errorValue := repository.RetireBriefingOccurrence(claimed, "fifth failure", now); errorValue != nil {
		t.Fatal(errorValue)
	}
	var failureCount, completedRunCount int
	var nextDay time.Time
	var lastError string
	if errorValue := database.SQL.QueryRowContext(ctx, "SELECT next_run_at, failure_count, completed_run_count, last_error FROM schedule WHERE schedule_id = $1", scheduleID).Scan(&nextDay, &failureCount, &completedRunCount, &lastError); errorValue != nil {
		t.Fatal(errorValue)
	}
	if !nextDay.After(now) || failureCount != 0 || completedRunCount != 2 || lastError != "fifth failure" {
		t.Fatalf("expected terminal occurrence retirement, got next=%v failures=%d completed=%d error=%q", nextDay, failureCount, completedRunCount, lastError)
	}
}

func isolatedIntegrationDatabase(t *testing.T, ctx context.Context) (Database, func()) {
	t.Helper()
	connectionString := os.Getenv("BLUECLAW_TEST_POSTGRES_URL")
	if connectionString == "" {
		t.Skip("BLUECLAW_TEST_POSTGRES_URL is not configured")
	}
	parsedURL, errorValue := url.Parse(connectionString)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	adminURL := *parsedURL
	adminURL.Path = "/postgres"
	adminDatabase, errorValue := openTestDatabase(ctx, adminURL.String(), 0)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s-%d", t.Name(), time.Now().UnixNano())))
	databaseName := fmt.Sprintf("isolated_%x", digest[:6])
	if _, errorValue := adminDatabase.SQL.ExecContext(ctx, "CREATE DATABASE "+databaseName); errorValue != nil {
		adminDatabase.Close()
		t.Fatal(errorValue)
	}
	var database Database
	t.Cleanup(func() {
		database.Close()
		_, _ = adminDatabase.SQL.ExecContext(ctx, "DROP DATABASE "+databaseName)
		adminDatabase.Close()
	})
	databaseURL := *parsedURL
	databaseURL.Path = "/" + databaseName
	database, errorValue = openTestDatabase(ctx, databaseURL.String(), 0)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if errorValue := (MigrationRunner{MigrationDirectoryPath: "../../../migrations"}).ApplyMigrations(ctx, database); errorValue != nil {
		database.Close()
		t.Fatal(errorValue)
	}
	return database, func() {}
}

func morningBriefingTestSchedule(personID string, scheduleID string, nextRunAt *time.Time) task.Schedule {
	return task.Schedule{
		ScheduleID: scheduleID, CreatorPersonID: personID, Name: "Morning briefing", Prompt: "brief",
		ExecutionMode: task.ScheduleExecutionModeAgent, AgentProfileName: "default", Platform: "mattermost",
		ConversationID: "conversation", ReplyTargetID: "reply", TimeZone: "Asia/Seoul", Kind: task.ScheduleKindCron,
		CronExpression: "0 8 * * *", NextRunAt: nextRunAt, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
}

func TestReconcileMorningBriefingsKeepsAnUnsettledPersonsSchedule(t *testing.T) {
	ctx := context.Background()
	database, cleanup := isolatedIntegrationDatabase(t, ctx)
	defer cleanup()
	repository := NewScheduleRepository(database)
	personID := "morning-briefing-unsettled-person"
	scheduleID := task.BriefingScheduleID(task.BriefingKindMorning, personID)
	now := time.Date(2026, 9, 7, 1, 0, 0, 0, time.UTC)
	nextRunAt := now.Add(time.Hour)
	defer func() {
		_, _ = database.SQL.ExecContext(ctx, "DELETE FROM briefing_schedule WHERE person_id = $1", personID)
		_, _ = database.SQL.ExecContext(ctx, "DELETE FROM schedule WHERE schedule_id = $1", scheduleID)
		_, _ = database.SQL.ExecContext(ctx, "DELETE FROM person WHERE person_id = $1", personID)
	}()
	if _, errorValue := database.SQL.ExecContext(ctx, `
INSERT INTO person (person_id, display_name, created_at, updated_at)
VALUES ($1, '박예시', $2, $2)`, personID, now); errorValue != nil {
		t.Fatal(errorValue)
	}
	desired := morningBriefingTestSchedule(personID, scheduleID, timePointer(nextRunAt))
	if errorValue := repository.ReconcileBriefings(ctx, task.BriefingKindMorning, []task.Schedule{desired}, nil, now); errorValue != nil {
		t.Fatal(errorValue)
	}
	if errorValue := repository.ReconcileBriefings(ctx, task.BriefingKindMorning, nil, []string{personID}, now.Add(time.Minute)); errorValue != nil {
		t.Fatal(errorValue)
	}
	var storedNextRunAt *time.Time
	if errorValue := database.SQL.QueryRowContext(ctx, "SELECT next_run_at FROM schedule WHERE schedule_id = $1", scheduleID).Scan(&storedNextRunAt); errorValue != nil {
		t.Fatal(errorValue)
	}
	if storedNextRunAt == nil || !storedNextRunAt.Equal(nextRunAt) {
		t.Fatalf("expected the unsettled person's briefing to keep its next run at %v, got %v", nextRunAt, storedNextRunAt)
	}
}

func TestReconcileBriefingsKeepsEachKindApart(t *testing.T) {
	ctx := context.Background()
	database, cleanup := isolatedIntegrationDatabase(t, ctx)
	defer cleanup()
	repository := NewScheduleRepository(database)
	personID := "briefing-kinds-person"
	now := time.Date(2026, 11, 9, 1, 0, 0, 0, time.UTC)
	nextRunAt := now.Add(time.Hour)
	if _, errorValue := database.SQL.ExecContext(ctx, `
INSERT INTO person (person_id, display_name, created_at, updated_at)
VALUES ($1, '최견본', $2, $2)`, personID, now); errorValue != nil {
		t.Fatal(errorValue)
	}
	for _, kind := range task.BriefingKinds {
		desired := morningBriefingTestSchedule(personID, task.BriefingScheduleID(kind, personID), timePointer(nextRunAt))
		if errorValue := repository.ReconcileBriefings(ctx, kind, []task.Schedule{desired}, nil, now); errorValue != nil {
			t.Fatal(errorValue)
		}
	}
	if errorValue := repository.ReconcileBriefings(ctx, task.BriefingKindWeekly, nil, nil, now.Add(time.Minute)); errorValue != nil {
		t.Fatal(errorValue)
	}
	if nextRun := storedNextRunAt(t, database, task.BriefingScheduleID(task.BriefingKindMorning, personID)); nextRun == nil {
		t.Fatal("removing the weekly report must leave the morning briefing running")
	}
	if nextRun := storedNextRunAt(t, database, task.BriefingScheduleID(task.BriefingKindWeekly, personID)); nextRun != nil {
		t.Fatalf("expected the weekly report to stop, got next run %v", nextRun)
	}
}

func storedNextRunAt(t *testing.T, database Database, scheduleID string) *time.Time {
	t.Helper()
	var nextRunAt *time.Time
	if errorValue := database.SQL.QueryRow("SELECT next_run_at FROM schedule WHERE schedule_id = $1", scheduleID).Scan(&nextRunAt); errorValue != nil {
		t.Fatal(errorValue)
	}
	return nextRunAt
}
