package mcpserver

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const skillDocumentMIMEType = "text/markdown"

func offerSkills(server *mcp.Server, skillInstructions []agentcontract.SkillInstruction) {
	for _, skillInstruction := range skillInstructions {
		if strings.TrimSpace(skillInstruction.Name) == "" {
			continue
		}
		server.AddResource(&mcp.Resource{
			URI:         agentcontract.SkillResourceURI(skillInstruction.Name),
			Name:        skillInstruction.Name,
			Description: skillInstruction.Description,
			MIMEType:    skillDocumentMIMEType,
			Meta:        agentcontract.SkillMeta(skillInstruction),
		}, readSkill(skillInstruction))
	}
}

func readSkill(skillInstruction agentcontract.SkillInstruction) mcp.ResourceHandler {
	return func(ctx context.Context, request *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		writtenSkill, errorValue := skillInstruction.WrittenOut(ctx)
		if errorValue != nil {
			return nil, errorValue
		}
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
			URI:      request.Params.URI,
			MIMEType: skillDocumentMIMEType,
			Text:     writtenSkill.Prompt,
		}}}, nil
	}
}
