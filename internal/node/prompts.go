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
	promptCheckInterval = 300 * time.Millisecond
	promptOpeningTime   = 3 * time.Second
)

var errPromptClosed = errors.New("that prompt is no longer open")

type heldPrompt struct {
	protocol.Prompt
	sessionFile string
	shown       bool
	answer      chan *protocol.PromptAnswer
}

// Claude Code runs the hook of some prompts that it does not show until the hook ends, such as those of a background
// subagent, and in a run without a terminal it never shows one. Only a prompt that the user can see is held.
func (node *Node) holdPrompt(ctx context.Context, request protocol.Prompt) (*protocol.PromptAnswer, error) {
	held := &heldPrompt{Prompt: request, answer: make(chan *protocol.PromptAnswer, 1)}
	held.ID = strings.ToLower(rand.Text()[:12])
	node.mutex.Lock()
	session := node.state.session(request.Session)
	replacedByNewer := slices.ContainsFunc(node.prompts, func(other *heldPrompt) bool {
		return other.Session == request.Session && other.OpenedAt.After(request.OpenedAt)
	})
	if session == nil || replacedByNewer {
		node.mutex.Unlock()
		return nil, nil
	}
	held.sessionFile = session.SessionFile
	node.releasePrompt(request.Session)
	node.prompts = append(node.prompts, held)
	node.mutex.Unlock()
	defer node.dropPrompt(held)

	checks := time.NewTicker(promptCheckInterval)
	defer checks.Stop()
	for opening := time.Now(); ; {
		waiting, known := claudecode.Waiting(held.sessionFile, request.Session)
		node.mutex.Lock()
		held.shown = waiting || held.shown
		closed := held.shown && known && !waiting || !held.shown && time.Since(opening) > promptOpeningTime
		open := slices.Contains(node.prompts, held)
		if open && (closed || node.state.session(request.Session) == nil) {
			node.prompts = slices.DeleteFunc(node.prompts, func(other *heldPrompt) bool { return other == held })
			held.answer <- nil
		}
		node.mutex.Unlock()
		select {
		case answer := <-held.answer:
			return answer, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-checks.C:
		}
	}
}

func (node *Node) releasePrompt(session string) {
	node.prompts = slices.DeleteFunc(node.prompts, func(held *heldPrompt) bool {
		if held.Session != session {
			return false
		}
		held.answer <- nil
		return true
	})
}

func (node *Node) dropPrompt(held *heldPrompt) {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	node.prompts = slices.DeleteFunc(node.prompts, func(other *heldPrompt) bool { return other == held })
}

func (node *Node) attachPrompts(sessions []protocol.Session) {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	for index, session := range sessions {
		sessions[index].Prompt = nil
		for _, held := range node.prompts {
			if held.shown && held.Session == session.ID && session.DeviceID == "" {
				sessions[index].Prompt = &protocol.Prompt{ID: held.ID, Questions: held.Questions, OpenedAt: held.OpenedAt}
			}
		}
	}
}

func (node *Node) answerPrompt(answer protocol.PromptAnswer) error {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	index := slices.IndexFunc(node.prompts, func(held *heldPrompt) bool { return held.shown && held.ID == answer.Prompt })
	if index < 0 {
		return errPromptClosed
	}
	held := node.prompts[index]
	if waiting, known := claudecode.Waiting(held.sessionFile, held.Session); known && !waiting {
		return errPromptClosed
	}
	if err := held.Check(answer.Answers); err != nil {
		return err
	}
	held.answer <- &answer
	node.prompts = slices.Delete(node.prompts, index, index+1)
	return nil
}
