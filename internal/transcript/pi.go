package transcript

import (
	"encoding/json"
	"strings"
	"time"
)

func recordPi(line []byte, content *content) {
	var entry struct {
		Type      string
		Timestamp time.Time
		Message   struct {
			Role, StopReason string
			Content          []struct{ Type, Text string }
		}
	}
	if json.Unmarshal(line, &entry) != nil || entry.Type != "message" || entry.Message.Role != "assistant" || entry.Message.StopReason != "stop" {
		return
	}
	var text []string
	for _, block := range entry.Message.Content {
		if block.Type == "text" {
			text = append(text, block.Text)
		}
	}
	content.reply(strings.Join(text, "\n"), entry.Timestamp)
}
