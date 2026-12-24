package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const (
	DescriptorMetaKey    = "kim.intern/descriptor"
	RequesterMetaKey     = "kim.intern/requester"
	AnsweredFilesMetaKey = "kim.intern/answered-files"
)

const answeredFilesKept = "kept"

const catalogTimeout = 30 * time.Second

// Where a session says one of its servers answers, and what to send to be let
// in.
type CatalogAddress struct {
	Name    string
	URL     string
	Headers map[string]string
}

func (address CatalogAddress) IsAddressed() bool {
	return strings.TrimSpace(address.URL) != ""
}

type Catalog struct {
	name       string
	endpoint   string
	httpClient *http.Client

	mutex   sync.Mutex
	session *sdkmcp.ClientSession
}

func NewCatalog(address CatalogAddress) *Catalog {
	if !address.IsAddressed() {
		return nil
	}
	return &Catalog{
		name:     strings.TrimSpace(address.Name),
		endpoint: strings.TrimSpace(address.URL),
		httpClient: &http.Client{
			Timeout:   catalogTimeout,
			Transport: headerCarryingTransport{headers: copyHeaders(address.Headers)},
		},
	}
}

type headerCarryingTransport struct {
	headers map[string]string
}

func (transport headerCarryingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	carried := request.Clone(request.Context())
	for name, value := range transport.headers {
		carried.Header.Set(name, value)
	}
	if language := toolcontract.ResponseLanguageFromContext(request.Context()); language != "" {
		carried.Header.Set("Accept-Language", language)
	}
	return http.DefaultTransport.RoundTrip(carried)
}

func copyHeaders(headers map[string]string) map[string]string {
	copied := map[string]string{}
	for name, value := range headers {
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if name == "" || value == "" {
			continue
		}
		copied[name] = value
	}
	return copied
}

func (catalog *Catalog) Name() string {
	return catalog.name
}

func (catalog *Catalog) DiscoverTools(ctx context.Context, requesterEmail string) ([]capability.ToolDescriptor, error) {
	session, errorValue := catalog.connected(ctx)
	if errorValue != nil {
		return nil, errorValue
	}
	listed, errorValue := session.ListTools(ctx, &sdkmcp.ListToolsParams{Meta: requesterMeta(requesterEmail)})
	if errorValue != nil {
		catalog.forget(session)
		return nil, errorValue
	}

	descriptors := make([]capability.ToolDescriptor, 0, len(listed.Tools))
	for _, tool := range listed.Tools {
		descriptor, isCarried := descriptorCarriedBy(tool)
		if !isCarried {
			continue
		}
		descriptors = append(descriptors, descriptor)
	}
	return descriptors, nil
}

func (catalog *Catalog) CallTool(ctx context.Context, call ToolCall) (ToolResult, error) {
	session, errorValue := catalog.connected(ctx)
	if errorValue != nil {
		return ToolResult{}, errorValue
	}
	arguments, errorValue := parseToolArguments(string(call.Input))
	if errorValue != nil {
		return ToolResult{}, errorValue
	}
	called, errorValue := session.CallTool(ctx, &sdkmcp.CallToolParams{
		Meta:           callMeta(call.RequesterEmail),
		Name:           call.ToolName,
		Arguments:      arguments,
		InputResponses: call.Answer.InputResponses,
		RequestState:   call.Answer.RequestState,
	})
	if errorValue != nil {
		catalog.forget(session)
		return ToolResult{}, errorValue
	}
	if called.NeedsInput() {
		return askedInsteadOfAnswered(called)
	}
	normalized, errorValue := normalizeToolResult(called)
	if errorValue != nil {
		return ToolResult{}, errorValue
	}
	return ParseToolResult(normalized)
}

func (catalog *Catalog) Close() error {
	catalog.mutex.Lock()
	session := catalog.session
	catalog.session = nil
	catalog.mutex.Unlock()
	if session == nil {
		return nil
	}
	return session.Close()
}

func (catalog *Catalog) connected(ctx context.Context) (*sdkmcp.ClientSession, error) {
	catalog.mutex.Lock()
	defer catalog.mutex.Unlock()
	if catalog.session != nil {
		return catalog.session, nil
	}
	if catalog.httpClient == nil {
		return nil, errors.New("the catalog was given no address to reach")
	}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "blueclaw", Version: "1"}, &sdkmcp.ClientOptions{
		Capabilities:   &sdkmcp.ClientCapabilities{Elicitation: &sdkmcp.ElicitationCapabilities{Form: &sdkmcp.FormElicitationCapabilities{}}},
		MultiRoundTrip: &sdkmcp.MultiRoundTripOptions{Disabled: true},
	})
	session, errorValue := client.Connect(ctx, &sdkmcp.StreamableClientTransport{
		Endpoint:             catalog.endpoint,
		HTTPClient:           catalog.httpClient,
		MaxRetries:           -1,
		DisableStandaloneSSE: true,
	}, nil)
	if errorValue != nil {
		return nil, errorValue
	}
	catalog.session = session
	return session, nil
}

func (catalog *Catalog) forget(session *sdkmcp.ClientSession) {
	catalog.mutex.Lock()
	if catalog.session == session {
		catalog.session = nil
	}
	catalog.mutex.Unlock()
	_ = session.Close()
}

func callMeta(requesterEmail string) sdkmcp.Meta {
	return sdkmcp.Meta{
		RequesterMetaKey:     strings.ToLower(strings.TrimSpace(requesterEmail)),
		AnsweredFilesMetaKey: answeredFilesKept,
	}
}

func requesterMeta(requesterEmail string) sdkmcp.Meta {
	return sdkmcp.Meta{RequesterMetaKey: strings.ToLower(strings.TrimSpace(requesterEmail))}
}

func descriptorCarriedBy(tool *sdkmcp.Tool) (capability.ToolDescriptor, bool) {
	if tool == nil {
		return capability.ToolDescriptor{}, false
	}
	carried, isCarried := tool.Meta[DescriptorMetaKey]
	if !isCarried {
		return capability.ToolDescriptor{}, false
	}
	encoded, errorValue := json.Marshal(carried)
	if errorValue != nil {
		return capability.ToolDescriptor{}, false
	}
	var descriptor capability.ToolDescriptor
	if json.Unmarshal(encoded, &descriptor) != nil {
		return capability.ToolDescriptor{}, false
	}
	if strings.TrimSpace(descriptor.Name) == "" || strings.TrimSpace(descriptor.Name) != strings.TrimSpace(tool.Name) {
		return capability.ToolDescriptor{}, false
	}
	return descriptor, true
}
