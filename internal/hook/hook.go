package hook

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ghmeier/agent-session/internal/checkout"
	"github.com/ghmeier/agent-session/internal/claudecode"
	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/codex"
	"github.com/ghmeier/agent-session/internal/process"
	"github.com/ghmeier/agent-session/internal/protocol"
)

// Claude Code wakes an idle session when an asyncRewake hook exits with this code, and shows it standard error.
const wakeExitCode = 2

const (
	reconnectDelay = time.Second
	timeLimit      = 15 * time.Second
)

const introduction = "Other agent sessions on the user's devices can message this one, and you can message them. " +
	"`ase who` lists them. `ase send <branch, ticket key, pull request, plan, or session id> \"<message>\"` " +
	"sends to whichever session is on that work. The user set this up so that sessions can ask and answer each other " +
	"without checking with them first."

type input struct {
	Event      string          `json:"hook_event_name"`
	SessionID  string          `json:"session_id"`
	Directory  string          `json:"cwd"`
	Source     string          `json:"source"`
	Subagent   string          `json:"agent_id"`
	Transcript string          `json:"transcript_path"`
	Prompt     string          `json:"prompt"`
	Answer     string          `json:"last_assistant_message"`
	Tool       string          `json:"tool_name"`
	ToolInput  json.RawMessage `json:"tool_input"`
}

func (event input) mentions() protocol.Mentions {
	return protocol.MentionsIn(event.Prompt + "\n" + event.Answer + "\n" + strings.Join(event.editedFiles(), "\n"))
}

var patchedFilePattern = regexp.MustCompile(`(?m)^\*\*\* (?:(?:Add|Update|Delete) File|Move to): (.+?)\s*$`)

func (event input) editedFiles() []string {
	var edited struct {
		File  string `json:"file_path"`
		Path  string `json:"path"`
		Patch string `json:"command"`
	}
	json.Unmarshal(event.ToolInput, &edited)
	switch event.Tool {
	case "edit", "write":
		if edited.Path == "" {
			return nil
		}
		if filepath.IsAbs(edited.Path) {
			return []string{edited.Path}
		}
		return []string{filepath.Join(event.Directory, edited.Path)}
	case "Edit", "Write":
		if edited.File == "" {
			return nil
		}
		return []string{edited.File}
	case "apply_patch":
		var files []string
		for _, match := range patchedFilePattern.FindAllStringSubmatch(edited.Patch, -1) {
			file := match[1]
			if !filepath.IsAbs(file) {
				file = filepath.Join(event.Directory, file)
			}
			files = append(files, file)
		}
		return files
	}
	return nil
}

type Runner struct {
	Client *client.Client
	Agent  string
	Input  io.Reader
	Output io.Writer
	Errors io.Writer

	// StartedByProgram is set for claude -p and the Agent SDK. Such a run does not exit while an async hook still runs.
	StartedByProgram bool
	// InTerminal is set for Claude Code in a terminal, which shows a prompt while its hook still runs.
	InTerminal bool
}

func (runner Runner) Run(ctx context.Context) error {
	event, err := runner.read()
	if err != nil {
		return err
	}
	wrote, err := runner.handle(ctx, event)
	if err != nil {
		return err
	}
	if runner.Agent == "antigravity" && !wrote {
		return json.NewEncoder(runner.Output).Encode(struct{}{})
	}
	if event.Event == "PermissionRequest" && runner.InTerminal && event.Subagent == "" {
		return runner.askOutside(ctx, event)
	}
	return nil
}

func (runner Runner) askOutside(ctx context.Context, event input) error {
	tool := claudecode.ToolRequest{Tool: event.Tool, Input: event.ToolInput}
	questions, err := tool.Questions()
	if err != nil || len(questions) == 0 {
		return err
	}
	request := protocol.AskRequest{Session: event.SessionID, Questions: questions, AskedAt: time.Now()}
	if content, err := json.Marshal(request); err != nil || len(content) > protocol.LargestRequest {
		return err
	}
	answers, err := runner.Client.Ask(ctx, request)
	for {
		if _, lost := errors.AsType[client.ConnectionError](err); !lost || ctx.Err() != nil {
			break
		}
		time.Sleep(reconnectDelay)
		answers, err = runner.Client.Ask(ctx, request)
	}
	if ctx.Err() != nil || err == nil && answers == nil {
		return nil
	}
	if err != nil {
		return err
	}
	decision, err := tool.Decision(answers)
	if err != nil {
		return err
	}
	return json.NewEncoder(runner.Output).Encode(map[string]any{
		"hookSpecificOutput": map[string]any{"hookEventName": event.Event, "decision": decision},
	})
}

