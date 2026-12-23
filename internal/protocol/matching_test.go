package protocol

import (
	"testing"
	"time"
)

func TestRecipientPrefersTheIDThenTheSendersRepositoryThenTheLatest(t *testing.T) {
	noon := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	sessions := []Session{
		{ID: "sender", Branch: "issue-12", Repository: "acme/storefront", LastActive: noon.Add(time.Hour)},
		{ID: "older", Branch: "issue-12-dates", Repository: "acme/storefront", LastActive: noon.Add(-time.Hour)},
		{ID: "newer", Branch: "fix/ISSUE-12-forms", Repository: "acme/storefront", LastActive: noon},
		{ID: "elsewhere", Branch: "issue-12", Repository: "acme/billing", LastActive: noon.Add(time.Minute)},
	}
	tests := []struct{ target, repository, recipient string }{
		{"older", "acme/storefront", "older"},
		{"issue-12", "acme/storefront", "newer"},
		{"issue-12", "acme/other", "elsewhere"},
		{"issue-1", "acme/storefront", ""},
	}
	for _, test := range tests {
		t.Run(test.target+" from "+test.repository, func(t *testing.T) {
			message := Message{Target: test.target, Repository: test.repository, From: Sender{Session: "sender"}}

			recipient, _ := message.Recipient(sessions)

			if recipient.ID != test.recipient {
				t.Fatalf("recipient = %q, want %q", recipient.ID, test.recipient)
			}
		})
	}
}
