CREATE INDEX IF NOT EXISTS raw_event_open_connector_idx
  ON raw_event(ingested_at)
  WHERE connector_status IN ('pending', 'running');

CREATE INDEX IF NOT EXISTS connector_outbox_open_idx
  ON connector_outbox(created_at)
  WHERE status IN ('pending', 'running');
