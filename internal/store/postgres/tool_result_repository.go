package postgres

import (
	"context"
	"database/sql"

	"github.com/yeomyeonggeori/blueclaw/internal/adminapi"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type ToolResultRepository struct {
	database Database
}

func NewToolResultRepository(database Database) ToolResultRepository {
	return ToolResultRepository{database: database}
}

func (repository ToolResultRepository) ForgetToolResults(ctx context.Context, requesterPersonID string, toolNamePrefix string) (adminapi.ForgottenToolResults, error) {
	transaction, errorValue := repository.database.SQL.BeginTx(ctx, nil)
	if errorValue != nil {
		return adminapi.ForgottenToolResults{}, errorValue
	}
	defer transaction.Rollback()
	forgotten, errorValue := forgetToolResultsWithin(ctx, transaction, requesterPersonID, agentcontract.ToolTaskEventPrefix+toolNamePrefix)
	if errorValue != nil {
		return adminapi.ForgottenToolResults{}, errorValue
	}
	return forgotten, transaction.Commit()
}

func forgetToolResultsWithin(ctx context.Context, transaction *sql.Tx, requesterPersonID string, eventNamePrefix string) (adminapi.ForgottenToolResults, error) {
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
), forgotten_turn_input AS (
  DELETE FROM task_event
  WHERE task_run_id IN (SELECT task_run_id FROM touched_run) AND name = $3
  RETURNING 1
), forgotten_model_call AS (
  DELETE FROM llm_call
  WHERE task_run_id IN (SELECT task_run_id FROM touched_run)
  RETURNING 1
)
SELECT
  (SELECT count(*) FROM touched_run),
  (SELECT count(*) FROM forgotten_call WHERE right(name, length($4)) = $4),
  (SELECT count(*) FROM forgotten_turn_input) + (SELECT count(*) FROM forgotten_model_call)`,
		requesterPersonID, eventNamePrefix, agentcontract.TaskEventTaskTurnInput, agentcontract.ToolTaskEventRequestedSuffix,
	).Scan(&forgotten.TaskRuns, &forgotten.ToolCalls, &forgotten.ModelExchanges)
	if errorValue != nil {
		return adminapi.ForgottenToolResults{}, errorValue
	}
	_, errorValue = transaction.ExecContext(ctx, deleteUnreferencedLedgerPartsStatement)
	return forgotten, errorValue
}
