//go:build appliance && llmeval && !nobundledharness

package e2e

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/connectors"
	"github.com/yeomyeonggeori/blueclaw/internal/llm"
	"github.com/yeomyeonggeori/blueclaw/internal/mcp"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/model/decisions"
	"github.com/yeomyeonggeori/blueprotocol/model/openaicompatible"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const (
	officeExampleModelEndpoint      = "https://openrouter.ai/api/v1"
	officeExampleDecisionsEndpoint  = "https://openrouter.ai/api/alpha/decisions"
	officeExamplePrimaryModel       = "meta/muse-ember-1.1"
	officeExampleDecisionModel      = "~typesafe/jev-latest"
	officeExampleProviderSort       = "throughput"
	officeExampleCompanyInfoTool    = "company_info_get"
	officeExampleCompanyProfileName = "company-profile.json"
)

type officeExampleRequest struct {
	Name           string   `json:"name"`
	Text           string   `json:"text"`
	FollowUps      []string `json:"followUps"`
	Attachments    []string `json:"attachments"`
	Deliverable    string   `json:"deliverable"`
	TimeoutSeconds int      `json:"timeoutSeconds"`
}

type officeExampleModels struct {
	Primary  string `json:"primary"`
	Decision string `json:"decision"`
}

type recordedDecision struct {
	Label     string                            `json:"label"`
	StartedAt time.Time                         `json:"startedAt"`
	Seconds   float64                           `json:"seconds"`
	State     any                               `json:"state"`
	Questions map[string]model.DecisionQuestion `json:"questions"`
	Images    []string                          `json:"images,omitempty"`
	Response  model.DecisionResponse            `json:"response"`
	Error     string                            `json:"error,omitempty"`
}

type decisionRecorder struct {
	label     string
	delegate  model.DecisionModel
	directory string
	mutex     sync.Mutex
	sequence  int
}

func (recorder *decisionRecorder) Decide(ctx context.Context, request model.DecisionRequest) (model.DecisionResponse, error) {
	started := time.Now()
	response, errorValue := recorder.delegate.Decide(ctx, request)
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	recorder.sequence++
	entry := recordedDecision{Label: recorder.label, StartedAt: started, Seconds: time.Since(started).Seconds(), State: request.State, Questions: request.Questions, Response: response}
	if errorValue != nil {
		entry.Error = errorValue.Error()
	}
	for index, image := range request.Images {
		name := fmt.Sprintf("%s-%04d-%d.png", recorder.label, recorder.sequence, index)
		_ = os.WriteFile(filepath.Join(recorder.directory, "decision-images", name), image.Data, 0o644)
		entry.Images = append(entry.Images, name)
	}
	appendJSONLine(filepath.Join(recorder.directory, "decisions.jsonl"), entry)
	return response, errorValue
}

type recordedLanguageCall struct {
	Label     string      `json:"label"`
	StartedAt time.Time   `json:"startedAt"`
	Seconds   float64     `json:"seconds"`
	Prompt    string      `json:"prompt"`
	Content   string      `json:"content"`
	Usage     model.Usage `json:"usage"`
	Error     string      `json:"error,omitempty"`
}

type languageRecorder struct {
	label     string
	delegate  llm.LanguageModelProvider
	directory string
}

func (recorder languageRecorder) GenerateResponse(ctx context.Context, prompt string) (string, error) {
	return recorder.delegate.GenerateResponse(ctx, prompt)
}

func (recorder languageRecorder) GenerateStructuredResponse(ctx context.Context, request model.StructuredResponseRequest) (model.StructuredResponse, error) {
	started := time.Now()
	response, errorValue := recorder.delegate.GenerateStructuredResponse(ctx, request)
	entry := recordedLanguageCall{Label: recorder.label, StartedAt: started, Seconds: time.Since(started).Seconds(), Prompt: textOfMessages(request.Messages), Content: response.Content, Usage: response.Usage}
	if errorValue != nil {
		entry.Error = errorValue.Error()
	}
	appendJSONLine(filepath.Join(recorder.directory, "fixer-calls.jsonl"), entry)
	return response, errorValue
}

var appendMutex sync.Mutex

func appendJSONLine(path string, entry any) {
	appendMutex.Lock()
	defer appendMutex.Unlock()
	line, _ := json.Marshal(entry)
	file, errorValue := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if errorValue != nil {
		return
	}
	defer file.Close()
	file.Write(append(line, '\n'))
}

