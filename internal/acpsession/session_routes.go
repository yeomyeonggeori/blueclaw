package acpsession

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"

	acp "github.com/coder/acp-go-sdk"
	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/mcpserver"
)

var errNoSessionServesTheConversation = errors.New("no acp session is open on the conversation the question belongs to")

type sessionRoute struct {
	sessionID acp.SessionId
	agent     *Agent
}

type SessionRoutes struct {
	mutex  sync.RWMutex
	routes map[string][]sessionRoute
	logger *slog.Logger
}

func NewSessionRoutes(logger *slog.Logger) *SessionRoutes {
	return &SessionRoutes{routes: map[string][]sessionRoute{}, logger: logger}
}

func (routes *SessionRoutes) hold(sessionContext SessionContext, sessionID acp.SessionId, agent *Agent) {
	routes.mutex.Lock()
	defer routes.mutex.Unlock()
	key := conversationKeyOf(sessionContext)
	routes.routes[key] = append(routes.routesBeside(key, sessionID), sessionRoute{sessionID: sessionID, agent: agent})
}

func (routes *SessionRoutes) release(sessionContext SessionContext, sessionID acp.SessionId) {
	routes.mutex.Lock()
	defer routes.mutex.Unlock()
	key := conversationKeyOf(sessionContext)
	if remaining := routes.routesBeside(key, sessionID); len(remaining) > 0 {
		routes.routes[key] = remaining
		return
	}
	delete(routes.routes, key)
}

func (routes *SessionRoutes) routesBeside(key string, sessionID acp.SessionId) []sessionRoute {
	return slices.DeleteFunc(slices.Clone(routes.routes[key]), func(route sessionRoute) bool { return route.sessionID == sessionID })
}

func conversationKeyOf(sessionContext SessionContext) string {
	return conversationKey(sessionContext.Addressing.Platform, sessionContext.Addressing.ConversationID)
}

func (routes *SessionRoutes) routeFor(platform string, conversationID string) (sessionRoute, bool) {
	routes.mutex.RLock()
	defer routes.mutex.RUnlock()
	held := routes.routes[conversationKey(platform, conversationID)]
	if len(held) == 0 {
		return sessionRoute{}, false
	}
	return held[len(held)-1], true
}

func (routes *SessionRoutes) SessionCatalogsFor(platform string, conversationID string) agentruntime.SessionCatalogs {
	route, isFound := routes.routeFor(platform, conversationID)
	if !isFound {
		return agentruntime.SessionCatalogs{}
	}
	return route.agent.sessionCatalogs(route.sessionID)
}

func (routes *SessionRoutes) Serves(platform string, conversationID string) bool {
	_, isFound := routes.routeFor(platform, conversationID)
	return isFound
}

func (routes *SessionRoutes) conversationsHeld() []string {
	routes.mutex.RLock()
	defer routes.mutex.RUnlock()
	held := make([]string, 0, len(routes.routes))
	for key := range routes.routes {
		held = append(held, strings.ReplaceAll(key, "\x00", "/"))
	}
	return held
}

func (routes *SessionRoutes) CloseHandoff(ctx context.Context, platform string, conversationID string, handoffID string) {
	route, isFound := routes.routeFor(platform, conversationID)
	if !isFound {
		routes.logger.Info("acpsession.handoff.nobody_to_close_it", "handoffID", handoffID, "platform", platform, "conversationID", conversationID)
		return
	}
	if errorValue := route.agent.connection.NotifyExtension(ctx, HandoffClosedExtensionMethod, HandoffClosedNotice{HandoffID: handoffID}); errorValue != nil {
		routes.logger.Warn("acpsession.handoff.close_not_sent", "handoffID", handoffID, "error", errorValue.Error())
	}
}

func (routes *SessionRoutes) PostQuestion(ctx context.Context, approvalRequest mcpserver.ApprovalRequest, question approvalgate.ParkedQuestion) error {
	route, isFound := routes.routeFor(approvalRequest.Platform, approvalRequest.ConversationID)
	if !isFound {
		routes.logger.Info("acpsession.question.nobody_to_ask",
			"toolName", approvalRequest.ToolName,
			"taskRunID", approvalRequest.TaskRunID,
			"platform", approvalRequest.Platform,
			"conversationID", approvalRequest.ConversationID,
			"conversationsHeld", routes.conversationsHeld(),
		)
		return errNoSessionServesTheConversation
	}
	return route.agent.postParkedQuestion(ctx, route.sessionID, approvalRequest, question)
}
