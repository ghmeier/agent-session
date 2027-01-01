package transcript

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ghmeier/agent-session/internal/protocol"
)

var (
	start = time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	reset = time.Unix(1798600000, 0)
)

type followed struct {
	*testing.T
	reader  Reader
	session protocol.Session
}

func follow(t *testing.T, agent string) *followed {
	return &followed{T: t, session: protocol.Session{ID: "one", Agent: agent, TranscriptFile: filepath.Join(t.TempDir(), "transcript.jsonl")}}
}

func (followed *followed) write(text string) {
	followed.Helper()
	file, err := os.OpenFile(followed.session.TranscriptFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		followed.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(text); err != nil {
		followed.Fatal(err)
	}
}

func (followed *followed) described(now time.Time) protocol.Session {
	sessions := []protocol.Session{followed.session}
	followed.reader.Describe(sessions, now)
	return sessions[0]
}

func TestAUsageLimitLastsUntilItResetsOrTheSessionGoesOn(t *testing.T) {
	tests := map[string]struct {
		agent, limited, goesOn string
		reset                  time.Time
	}{
		"claude with a reset time": {"claude",
			`{"type":"assistant","isApiErrorMessage":true,"message":{"content":[{"type":"text","text":"Claude AI usage limit reached|1798600000"}]}}`,
			`{"type":"assistant","message":{"content":"The usage limit reached opr."}}`, reset},
		"claude without one": {"claude",
			`{"type":"assistant","isApiErrorMessage":true,"message":{"content":[{"type":"text","text":"You've hit your session limit · resets 3pm"}]}}`,
			`{"type":"user","message":{"content":"Go on"}}`, time.Time{}},
		"codex": {"codex",
			`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":100,"resets_at":1798600000},"secondary":{"used_percent":40,"resets_at":1799000000},"rate_limit_reached_type":"primary"}}}`,
			`{"type":"event_msg","payload":{"type":"task_started"}}`, reset},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			followed := follow(t, test.agent)
			followed.write(test.limited + "\n")

			limited, afterReset := followed.described(start), followed.described(reset.Add(time.Second))
			followed.write(test.goesOn + "\n")
			resumed := followed.described(start)

			if limited.UsageLimit == nil || !limited.UsageLimit.ResetsAt.Equal(test.reset) {
				t.Errorf("limit = %+v", limited.UsageLimit)
			}
			if stillLimited := afterReset.UsageLimit != nil; stillLimited != test.reset.IsZero() {
				t.Errorf("limit after the reset time = %+v", afterReset.UsageLimit)
			}
			if resumed.UsageLimit != nil {
				t.Errorf("limit after the session went on = %+v", resumed.UsageLimit)
			}
		})
	}
}

func TestTheLatestReplyIsReadOnceItsLineIsComplete(t *testing.T) {
	const first, second = "Fixed the dates.", "Opened the pull request."
	line := func(text string, at time.Time) string {
		return `{"type":"response_item","timestamp":"` + at.Format(time.RFC3339) + `","payload":{"type":"message","role":"assistant","content":[{"text":"` + text + `"}]}}`
	}
	followed := follow(t, "codex")
	followed.write(strings.Repeat("x", longestFirstRead) + "\n" + line(first, start) + "\n" + line(second, start.Add(time.Minute)))

	before := followed.described(start)
	followed.write("\n")
	after := followed.described(start)

	if before.LastReply == nil || before.LastReply.Text != first {
		t.Errorf("reply before = %+v", before.LastReply)
	}
	if after.LastReply == nil || after.LastReply.Text != second {
		t.Errorf("reply after = %+v", after.LastReply)
	}
}

func TestAClaudeSessionWorksOnThePullRequestsItLinkedLatestFirst(t *testing.T) {
	link := func(number string) string {
		return `{"type":"pr-link","prUrl":"https://github.com/acme/storefront/pull/` + number + `"}` + "\n"
	}
	followed := follow(t, "claude")
	followed.write(link("7") + link("9") + link("7") +
		`{"type":"assistant","message":{"content":"Like https://github.com/acme/storefront/pull/3"}}` + "\n")

	session := followed.described(start)

	expected := []protocol.PullRequest{{Repository: "acme/storefront", Number: 7}, {Repository: "acme/storefront", Number: 9}}
	if !reflect.DeepEqual(session.WorksOn, expected) {
		t.Fatalf("works on = %+v", session.WorksOn)
	}
}

func TestPiReply(t *testing.T) {
	f := follow(t, "pi")
	f.write(`{"type":"message","timestamp":"2026-12-29T09:00:00Z","message":{"role":"assistant","stopReason":"stop","content":[{"type":"thinking","thinking":"private"},{"type":"text","text":"done"}]}}
`)
	if reply := f.described(start).LastReply; reply == nil || reply.Text != "done" {
		t.Fatal(reply)
	}
}
