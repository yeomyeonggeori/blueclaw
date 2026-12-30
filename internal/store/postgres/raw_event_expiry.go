package postgres

import (
	"context"
	"time"
)

const receivedMessageLifetimeDays = 14

func receivedMessageExpiry(receivedAt time.Time) time.Time {
	return receivedAt.AddDate(0, 0, receivedMessageLifetimeDays)
}

func (rawEventRepository RawEventRepository) ForgetExpiredMessages(now time.Time) (int64, error) {
	var forgottenCount int64
	errorValue := rawEventRepository.database.SQL.QueryRowContext(context.Background(), `
WITH settled AS (
  SELECT raw_event_id FROM raw_event
  WHERE expires_at <= $1 AND NOT is_deleted
    AND connector_status NOT IN ('pending', 'running')
    AND NOT EXISTS (
      SELECT 1 FROM connector_outbox
      WHERE connector_outbox.raw_event_id = raw_event.raw_event_id
        AND connector_outbox.status IN ('pending', 'running')
    )
), forgotten_reply AS (
  UPDATE connector_outbox SET reply_json = '{}'::jsonb, last_error = ''
  WHERE raw_event_id IN (SELECT raw_event_id FROM settled)
), forgotten_message AS (
  UPDATE raw_event
  SET content_ciphertext = ''::bytea, content_sha256 = ''::bytea,
    visible_context_ciphertext = NULL, visible_context_sha256 = NULL,
    connector_event_json = '{}'::jsonb, connector_error = '', is_deleted = true
  WHERE raw_event_id IN (SELECT raw_event_id FROM settled)
  RETURNING 1
)
SELECT count(*) FROM forgotten_message`, now).Scan(&forgottenCount)
	return forgottenCount, errorValue
}
