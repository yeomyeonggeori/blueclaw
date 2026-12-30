package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/runsummary"
	"github.com/yeomyeonggeori/blueclaw/internal/store/sealing"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const expiredContentMarkSuffix = ":run_content_expired"

type RunContentRepository struct {
	database Database
}

func NewRunContentRepository(database Database) RunContentRepository {
	return RunContentRepository{database: database}
}

func (repository RunContentRepository) SummarizeRunsCompletedBefore(cutoff time.Time) (int, error) {
	taskRunIDs, errorValue := repository.completedRunsHoldingContent(cutoff)
	if errorValue != nil {
		return 0, errorValue
	}
	summarizedCount := 0
	failures := []error{}
	for _, taskRunID := range taskRunIDs {
		if errorValue := repository.summarize(taskRunID); errorValue != nil {
			failures = append(failures, fmt.Errorf("summarize task run %s: %w", taskRunID, errorValue))
			continue
		}
		summarizedCount++
	}
	return summarizedCount, errors.Join(failures...)
}

func (repository RunContentRepository) completedRunsHoldingContent(cutoff time.Time) ([]string, error) {
	rows, errorValue := repository.database.SQL.QueryContext(context.Background(), `
SELECT run.task_run_id
FROM task_run run
WHERE run.status = $1 AND run.updated_at < $2
  AND NOT EXISTS (SELECT 1 FROM task_event mark WHERE mark.task_event_id = run.task_run_id || $3::text)
ORDER BY run.updated_at`, string(task.TaskStatusCompleted), cutoff, expiredContentMarkSuffix)
	if errorValue != nil {
		return nil, errorValue
	}
	defer rows.Close()
	taskRunIDs := []string{}
	for rows.Next() {
		var taskRunID string
		if errorValue := rows.Scan(&taskRunID); errorValue != nil {
			return nil, errorValue
		}
		taskRunIDs = append(taskRunIDs, taskRunID)
	}
	return taskRunIDs, rows.Err()
}

func (repository RunContentRepository) summarize(taskRunID string) error {
	events, eventError := NewTaskEventRepository(repository.database).ListTaskEvent(taskRunID)
	artifacts, artifactError := NewTaskArtifactRepository(repository.database).ListTaskArtifact(taskRunID)
	if errorValue := errors.Join(eventError, artifactError); errorValue != nil {
		return errorValue
	}
	return withTransaction(repository.database, func(transaction *sql.Tx) error {
		summary := runsummary.OfEvents(events)
		return executeEach(transaction, slices.Concat(
			keepingEvents(taskRunID, summary),
			keepingModelCalls(taskRunID, summary),
			keepingArtifacts(taskRunID, runsummary.OfArtifacts(artifacts)),
			[]statement{markingContentExpired(taskRunID)},
		))
	})
}

type statement struct {
	query     string
	arguments []any
}

func executeEach(transaction *sql.Tx, statements []statement) error {
	for _, next := range statements {
		if _, errorValue := transaction.Exec(next.query, next.arguments...); errorValue != nil {
			return errorValue
		}
	}
	return nil
}

func keepingEvents(taskRunID string, summary []task.TaskEvent) []statement {
	eventIDs, bodies := make([]string, len(summary)), make([]sealing.Text, len(summary))
	for index, event := range summary {
		eventIDs[index], bodies[index] = event.TaskEventID, sealing.Text(event.Body)
	}
	return []statement{
		{`DELETE FROM task_step WHERE task_run_id = $1`, []any{taskRunID}},
		{`DELETE FROM task_event WHERE task_run_id = $1 AND task_event_id <> ALL($2::text[])`, []any{taskRunID, eventIDs}},
		{`
UPDATE task_event event SET body = summary.body, part_hashes = NULL
FROM unnest($2::text[], $3::text[]) AS summary(event_id, body)
WHERE event.task_run_id = $1 AND event.task_event_id = summary.event_id`, []any{taskRunID, eventIDs, bodies}},
	}
}

func keepingModelCalls(taskRunID string, summary []task.TaskEvent) []statement {
	statements := []statement{}
	for _, event := range summary {
		if event.Name != agentcontract.TaskEventLLMCall {
			continue
		}
		var record agentcontract.LLMCallRecord
		_ = json.Unmarshal([]byte(event.Body), &record)
		statements = append(statements, statement{`
UPDATE llm_call SET record = $3, request_part = NULL, response_part = NULL, input_part = NULL, part_hashes = '{}'
WHERE task_run_id = $1 AND llm_call_id = $2`, []any{taskRunID, event.TaskEventID, sealing.Document{Content: []byte(event.Body), Kind: record.Kind}}})
	}
	return statements
}

func keepingArtifacts(taskRunID string, summary []task.TaskArtifact) []statement {
	artifactIDs, bodies := make([]string, len(summary)), make([]sealing.Text, len(summary))
	for index, artifact := range summary {
		artifactIDs[index], bodies[index] = artifact.TaskArtifactID, sealing.Text(artifact.Body)
	}
	return []statement{
		{`DELETE FROM task_artifact WHERE task_run_id = $1 AND task_artifact_id <> ALL($2::text[])`, []any{taskRunID, artifactIDs}},
		{`
UPDATE task_artifact artifact SET body = summary.body
FROM unnest($2::text[], $3::text[]) AS summary(artifact_id, body)
WHERE artifact.task_run_id = $1 AND artifact.task_artifact_id = summary.artifact_id`, []any{taskRunID, artifactIDs, bodies}},
	}
}

func markingContentExpired(taskRunID string) statement {
	return statement{`
INSERT INTO task_event (task_event_id, task_run_id, name, body, created_at)
VALUES ($1::text || $2::text, $1::text, $3::text, $4::text, now())
ON CONFLICT DO NOTHING`, []any{taskRunID, expiredContentMarkSuffix, task.TaskEventRunContentExpired, sealing.Text("{}")}}
}
