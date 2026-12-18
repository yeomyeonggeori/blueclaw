package connectors

import (
	"context"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/capability"
)

type ChatdCardCompiler struct {
	ChatdClient capability.Client
}

type cardCompileRequest struct {
	Card string `json:"card"`
}

func (compiler ChatdCardCompiler) CompileCard(ctx context.Context, platform string, card string) (approvalgate.CompiledCard, error) {
	var compiled approvalgate.CompiledCard
	errorValue := NewChatdPlatformAdapter(platform, compiler.ChatdClient).post(ctx, "card.compile", cardCompileRequest{Card: card}, &compiled)
	return compiled, errorValue
}