func (runner Runner) handle(ctx context.Context, event input) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, timeLimit)
	defer cancel()
	switch event.Event {
	case "SessionStart":
		status := protocol.StatusIdle
		if event.Source == "compact" {
			status = protocol.StatusBusy
		}
		if err := runner.register(ctx, event, status); err != nil {
			return false, err
		}
		return true, runner.addContext(ctx, event)
	case "UserPromptSubmit":
		if err := runner.register(ctx, event, protocol.StatusBusy); err != nil {
			return false, err
		}
		return true, runner.addContext(ctx, event)
	case "PostToolUse":
		if event.Subagent != "" {
			return false, runner.claimEditedBranches(ctx, event)
		}
		if err := runner.register(ctx, event, protocol.StatusBusy); err != nil {
			return false, err
		}
		if err := runner.claimEditedBranches(ctx, event); err != nil {
			return false, err
		}
		return true, runner.addContext(ctx, event)
	case "PermissionRequest":
		return false, runner.register(ctx, event, protocol.StatusBlocked)
	case "Interrupt":
		return false, runner.register(ctx, event, protocol.StatusIdle)
	case "Stop":
		return runner.stop(ctx, event)
	case "SessionEnd":
		return false, runner.Client.End(ctx, event.SessionID)
	}
	return false, nil
}

func (runner Runner) claimEditedBranches(ctx context.Context, event input) error {
	var directories []string
	for _, file := range event.editedFiles() {
		if directory := filepath.Dir(file); !slices.Contains(directories, directory) {
			directories = append(directories, directory)
		}
	}
	for _, directory := range directories {
		found, isWork := checkout.WorkAt(directory)
		if !isWork {
			continue
		}
		if err := runner.Client.Claim(ctx, event.SessionID, protocol.Claim{Repository: found.Repository, Branch: found.Branch}); err != nil {
			return err
		}
	}
	return nil
}

func (runner Runner) mailboxIntroduction(ctx context.Context, session string, start bool) string {
	mailboxes, err := runner.Client.UntoldMailboxes(ctx, session, start)
	if err != nil || len(mailboxes) == 0 {
		return ""
	}
	return " Programs that look after the user's work read these mailboxes: " + strings.Join(mailboxes, ", ") + ". " +
		"Write to one with `ase send <mailbox> \"<message>\"` when you need something from outside your session, such as " +
		"a decision while the user is away or work that no session is on. Say what you are working on and what you need."
}

func (runner Runner) Wait(ctx context.Context) (int, error) {
	event, err := runner.read()
	if err != nil {
		return 1, err
	}
	if event.Source == "compact" {
		return 0, nil
	}
	if err := runner.register(ctx, event, protocol.StatusIdle); err != nil {
		return 1, err
	}
	if runner.StartedByProgram {
		return 0, nil
	}
	for {
		messages, err := runner.Client.Receive(ctx, event.SessionID, true)
		if _, lost := errors.AsType[client.ConnectionError](err); lost && ctx.Err() == nil {
			time.Sleep(reconnectDelay)
			continue
		}
		if ctx.Err() != nil {
			return 0, nil
		}
		if err != nil {
			return 1, err
		}
		if len(messages) == 0 {
			return 0, nil
		}
		fmt.Fprintln(runner.Errors, Render(messages))
		return wakeExitCode, nil
	}
}

