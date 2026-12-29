package protocol

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

type Prompt struct {
	ID        string     `json:"id"`
	Session   string     `json:"session,omitempty"`
	Questions []Question `json:"questions"`
	OpenedAt  time.Time  `json:"opened_at,omitzero"`
}

type Question struct {
	Text     string   `json:"text"`
	Detail   string   `json:"detail,omitempty"`
	Options  []Option `json:"options"`
	Multiple bool     `json:"multiple"`
	FreeText bool     `json:"free_text"`
}

type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type PromptAnswer struct {
	Prompt  string   `json:"prompt"`
	Answers []string `json:"answers"`
}

func (prompt Prompt) Check(answers []string) error {
	if len(answers) != len(prompt.Questions) {
		return fmt.Errorf("the prompt has %d questions, and %d answers were given", len(prompt.Questions), len(answers))
	}
	for index, question := range prompt.Questions {
		answer := answers[index]
		if answer == "" {
			return errors.New("an answer is empty")
		}
		isOption := slices.ContainsFunc(question.Options, func(option Option) bool { return option.Label == answer })
		if !isOption && !question.FreeText {
			return fmt.Errorf("%q is not one of the options of %q", answer, question.Text)
		}
	}
	return nil
}