func textOfMessages(messages []model.Message) string {
	parts := []string{}
	for _, message := range messages {
		for _, part := range message.Parts {
			if part.Text != "" {
				parts = append(parts, part.Text)
			}
		}
		if message.Content != "" {
			parts = append(parts, message.Content)
		}
	}
	return strings.Join(parts, "\n---\n")
}

func officeExampleTierModel(t *testing.T, apiKey string, effort string) llm.LanguageModelProvider {
	t.Helper()
	provider, errorValue := openaicompatible.Endpoint{URL: officeExampleModelEndpoint, ModelName: officeExamplePrimaryModel, APIKey: apiKey, ProviderSort: officeExampleProviderSort, ReasoningEffort: effort}.Provider()
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return provider
}

func officeExampleAttachments(t *testing.T, requestDirectory string, names []string) []connectors.InputAttachment {
	t.Helper()
	attachments := []connectors.InputAttachment{}
	for _, name := range names {
		path := name
		if !filepath.IsAbs(path) {
			path = filepath.Join(requestDirectory, name)
		}
		content, errorValue := os.ReadFile(path)
		if errorValue != nil {
			t.Fatal(errorValue)
		}
		contentType := mime.TypeByExtension(filepath.Ext(path))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		attachments = append(attachments, connectors.InputAttachment{Filename: filepath.Base(path), ContentType: contentType, ContentBase64: base64.StdEncoding.EncodeToString(content), IsAvailable: true})
	}
	return attachments
}

func readOfficeExampleRequest(t *testing.T, requestPath string) officeExampleRequest {
	t.Helper()
	content, errorValue := os.ReadFile(requestPath)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	var request officeExampleRequest
	if errorValue := json.Unmarshal(content, &request); errorValue != nil {
		t.Fatal(errorValue)
	}
	if deliverableExtension(request) == "." {
		t.Fatalf("%s must name in deliverable the extension of the file the task delivers", requestPath)
	}
	return request
}

func deliverableExtension(request officeExampleRequest) string {
	return "." + strings.ToLower(strings.TrimPrefix(strings.TrimSpace(request.Deliverable), "."))
}

func officeExampleShortfall(request officeExampleRequest, result VirtualSessionResult) string {
	if len(result.TurnResults) == 0 {
		return "the session ran no turn"
	}
	for index, turn := range result.TurnResults {
		if shortfall := officeExampleTurnShortfall(deliverableExtension(request), turn); shortfall != "" {
			return fmt.Sprintf("turn %d: %s", index+1, shortfall)
		}
	}
	return ""
}

func officeExampleTurnShortfall(extension string, turn VirtualTurnResult) string {
	if turn.TaskStatus != task.TaskStatusCompleted {
		return fmt.Sprintf("the task ended %s (%s) instead of completing with a %s file", turn.TaskStatus, turn.FailureReason, extension)
	}
	for _, attachment := range turn.Attachments {
		if strings.ToLower(filepath.Ext(attachment.Filename)) == extension {
			return ""
		}
	}
	return fmt.Sprintf("the task completed without delivering a %s file", extension)
}

func capabilityCatalogEntry(t *testing.T, toolName string) map[string]any {
	t.Helper()
	document, errorValue := os.ReadFile(scenarioCapabilityCatalogPath())
	if errorValue != nil {
		t.Fatalf("%s must name the capability catalog: %v", ScenarioCapabilityCatalogVariable, errorValue)
	}
	var catalog struct {
		Tools []map[string]any `json:"tools"`
	}
	if errorValue := json.Unmarshal(document, &catalog); errorValue != nil {
		t.Fatal(errorValue)
	}
	for _, entry := range catalog.Tools {
		if entry["name"] == toolName {
			return entry
		}
	}
	t.Fatalf("the capability catalog carries no %s", toolName)
	return nil
}

type officeExampleCompany struct {
	Language string
	Profiles map[string]map[string]any
}

func readOfficeExampleCompany(t *testing.T, profilePath string, language string) officeExampleCompany {
	t.Helper()
	content, errorValue := os.ReadFile(profilePath)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	profiles := map[string]map[string]any{}
	if errorValue := json.Unmarshal(content, &profiles); errorValue != nil {
		t.Fatalf("%s is not a profile per document language: %v", profilePath, errorValue)
	}
	if _, isKnown := profiles[language]; !isKnown {
		t.Fatalf("%s holds no profile in the company's own language %q", profilePath, language)
	}
	return officeExampleCompany{Language: language, Profiles: profiles}
}

