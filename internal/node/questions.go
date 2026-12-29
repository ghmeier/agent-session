package node

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ghmeier/agent-session/internal/claudecode"
	"github.com/ghmeier/agent-session/internal/protocol"
)

const (
	dialogCheckInterval = 300 * time.Millisecond
	dialogOpeningTime   = 3 * time.Second
)

var errQuestionClosed = errors.New("that question is no longer open")

type askedQuestions struct {
	protocol.AskRequest
	sessionFile string
	shown       bool
	answers     []string
	done        chan []string
}

func (asked *askedQuestions) open() []protocol.Question {
	var open []protocol.Question
	for index, question := range asked.Questions {
		if asked.shown && asked.answers[index] == "" {
			open = append(open, question)
		}
	}
	return open
}

// Claude Code runs the hook of some dialogs that it does not show until the hook ends, such as those of a background
// subagent, and in a run without a terminal it never shows one. Only questions that the user can see stay open.
func (node *Node) ask(ctx context.Context, request protocol.AskRequest) ([]string, error) {
	asked := &askedQuestions{AskRequest: request, answers: make([]string, len(request.Questions)), done: make(chan []string, 1)}
	for index := range asked.Questions {
		asked.Questions[index].ID, asked.Questions[index].AskedAt = strings.ToLower(rand.Text()[:12]), request.AskedAt
	}
	node.mutex.Lock()
	session := node.state.session(request.Session)
	replacedByNewer := slices.ContainsFunc(node.asked, func(other *askedQuestions) bool {
		return other.Session == request.Session && other.AskedAt.After(request.AskedAt)
	})
	if session == nil || replacedByNewer {
		node.mutex.Unlock()
		return nil, nil
	}
	asked.sessionFile = session.SessionFile
	node.withdrawQuestions(request.Session)
	node.asked = append(node.asked, asked)
	node.mutex.Unlock()
	defer func() {
		node.mutex.Lock()
		node.removeQuestions(asked)
		node.mutex.Unlock()
	}()

	checks := time.NewTicker(dialogCheckInterval)
	defer checks.Stop()
	for opening := time.Now(); ; {
		waiting, known := claudecode.Waiting(asked.sessionFile, request.Session)
		node.mutex.Lock()
		asked.shown = waiting || asked.shown
		closed := asked.shown && known && !waiting || !asked.shown && time.Since(opening) > dialogOpeningTime
		if slices.Contains(node.asked, asked) && (closed || node.state.session(request.Session) == nil) {
			node.removeQuestions(asked)
			asked.done <- nil
		}
		node.mutex.Unlock()
		select {
		case answers := <-asked.done:
			return answers, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-checks.C:
		}
	}
}

func (node *Node) removeQuestions(asked *askedQuestions) {
	node.asked = slices.DeleteFunc(node.asked, func(other *askedQuestions) bool { return other == asked })
}

func (node *Node) withdrawQuestions(session string) {
	for _, asked := range slices.Clone(node.asked) {
		if asked.Session == session {
			node.removeQuestions(asked)
			asked.done <- nil
		}
	}
}

func (node *Node) attachQuestions(sessions []protocol.Session) {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	for index, session := range sessions {
		sessions[index].Questions = nil
		for _, asked := range node.asked {
			if session.DeviceID == "" && asked.Session == session.ID {
				sessions[index].Questions = asked.open()
			}
		}
	}
}

func (node *Node) answer(answer protocol.AnswerRequest) error {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	for _, asked := range node.asked {
		for _, question := range asked.open() {
			if question.ID != answer.Question {
				continue
			}
			if waiting, known := claudecode.Waiting(asked.sessionFile, asked.Session); known && !waiting {
				return errQuestionClosed
			}
			if err := question.Check(answer.Text); err != nil {
				return err
			}
			index := slices.IndexFunc(asked.Questions, func(other protocol.Question) bool { return other.ID == question.ID })
			asked.answers[index] = answer.Text
			if len(asked.open()) == 0 {
				node.removeQuestions(asked)
				asked.done <- asked.answers
			}
			return nil
		}
	}
	return errQuestionClosed
}
