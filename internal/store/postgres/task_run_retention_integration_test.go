package postgres

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"
)

func TestARunPastRetentionIsDeletedEvenWhenAScheduleNamesItAsItsLastRun(t *testing.T) {
	database, _ := isolatedIntegrationDatabase(t, context.Background())
	replacePeople(t, NewPersonRepository(database), projectedPerson("person-kept", "kept@example.com"))
	if _, errorValue := database.SQL.Exec(`
INSERT INTO task_run (task_run_id, requester_person_id, current_agent_profile_name, status, prompt, created_at, updated_at)
VALUES ('run-long-finished', 'person-kept', 'default', 'completed', 'scheduled', now() - interval '30 days', now() - interval '30 days')`); errorValue != nil {
		t.Fatal(errorValue)
	}
	upsertDueSchedule(t, database, "schedule-of-kept", "person-kept", "run-long-finished")

	deletedIDs, errorValue := NewTaskRunRepository(database).DeleteTaskRunsBefore(time.Now().Add(-14*24*time.Hour), []string{"completed"})
	if errorValue != nil {
		t.Fatalf("retention could not delete a finished run because a schedule names it: %v", errorValue)
	}
	if !slices.Equal(deletedIDs, []string{"run-long-finished"}) {
		t.Fatalf("retention deleted %v, want the one finished run", deletedIDs)
	}
	var lastTaskRunID sql.NullString
	if errorValue := database.SQL.QueryRow(`SELECT last_task_run_id FROM schedule WHERE schedule_id = 'schedule-of-kept'`).Scan(&lastTaskRunID); errorValue != nil {
		t.Fatalf("the schedule must outlive its last run: %v", errorValue)
	}
	if lastTaskRunID.Valid {
		t.Fatalf("the schedule still names the deleted run %q", lastTaskRunID.String)
	}
}
