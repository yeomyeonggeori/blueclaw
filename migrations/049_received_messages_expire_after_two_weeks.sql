UPDATE raw_event
SET expires_at = ingested_at + interval '14 days'
WHERE expires_at > ingested_at + interval '14 days';

CREATE INDEX raw_event_expiry_idx ON raw_event(expires_at) WHERE NOT is_deleted;
