package transcript

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ghmeier/agent-session/internal/protocol"
)

// Claude Code does not document its transcript. It writes a pr-link record mostly when a session creates, pushes to or
// edits a pull request.
type claudeRecord struct {
	Type        string    `json:"type"`
	Timestamp   time.Time `json:"timestamp"`
	IsVirtual   bool      `json:"isVirtual"`
	IsMeta      bool      `json:"isMeta"`
	IsSidechain bool      `json:"isSidechain"`
	IsError     bool      `json:"isApiErrorMessage"`
	PullRequest string    `json:"prUrl"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

var (
	claudeLimit      = regexp.MustCompile(`(?i)usage limit|limit reached|hit your .*limit`)
	claudeLimitReset = regexp.MustCompile(`(?i)limit reached\|(\d{9,})`)
)

func recordClaude(line []byte, content *content) {
	var record claudeRecord
	if json.Unmarshal(line, &record) != nil || record.IsVirtual || record.IsMeta || record.IsSidechain {
		return
	}
	switch record.Type {
	case "pr-link":
		content.worksOn = protocol.MentionsIn(record.PullRequest).After(content.worksOn)
	case "user":
		content.limit = nil
	case "assistant":
		text := record.text()
		content.limit = nil
		if !record.IsError {
			content.reply(text, record.Timestamp)
		} else if claudeLimit.MatchString(text) {
			content.limit = &protocol.UsageLimit{}
			if reset := claudeLimitReset.FindStringSubmatch(text); reset != nil {
				if seconds, err := strconv.ParseInt(reset[1], 10, 64); err == nil {
					content.limit.ResetsAt = time.Unix(seconds, 0)
				}
			}
		}
	}
}

func (record claudeRecord) text() string {
	var text string
	if json.Unmarshal(record.Message.Content, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	json.Unmarshal(record.Message.Content, &blocks)
	var said []string
	for _, block := range blocks {
		if block.Type == "text" {
			said = append(said, block.Text)
		}
	}
	return strings.Join(said, "\n")
}
