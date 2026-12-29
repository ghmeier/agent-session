package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const questionTool = "AskUserQuestion"

type Prompt struct {
	ID       string          `json:"id"`
	Session  string          `json:"session"`
	Tool     string          `json:"tool"`
	Input    json.RawMessage `json:"input"`
	OpenedAt time.Time       `json:"opened_at,omitzero"`
}

type PromptAnswer struct {
	Prompt  string            `json:"prompt"`
	Allow   bool              `json:"allow"`
	Reason  string            `json:"reason,omitempty"`
	Answers map[string]string `json:"answers,omitempty"`
}

func (prompt Prompt) Check(answer PromptAnswer) error {
	if !answer.Allow {
		return nil
	}
	if prompt.Tool != questionTool {
		if len(answer.Answers) > 0 {
			return errors.New("this prompt asks no question; allow it or deny it")
		}
		return nil
	}
	var asked struct {
		Questions []struct {
			Question string `json:"question"`
		} `json:"questions"`
	}
	if err := json.Unmarshal(prompt.Input, &asked); err != nil {
		return fmt.Errorf("reading the questions: %w", err)
	}
	for _, question := range asked.Questions {
		if answer.Answers[question.Question] == "" {
			return fmt.Errorf("the question %q has no answer", question.Question)
		}
	}
	if len(answer.Answers) != len(asked.Questions) {
		return errors.New("there is an answer to a question that was not asked")
	}
	return nil
}

func (prompt Prompt) InputWith(answer PromptAnswer) (json.RawMessage, error) {
	if len(answer.Answers) == 0 {
		return prompt.Input, nil
	}
	var input map[string]json.RawMessage
	if err := json.Unmarshal(prompt.Input, &input); err != nil {
		return nil, err
	}
	answers, err := json.Marshal(answer.Answers)
	if err != nil {
		return nil, err
	}
	input["answers"] = answers
	return json.Marshal(input)
}
