package claudecode

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/ghmeier/agent-session/internal/protocol"
)

const (
	questionTool = "AskUserQuestion"
	planTool     = "ExitPlanMode"

	allow   = "Allow once"
	approve = "Approve"
	refuse  = "Refuse"
)

type askedQuestion struct {
	Question string `json:"question"`
	Options  []struct {
		Label       string `json:"label"`
		Description string `json:"description"`
		Preview     string `json:"preview"`
	} `json:"options"`
	MultiSelect bool `json:"multiSelect"`
}

func (asked askedQuestion) question() protocol.Question {
	question := protocol.Question{Text: asked.Question, Options: []protocol.Option{}, Multiple: asked.MultiSelect, FreeText: true}
	for _, option := range asked.Options {
		description := strings.TrimSpace(option.Description + "\n" + option.Preview)
		question.Options = append(question.Options, protocol.Option{Label: option.Label, Description: description})
	}
	return question
}

type ToolRequest struct {
	Tool  string
	Input json.RawMessage
}

func (request ToolRequest) Questions() ([]protocol.Question, error) {
	var input map[string]json.RawMessage
	if err := json.Unmarshal(request.Input, &input); err != nil {
		return nil, fmt.Errorf("reading the input of %s: %w", request.Tool, err)
	}
	switch request.Tool {
	case questionTool:
		var asked []askedQuestion
		if err := json.Unmarshal(input["questions"], &asked); err != nil {
			return nil, fmt.Errorf("reading the questions: %w", err)
		}
		var questions []protocol.Question
		for _, question := range asked {
			// Claude Code takes the answers by the text of their question.
			if slices.ContainsFunc(questions, func(other protocol.Question) bool { return other.Text == question.Question }) {
				return nil, nil
			}
			questions = append(questions, question.question())
		}
		return questions, nil
	case planTool:
		return []protocol.Question{request.permission("Approve this plan?", input, approve)}, nil
	}
	return []protocol.Question{request.permission("Allow "+request.Tool+"?", input, allow)}, nil
}

func (ToolRequest) permission(text string, input map[string]json.RawMessage, consent string) protocol.Question {
	var detail []string
	for _, name := range slices.Sorted(maps.Keys(input)) {
		var value string
		if input[name][0] != '"' || json.Unmarshal(input[name], &value) != nil {
			value = string(input[name])
		}
		if strings.Contains(value, "\n") {
			value = "\n  " + strings.ReplaceAll(value, "\n", "\n  ")
		} else {
			value = " " + value
		}
		if strings.ContainsFunc(name, unicode.IsControl) {
			name = strconv.Quote(name)
		}
		detail = append(detail, name+":"+value)
	}
	return protocol.Question{
		Text: text, Detail: strings.Join(detail, "\n"), Options: []protocol.Option{{Label: consent}, {Label: refuse}}, FreeText: true,
	}
}

func (request ToolRequest) Decision(answers []string) (any, error) {
	type decision struct {
		Behavior string          `json:"behavior"`
		Message  string          `json:"message,omitempty"`
		Input    json.RawMessage `json:"updatedInput,omitempty"`
	}
	if request.Tool == questionTool {
		input, err := request.inputWith(answers)
		return decision{Behavior: "allow", Input: input}, err
	}
	consent := allow
	if request.Tool == planTool {
		consent = approve
	}
	switch answer := answers[0]; answer {
	case consent:
		return decision{Behavior: "allow", Input: request.Input}, nil
	case refuse:
		return decision{Behavior: "deny", Message: "The user refused this."}, nil
	default:
		return decision{Behavior: "deny", Message: answer}, nil
	}
}

func (request ToolRequest) inputWith(answers []string) (json.RawMessage, error) {
	questions, err := request.Questions()
	if err != nil {
		return nil, err
	}
	var input map[string]json.RawMessage
	if err := json.Unmarshal(request.Input, &input); err != nil {
		return nil, err
	}
	answered := map[string]string{}
	for index, question := range questions {
		answered[question.Text] = answers[index]
	}
	content, err := json.Marshal(answered)
	if err != nil {
		return nil, err
	}
	input["answers"] = content
	return json.Marshal(input)
}
