package postgres

import (
	"context"
	"database/sql"

	"github.com/yeomyeonggeori/blueclaw/internal/adminapi"
	"github.com/yeomyeonggeori/blueclaw/internal/store/sealing"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const forgottenMarkSuffix = ":tool_results_forgotten"

type ToolResultRepository struct {
	database Database
}

func NewToolResultRepository(database Database) ToolResultRepository {
	return ToolResultRepository{database: database}
}

func (repository ToolResultRepository) ForgetToolResults(ctx context.Context, requesterPersonID string, toolNamePrefix string) (adminapi.ForgottenToolResults, error) {
	forgotten := adminapi.ForgottenToolResults{}
	errorValue := withTransaction(repository.database, func(transaction *sql.Tx) (errorValue error) {
		if forgotten, errorValue = forgetCallsWithin(ctx, transaction, requesterPersonID, agentcontract.ToolTaskEventPrefix+toolNamePrefix); errorValue != nil {
			return errorValue
		}
		if _, errorValue = forgetEndedRunsWithin(ctx, transaction); errorValue != nil {
			return errorValue
		}
		_, errorValue = transaction.ExecContext(ctx, deleteUnreferencedLedgerPartsStatement)
		return errorValue
	})
	return forgotten, errorValue
}

func (repository ToolResultRepository) ForgetEndedRuns() (int64, error) {
	var forgottenEventCount int64
	errorValue := withTransaction(repository.database, func(transaction *sql.Tx) (errorValue error) {
		forgottenEventCount, errorValue = forgetEndedRunsWithin(context.Background(), transaction)
		return errorValue
	})
	return forgottenEventCount, errorValue
}

func forgetCallsWithin(ctx context.Context, transaction *sql.Tx, requesterPersonID string, eventNamePrefix string) (adminapi.ForgottenToolResults, error) {
	forgotten := adminapi.ForgottenToolResults{}
	errorValue := transaction.QueryRowContext(ctx, `
WITH touched_run AS (
  SELECT DISTINCT event.task_run_id
  FROM task_event event
  JOIN task_run run ON run.task_run_id = event.task_run_id
  WHERE run.requester_person_id = $1 AND starts_with(event.name, $2)
), forgotten_call AS (
  DELETE FROM task_event
  WHERE task_run_id IN (SELECT task_run_id FROM touched_run) AND starts_with(name, $2)
  RETURNING name
), forgotten_artifact AS (
  DELETE FROM task_artifact WHERE task_run_id IN (SELECT task_run_id FROM touched_run)
), forgotten_turn_input AS (
  DELETE FROM task_event
  WHERE task_run_id IN (SELECT task_run_id FROM touched_run) AND name = $3
  RETURNING 1
), forgotten_model_call AS (
  DELETE FROM llm_call
  WHERE task_run_id IN (SELECT task_run_id FROM touched_run)
  RETURNING 1
), mark AS (
  INSERT INTO task_event (task_event_id, task_run_id, name, body, created_at)
  SELECT task_run_id || $5::text, task_run_id, $6::text, $7::text, now() FROM touched_run
  ON CONFLICT DO NOTHING
)
SELECT
  (SELECT count(*) FROM touched_run),
  (SELECT count(*) FROM forgotten_call WHERE right(name, length($4)) = $4),
  (SELECT count(*) FROM forgotten_turn_input) + (SELECT count(*) FROM forgotten_model_call)`,
		requesterPersonID, eventNamePrefix, agentcontract.TaskEventTaskTurnInput, agentcontract.ToolTaskEventRequestedSuffix,
		forgottenMarkSuffix, task.TaskEventToolResultsForgotten, sealing.Text("{}"),
	).Scan(&forgotten.TaskRuns, &forgotten.ToolCalls, &forgotten.ModelExchanges)
	return forgotten, errorValue
}

func forgetEndedRunsWithin(ctx context.Context, transaction *sql.Tx) (int64, error) {
	var forgottenEventCount int64
	errorValue := transaction.QueryRowContext(ctx, `
WITH ended_run AS (
  SELECT run.task_run_id
  FROM task_run run
  JOIN task_event mark ON mark.task_event_id = run.task_run_id || $1::text
  WHERE run.status = ANY($2::text[])
), forgotten_event AS (
  DELETE FROM task_event
  WHERE task_run_id IN (SELECT task_run_id FROM ended_run) AND name <> ALL($3::text[])
  RETURNING 1
), forgotten_model_call AS (
  DELETE FROM llm_call WHERE task_run_id IN (SELECT task_run_id FROM ended_run)
), forgotten_step AS (
  DELETE FROM task_step WHERE task_run_id IN (SELECT task_run_id FROM ended_run)
), forgotten_artifact AS (
  DELETE FROM task_artifact WHERE task_run_id IN (SELECT task_run_id FROM ended_run)
)
SELECT count(*) FROM forgotten_event`,
		forgottenMarkSuffix, task.EndedStatuses(), task.EventsAForgottenRunKeeps(),
	).Scan(&forgottenEventCount)
	return forgottenEventCount, errorValue
}