func companyProfileAsked(company officeExampleCompany, arguments any) map[string]any {
	encoded, _ := json.Marshal(arguments)
	var asked struct {
		Language string `json:"language"`
	}
	_ = json.Unmarshal(encoded, &asked)
	language := strings.ToLower(strings.TrimSpace(asked.Language))
	if _, isKnown := company.Profiles[language]; !isKnown {
		language = company.Language
	}
	profile := map[string]any{"language": language}
	for key, value := range company.Profiles[language] {
		profile[key] = value
	}
	return profile
}

func companyInfoAnswer(profile map[string]any, keepsAnsweredFiles bool) (*sdkmcp.CallToolResult, error) {
	body := map[string]any{"result": profile}
	encodedBody, errorValue := json.Marshal(body)
	if errorValue != nil {
		return nil, errorValue
	}
	content := []sdkmcp.Content{&sdkmcp.TextContent{Text: string(encodedBody)}}
	if keepsAnsweredFiles {
		printed := map[string]any{"sealImage": "", "logoImage": ""}
		for key, value := range profile {
			printed[key] = value
		}
		encodedProfile, errorValue := json.MarshalIndent(printed, "", "  ")
		if errorValue != nil {
			return nil, errorValue
		}
		content = append(content, &sdkmcp.EmbeddedResource{Resource: &sdkmcp.ResourceContents{
			URI:      "internkim://files/" + officeExampleCompanyProfileName,
			MIMEType: "application/json",
			Text:     string(encodedProfile),
		}})
	}
	return &sdkmcp.CallToolResult{Content: content, StructuredContent: json.RawMessage(encodedBody)}, nil
}

func startCompanyRecordCatalog(t *testing.T, company officeExampleCompany) string {
	t.Helper()
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "internkim", Version: "1"}, nil)
	for _, toolName := range officeExampleRecordToolNames(t) {
		server.AddTool(officeExampleRecordTool(t, toolName), func(_ context.Context, request *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			if request.Params.Name != officeExampleCompanyInfoTool {
				return unavailableRecordAnswer(request.Params.Name), nil
			}
			return companyInfoAnswer(companyProfileAsked(company, request.Params.Arguments), request.Params.Meta[mcp.AnsweredFilesMetaKey] == "kept")
		})
	}
	httpServer := httptest.NewServer(sdkmcp.NewStreamableHTTPHandler(
		func(*http.Request) *sdkmcp.Server { return server },
		&sdkmcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	))
	t.Cleanup(httpServer.Close)
	return httpServer.URL
}

func writeOfficeExampleModels(t *testing.T, outputDirectory string) {
	t.Helper()
	document, _ := json.MarshalIndent(officeExampleModels{Primary: officeExamplePrimaryModel, Decision: officeExampleDecisionModel}, "", "  ")
	if errorValue := os.WriteFile(filepath.Join(outputDirectory, "models.json"), document, 0o644); errorValue != nil {
		t.Fatal(errorValue)
	}
}

func TestOfficeExampleLive(t *testing.T) {
	requestPath := os.Getenv("OFFICE_EXAMPLE_REQUEST")
	outputDirectory := os.Getenv("OFFICE_EXAMPLE_OUTPUT")
	profilePath := os.Getenv("OFFICE_EXAMPLE_COMPANY_PROFILE")
	apiKey := os.Getenv("OPENROUTER_API_KEY")
	if requestPath == "" || outputDirectory == "" || profilePath == "" || apiKey == "" {
		t.Skip("OFFICE_EXAMPLE_REQUEST, OFFICE_EXAMPLE_OUTPUT, OFFICE_EXAMPLE_COMPANY_PROFILE and OPENROUTER_API_KEY are required")
	}
	request := readOfficeExampleRequest(t, requestPath)
	company := readOfficeExampleCompany(t, profilePath, firstNonEmptyTestString(os.Getenv("OFFICE_EXAMPLE_COMPANY_LANGUAGE"), "ko"))
	result := runOfficeExample(t, apiKey, request, filepath.Dir(requestPath), outputDirectory, company)
	if shortfall := officeExampleShortfall(request, result); shortfall != "" {
		t.Fatalf("office example %s: %s", request.Name, shortfall)
	}
}

