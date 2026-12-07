CREATE TABLE withheld_message (
  platform text NOT NULL,
  message_id text NOT NULL,
  conversation_id text NOT NULL,
  rule_names text[] NOT NULL DEFAULT '{}',
  withheld_at timestamptz NOT NULL,
  PRIMARY KEY (platform, message_id)
);
