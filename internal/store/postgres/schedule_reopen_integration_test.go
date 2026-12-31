package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
)

func TestAClosedScheduleIsUpdatedAndRunsAgain(t *testing.T) {
	ctx := context.Background()
	database, cleanup := isolatedIntegrationDatabase(t, ctx)
	defer cleanup()
	repository := NewScheduleRepository(database)
	personID := "reopened-schedule-test-person"
	now := time.Now().UTC().Truncate(time.Second)
	if _, errorValue := database.SQL.ExecContext(ctx, `
INSERT INTO person (person_id, display_name, created_at, updated_at)
VALUES ($1, '이샘플', $2, $2)`, personID, now); errorValue != nil {
		t.Fatal(errorValue)
	}
	closed := morningBriefingTestSchedule(personID, "reopened-schedule", nil)
	closed.Kind, closed.CronExpression = task.ScheduleKindOnce, ""
	closed.RunAt, closed.LastRunAt, closed.ExpiresAt = timePointer(now.Add(-time.Hour)), timePointer(now.Add(-time.Hour)), timePointer(now.Add(-time.Hour))
	if errorValue := repository.UpsertSchedule(closed); errorValue != nil {
		t.Fatal(errorValue)
	}

	opened, errorValue := repository.UpdateSchedule(task.ScheduleUpdateRequest{
		ScheduleID:        closed.ScheduleID,
		RequesterPersonID: personID,
		UpdateSchedule: func(schedule task.Schedule) (task.Schedule, error) {
			schedule.RunAt, schedule.NextRunAt = timePointer(now.Add(time.Hour)), timePointer(now.Add(time.Hour))
			schedule.LastRunAt, schedule.ExpiresAt = nil, nil
			return schedule, nil
		},
	})
	if errorValue != nil || !opened.IsFound {
		t.Fatalf("a closed schedule was not reached: %+v (%v)", opened, errorValue)
	}

	due, errorValue := repository.ClaimDueSchedules(5, time.Minute, now.Add(2*time.Hour), "reopened-schedule-test")
	if errorValue != nil || len(due) != 1 || due[0].ScheduleID != closed.ScheduleID {
		t.Fatalf("the reopened schedule did not come due: %+v (%v)", due, errorValue)
	}
}