func officeExampleTurns(t *testing.T, requestDirectory string, request officeExampleRequest) []VirtualTurn {
	t.Helper()
	turns := []VirtualTurn{officeExampleTurn(request.Text, officeExampleAttachments(t, requestDirectory, request.Attachments))}
	for _, followUp := range request.FollowUps {
		turns = append(turns, officeExampleTurn(followUp, nil))
	}
	return turns
}

func officeExampleTurn(prompt string, attachments []connectors.InputAttachment) VirtualTurn {
	return VirtualTurn{
		Prompt:           prompt,
		ConversationType: "direct",
		RouterTaskShape:  agentcontract.TaskShapeMaintenanceTask,
		InputAttachments: attachments,
		AllowedTaskStatuses: []task.TaskStatus{
			task.TaskStatusCompleted, task.TaskStatusWaitingApproval, task.TaskStatusWaitingUserInput, task.TaskStatusFailed, task.TaskStatusBlocked,
		},
	}
}

func runOfficeExample(t *testing.T, apiKey string, request officeExampleRequest, requestDirectory string, outputDirectory string, company officeExampleCompany) VirtualSessionResult {
	t.Helper()
	if errorValue := os.MkdirAll(filepath.Join(outputDirectory, "decision-images"), 0o755); errorValue != nil {
		t.Fatal(errorValue)
	}
	writeOfficeExampleModels(t, outputDirectory)
	loopDecisions := decisions.Endpoint{URL: officeExampleDecisionsEndpoint, ModelName: officeExampleDecisionModel, APIKey: apiKey}.DecisionModel()
	scriptDecisions := decisions.Endpoint{URL: officeExampleDecisionsEndpoint, ModelName: officeExampleDecisionModel, APIKey: apiKey}.DecisionModel()
	medium := officeExampleTierModel(t, apiKey, "medium")
	scenario := VirtualSessionScenario{
		Name:                  "office_example_" + request.Name,
		ArtifactDirectoryPath: outputDirectory,
		LanguageModel:         officeExampleTierModel(t, apiKey, "low"),
		IntakeLanguageModel:   officeExampleTierModel(t, apiKey, "low"),
		XLowLanguageModel:     officeExampleTierModel(t, apiKey, "minimal"),
		LowLanguageModel:      officeExampleTierModel(t, apiKey, "low"),
		MediumLanguageModel:   medium,
		HighLanguageModel:     officeExampleTierModel(t, apiKey, "high"),
		XHighLanguageModel:    officeExampleTierModel(t, apiKey, "xhigh"),
		MaxLanguageModel:      officeExampleTierModel(t, apiKey, "max"),
		DisableScriptedModel:  true,
		UseLooseAssertions:    true,
		IsDeliveredOverACP:    true,
		RecordCatalogURL:      startCompanyRecordCatalog(t, company),
		SkillDirectoryPaths:   officeExampleSkillDirectories(),
		AllowedTools:          append(agentruntime.KernelToolNames(), append(officeExampleRecordToolNames(t), toolcontract.ImageReadToolName)...),
		CapabilityToolNames:   []string{toolcontract.ImageReadToolName},
		DecisionModel:         &decisionRecorder{label: "decision", delegate: loopDecisions, directory: outputDirectory},
		ConfigureToolCatalog: func(builder *agentruntime.ToolCatalogBuilder) {
			builder.UseWithheldSkillsReporter(func(withheld agentruntime.WithheldSkills) {
				if missing := withheld.MissingToolNamesBySkill[officeExampleSkillName()]; len(missing) > 0 {
					t.Errorf("the session withheld the %s skill for want of %v", officeExampleSkillName(), missing)
				}
			})
			builder.UseScriptModels(
				&decisionRecorder{label: "script", delegate: scriptDecisions, directory: outputDirectory},
				languageRecorder{label: "generate", delegate: medium, directory: outputDirectory},
			)
		},
		Turns: officeExampleTurns(t, requestDirectory, request),
	}
	timeout := time.Duration(request.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 45 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	started := time.Now()
	result, runError := RunVirtualSession(ctx, scenario)
	preserveLiveSessionEvidence(t, outputDirectory, result, runError)
	t.Logf("office example %s finished in %.0fs, error %v", request.Name, time.Since(started).Seconds(), runError)
	if runError != nil {
		t.Fatal(runError)
	}
	return result
}
