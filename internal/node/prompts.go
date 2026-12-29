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

type heldPrompt struct {
	protocol.Prompt
	shown  bool
	answer chan *protocol.PromptAnswer
}

// Claude Code runs the hook of some prompts that it does not show until the hook ends, such as those of a background
// subagent, and in a run without a terminal it never shows one. Only a prompt that the user can see is held.
func (node *Node) holdPrompt(ctx context.Context, request protocol.Prompt) (*protocol.PromptAnswer, error) {
	held := &heldPrompt{Prompt: request, answer: make(chan *protocol.PromptAnswer, 1)}
	held.ID, held.OpenedAt = strings.ToLower(rand.Text()[:12]), node.now()
	node.mutex.Lock()
	session := node.state.session(request.Session)
	if session == nil {
		node.mutex.Unlock()
		return nil, nil
	}
	file := session.SessionFile
	node.releasePrompt(request.Session)
	node.prompts = append(node.prompts, held)
	node.mutex.Unlock()
	defer node.dropPrompt(held)

	checks := time.NewTicker(promptCheckInterval)
	defer checks.Stop()
	for opening := time.Now(); ; {
		waiting, known := claudecode.Waiting(file, request.Session)
		node.mutex.Lock()
		held.shown = waiting || held.shown
		closed := held.shown && known && !waiting || !held.shown && time.Since(opening) > promptOpeningTime
		if closed {
			node.releasePrompt(request.Session)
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

func (node *Node) openPrompts() []protocol.Prompt {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	prompts := []protocol.Prompt{}
	for _, held := range node.prompts {
		if held.shown {
			prompts = append(prompts, held.Prompt)
		}
	}
	return prompts
}

func (node *Node) answerPrompt(answer protocol.PromptAnswer) error {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	index := slices.IndexFunc(node.prompts, func(held *heldPrompt) bool { return held.shown && held.ID == answer.Prompt })
	if index < 0 {
		return errors.New("that prompt is no longer open")
	}
	held := node.prompts[index]
	if err := held.Check(answer); err != nil {
		return err
	}
	held.answer <- &answer
	node.prompts = slices.Delete(node.prompts, index, index+1)
	return nil
}
