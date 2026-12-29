package transcript

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/ghmeier/agent-session/internal/protocol"
)

type codexRate struct {
	UsedPercent float64 `json:"used_percent"`
	ResetsAt    int64   `json:"resets_at"`
}

type codexRecord struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Payload   struct {
		Type       string `json:"type"`
		Role       string `json:"role"`
		RateLimits *struct {
			Primary   *codexRate `json:"primary"`
			Secondary *codexRate `json:"secondary"`
			Reached   string     `json:"rate_limit_reached_type"`
		} `json:"rate_limits"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	} `json:"payload"`
}

func recordCodex(line []byte, content *content) {
	var record codexRecord
	if json.Unmarshal(line, &record) != nil {
		return
	}
	payload := record.Payload
	switch record.Type + " " + payload.Type {
	case "event_msg token_count":
		if rates := payload.RateLimits; rates != nil {
			content.rates = []*codexRate{rates.Primary, rates.Secondary}
			if rates.Reached != "" || content.limit != nil {
				content.limit = &protocol.UsageLimit{ResetsAt: resetOf(content.rates)}
			}
		}
	case "event_msg error", "event_msg turn_failed", "event_msg turn.failed":
		if text := strings.ToLower(string(line)); strings.Contains(text, "usage_limit_reached") || strings.Contains(text, "usage limit") {
			content.limit = &protocol.UsageLimit{ResetsAt: resetOf(content.rates)}
		}
	case "event_msg task_started":
		content.limit = nil
	case "response_item message":
		if payload.Role != "user" && payload.Role != "assistant" {
			return
		}
		var said []string
		for _, block := range payload.Content {
			said = append(said, block.Text)
		}
		text := strings.Join(said, "\n")
		// Codex does not record which pull requests a session changed, so those that it mentions count.
		content.worksOn = protocol.MentionsIn(text).After(content.worksOn)
		if payload.Role == "assistant" {
			content.limit = nil
			content.reply(text, record.Timestamp)
		}
	}
}

const nearlyFullPercent = 99

func resetOf(rates []*codexRate) time.Time {
	var full, latest int64
	for _, rate := range rates {
		if rate == nil {
			continue
		}
		latest = max(latest, rate.ResetsAt)
		if rate.UsedPercent >= nearlyFullPercent {
			full = max(full, rate.ResetsAt)
		}
	}
	if full == 0 {
		full = latest
	}
	if full == 0 {
		return time.Time{}
	}
	return time.Unix(full, 0)
}
