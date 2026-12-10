package acpsession

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net"
	"os"
	"path/filepath"

	acp "github.com/coder/acp-go-sdk"
	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
)

type Server struct {
	socketPath    string
	collaborators Collaborators
	sessionRoutes *SessionRoutes
	logger        *slog.Logger
	listener      net.Listener
}

const socketMode = 0o660

func (server *Server) RecordCatalogFor(platform string, conversationID string) agentruntime.RecordCatalogClient {
	return server.sessionRoutes.RecordCatalogFor(platform, conversationID)
}

func NewServer(socketPath string, collaborators Collaborators, sessionRoutes *SessionRoutes, logger *slog.Logger) *Server {
	return &Server{
		socketPath:    socketPath,
		collaborators: collaborators,
		sessionRoutes: sessionRoutes,
		logger:        logger,
	}
}

func (server *Server) Listen() error {
	if errorValue := os.MkdirAll(filepath.Dir(server.socketPath), 0o755); errorValue != nil {
		return errorValue
	}
	if errorValue := os.Remove(server.socketPath); errorValue != nil && !os.IsNotExist(errorValue) {
		return errorValue
	}
	listener, errorValue := net.Listen("unix", server.socketPath)
	if errorValue != nil {
		return errorValue
	}
	if errorValue := os.Chmod(server.socketPath, socketMode); errorValue != nil {
		listener.Close()
		return errorValue
	}
	server.listener = listener
	return nil
}

func (server *Server) Serve(ctx context.Context) {
	server.logger.Info("acpsession.listening", "socketPath", server.socketPath)
	go func() {
		<-ctx.Done()
		server.Close()
	}()
	for {
		connection, errorValue := server.listener.Accept()
		if errorValue != nil {
			if ctx.Err() == nil {
				server.logger.Warn("acpsession.accept.failed", "error", errorValue.Error())
			}
			return
		}
		go server.serveConnection(connection)
	}
}

func (server *Server) serveConnection(connection net.Conn) {
	defer connection.Close()
	agent := NewAgent(server.collaborators, server.sessionRoutes, server.logger)
	agentConnection := acp.NewAgentSideConnection(agent, connection, connection)
	agentConnection.SetLogger(server.logger)
	agent.UseConnection(agentConnection)
	<-agentConnection.Done()
	agent.closeEverySession()
	server.logger.Info("acpsession.client.left")
}

func (server *Server) Close() {
	if server.listener == nil {
		return
	}
	server.listener.Close()
	os.Remove(server.socketPath)
}

func newRandomIdentifier() string {
	identifier := make([]byte, 16)
	rand.Read(identifier)
	return hex.EncodeToString(identifier)
}