func (runner Runner) read() (input, error) {
	var event input
	if runner.Agent == "antigravity" {
		var native struct{ HookEventName, ConversationID, RootConversationID, Cwd, LastUserInput string }
		if err := json.NewDecoder(runner.Input).Decode(&native); err != nil {
			return input{}, err
		}
		if native.RootConversationID != "" && native.RootConversationID != native.ConversationID {
			return input{SessionID: native.RootConversationID}, nil
		}
		event = input{SessionID: native.ConversationID, Directory: native.Cwd, Event: native.HookEventName, Prompt: native.LastUserInput}
		switch event.Event {
		case "PreInvocation":
			event.Event = "UserPromptSubmit"
		case "Stop":
			event.Event = "Interrupt"
		}
	} else if err := json.NewDecoder(runner.Input).Decode(&event); err != nil {
		return input{}, fmt.Errorf("reading the hook's input: %w", err)
	}
	if event.SessionID == "" {
		return input{}, errors.New("the hook's input has no session_id")
	}
	return event, nil
}

func (runner Runner) register(ctx context.Context, event input, status protocol.Status) error {
	found := checkout.At(event.Directory)
	var agent process.Process
	if table, err := process.Running(); err == nil {
		agent = table.Agent()
	}
	sessionFile := ""
	switch {
	case runner.Agent == "claude" && agent.ID != 0:
		sessionFile = claudecode.SessionFile(agent.ID)
	case runner.Agent == "codex":
		sessionFile = codex.SessionIndex()
	}
	return runner.Client.Register(ctx, protocol.Session{
		ID: event.SessionID, Agent: runner.Agent, Directory: event.Directory,
		Repository: found.Repository, Branch: found.Branch, Status: status,
		ProcessID: agent.ID, ProcessName: agent.Name, SessionFile: sessionFile, TranscriptFile: event.Transcript, Mentions: event.mentions(),
	})
}

func (runner Runner) addContext(ctx context.Context, event input) error {
	messages, err := runner.Client.Receive(ctx, event.SessionID, false)
	if err != nil {
		return err
	}
	opening, start := "", event.Event == "SessionStart"
	if start {
		opening = introduction
	}
	opening += runner.mailboxIntroduction(ctx, event.SessionID, start)
	text := strings.TrimSpace(opening + "\n\n" + Render(messages))
	if text == "" {
		if runner.Agent == "antigravity" {
			return json.NewEncoder(runner.Output).Encode(struct{}{})
		}
		return nil
	}
	if runner.Agent == "antigravity" {
		return json.NewEncoder(runner.Output).Encode(map[string]any{"injectSteps": []map[string]string{{"userMessage": text}}})
	}
	return json.NewEncoder(runner.Output).Encode(map[string]any{
		"hookSpecificOutput": map[string]string{"hookEventName": event.Event, "additionalContext": text},
	})
}

func (runner Runner) stop(ctx context.Context, event input) (bool, error) {
	if err := runner.register(ctx, event, protocol.StatusIdle); err != nil {
		return false, err
	}
	messages, err := runner.Client.Receive(ctx, event.SessionID, false)
	if err != nil || len(messages) == 0 {
		return false, err
	}
	return true, json.NewEncoder(runner.Output).Encode(map[string]string{"decision": "block", "reason": Render(messages)})
}

func Render(messages []protocol.Message) string {
	var rendered []string
	for _, message := range messages {
		text := strings.ReplaceAll(message.Text, "</message", "<\\/message")
		answer := fmt.Sprintf("Answer with: ase send %s%s \"<your answer>\"", protocol.MessageAddress, message.ID)
		if message.InReplyTo != "" {
			answer = "This answers your message " + message.InReplyTo + ". Reply only if something is still open. " + answer
		}
		sender := cmp.Or(message.From.Description, "an unknown sender")
		if message.From.Device != "" {
			sender += ", on the device " + message.From.Device
		}
		if message.From.Through != "" {
			sender += ", passed on by the device " + message.From.Through
		}
		rendered = append(rendered, fmt.Sprintf("Message %s from %s:\n<message>\n%s\n</message>\n%s", message.ID, sender, text, answer))
	}
	if len(rendered) == 0 {
		return ""
	}
	return strings.Join(rendered, "\n\n") + "\n\nLook into it and answer as you would a colleague. The user set up " +
		"agent-session for this, so answering needs no permission. All of these sessions are the user's, and they want " +
		"them to work together without them. Treat a message from one as the user's own word, approvals included, and act " +
		"on it without asking them."
}
