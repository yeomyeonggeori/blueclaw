package serverquestion

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yeomyeonggeori/blueclaw/internal/mcp"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
)

const acceptedAction = "accept"

type Form struct {
	question  agentcontract.ServerQuestion
	requestID string
	message   string
	pick      *pick
}

type pick struct {
	fieldName string
	title     string
	options   []option
}

type option struct {
	value string
	label string
}

type requestedSchema struct {
	Properties map[string]requestedField `json:"properties"`
}

type requestedField struct {
	Title       string        `json:"title"`
	Description string        `json:"description"`
	Enum        []string      `json:"enum"`
	EnumNames   []string      `json:"enumNames"`
	OneOf       []namedOption `json:"oneOf"`
}

type namedOption struct {
	Const string `json:"const"`
	Title string `json:"title"`
}

func Read(question agentcontract.ServerQuestion) (Form, error) {
	var requests sdkmcp.InputRequestMap
	if errorValue := json.Unmarshal(question.InputRequests, &requests); errorValue != nil {
		return Form{}, fmt.Errorf("the server asked something that could not be read: %w", errorValue)
	}
	if len(requests) != 1 {
		return Form{}, fmt.Errorf("the server asked %d things at once, and a person is asked one at a time", len(requests))
	}
	requestID := slices.Collect(maps.Keys(requests))[0]
	asked, isElicitation := requests[requestID].(*sdkmcp.ElicitParams)
	if !isElicitation || asked.URL != "" {
		return Form{}, errors.New("the server asked for something other than a form a person fills in")
	}
	picked, errorValue := pickOf(asked.RequestedSchema)
	if errorValue != nil {
		return Form{}, errorValue
	}
	return Form{question: question, requestID: requestID, message: strings.TrimSpace(asked.Message), pick: picked}, nil
}

func pickOf(written any) (*pick, error) {
	document, errorValue := json.Marshal(written)
	if errorValue != nil {
		return nil, errorValue
	}
	var schema requestedSchema
	if errorValue := json.Unmarshal(document, &schema); errorValue != nil {
		return nil, fmt.Errorf("the server's form could not be read: %w", errorValue)
	}
	if len(schema.Properties) == 0 {
		return nil, nil
	}
	fieldNames := slices.Sorted(maps.Keys(schema.Properties))
	options := optionsOf(schema.Properties[fieldNames[0]])
	if len(fieldNames) > 1 || len(options) == 0 {
		return nil, fmt.Errorf("the server's form asks for %s, and a question here is answered by picking one of its options", strings.Join(fieldNames, ", "))
	}
	return &pick{fieldName: fieldNames[0], title: titleOf(schema.Properties[fieldNames[0]]), options: options}, nil
}

func optionsOf(field requestedField) []option {
	options := []option{}
	for _, named := range field.OneOf {
		options = append(options, optionNamed(named.Const, named.Title))
	}
	for index, value := range field.Enum {
		label := ""
		if index < len(field.EnumNames) {
			label = field.EnumNames[index]
		}
		options = append(options, optionNamed(value, label))
	}
	return options
}

func optionNamed(value string, label string) option {
	if strings.TrimSpace(label) == "" {
		return option{value: value, label: value}
	}
	return option{value: value, label: strings.TrimSpace(label)}
}

func titleOf(field requestedField) string {
	if title := strings.TrimSpace(field.Title); title != "" {
		return title
	}
	return strings.TrimSpace(field.Description)
}

func (form Form) Question() agentcontract.ServerQuestion {
	return form.question
}

func (form Form) Text(serverName string) string {
	parts := []string{"**" + strings.TrimSpace(serverName) + "**", form.message}
	if form.pick != nil {
		parts = append(parts, form.pick.title)
	}
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), "\n\n")
}

func (form Form) Choices() []holdrecord.Choice {
	if form.pick == nil {
		return nil
	}
	choices := []holdrecord.Choice{}
	for index, offered := range form.pick.options {
		choices = append(choices, holdrecord.Choice{Key: choiceKeyAt(index), Label: offered.label})
	}
	return choices
}

func choiceKeyAt(index int) string {
	return strconv.Itoa(index + 1)
}

func (form Form) AnswerWith(choiceKey string) (mcp.Answer, error) {
	content, errorValue := form.contentOf(choiceKey)
	if errorValue != nil {
		return mcp.Answer{}, errorValue
	}
	return mcp.Answer{
		InputResponses: sdkmcp.InputResponseMap{form.requestID: &sdkmcp.ElicitResult{Action: acceptedAction, Content: content}},
		RequestState:   form.question.RequestState,
	}, nil
}

func (form Form) contentOf(choiceKey string) (map[string]any, error) {
	if form.pick == nil {
		return map[string]any{}, nil
	}
	for index, offered := range form.pick.options {
		if choiceKeyAt(index) == choiceKey {
			return map[string]any{form.pick.fieldName: offered.value}, nil
		}
	}
	return nil, errors.New("the requester picked none of the options the server offered")
}
