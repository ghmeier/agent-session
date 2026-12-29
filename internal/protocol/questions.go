package protocol

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

const (
	LargestRequest = 1 << 20

	MessageAddress  = "message:"
	QuestionAddress = "question:"
)

type Question struct {
	ID       string    `json:"id"`
	Text     string    `json:"text"`
	Detail   string    `json:"detail,omitempty"`
	Options  []Option  `json:"options"`
	Multiple bool      `json:"multiple"`
	FreeText bool      `json:"free_text"`
	AskedAt  time.Time `json:"asked_at,omitzero"`
}

type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type AskRequest struct {
	Session   string     `json:"session"`
	Questions []Question `json:"questions"`
	AskedAt   time.Time  `json:"asked_at"`
}

type AnswerRequest struct {
	Question string `json:"question"`
	Text     string `json:"text"`
}

func (question Question) Check(answer string) error {
	if answer == "" {
		return errors.New("the answer is empty")
	}
	isOption := slices.ContainsFunc(question.Options, func(option Option) bool { return option.Label == answer })
	if !isOption && !question.FreeText {
		return fmt.Errorf("%q is not one of the options of %q", answer, question.Text)
	}
	return nil
}
