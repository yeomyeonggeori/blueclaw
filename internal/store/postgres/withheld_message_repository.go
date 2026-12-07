package postgres

import (
	"context"

	"github.com/yeomyeonggeori/blueclaw/internal/connectors"
)

type WithheldMessageRepository struct {
	database Database
}

func NewWithheldMessageRepository(database Database) WithheldMessageRepository {
	return WithheldMessageRepository{database: database}
}

func (repository WithheldMessageRepository) RecordWithheldMessage(ctx context.Context, message connectors.WithheldMessage) error {
	_, errorValue := repository.database.SQL.ExecContext(ctx, `
INSERT INTO withheld_message (platform, message_id, conversation_id, rule_names, withheld_at)
VALUES ($1, $2, $3, coalesce($4::text[], '{}'), $5)
ON CONFLICT (platform, message_id) DO NOTHING`, message.Platform, message.MessageID, message.ConversationID, message.RuleNames, message.WithheldAt)
	return errorValue
}

func (repository WithheldMessageRepository) WithheldMessageIDs(ctx context.Context, platform string, messageIDs []string) ([]string, error) {
	rows, errorValue := repository.database.SQL.QueryContext(ctx, `
SELECT message_id FROM withheld_message
WHERE platform = $1 AND message_id = ANY($2::text[])`, platform, messageIDs)
	if errorValue != nil {
		return nil, errorValue
	}
	defer rows.Close()
	withheldMessageIDs := []string{}
	for rows.Next() {
		var messageID string
		if errorValue := rows.Scan(&messageID); errorValue != nil {
			return nil, errorValue
		}
		withheldMessageIDs = append(withheldMessageIDs, messageID)
	}
	return withheldMessageIDs, rows.Err()
}
