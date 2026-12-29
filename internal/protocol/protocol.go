package protocol

import (
	"time"

	"github.com/ghmeier/agent-session/internal/enrollment"
)

type Status string

const (
	StatusIdle    Status = "idle"
	StatusBusy    Status = "busy"
	StatusBlocked Status = "blocked"
)

type Reply struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

type UsageLimit struct {
	ResetsAt time.Time `json:"resets_at,omitzero"`
}

type Claim struct {
	Repository string `json:"repository"`
	Branch     string `json:"branch"`
}

type ClaimRequest struct {
	Session string `json:"session"`
	Claim
}

type Session struct {
	ID             string        `json:"id"`
	Name           string        `json:"name,omitempty"`
	Device         string        `json:"device"`
	DeviceID       string        `json:"device_id,omitempty"`
	Through        string        `json:"through,omitempty"`
	Agent          string        `json:"agent"`
	Directory      string        `json:"directory"`
	Repository     string        `json:"repository"`
	Branch         string        `json:"branch"`
	Status         Status        `json:"status"`
	WaitingFor     string        `json:"waiting_for,omitempty"`
	LastActive     time.Time     `json:"last_active"`
	LastReply      *Reply        `json:"last_reply,omitempty"`
	ProcessID      int           `json:"process_id,omitempty"`
	ProcessName    string        `json:"process_name,omitempty"`
	Questions      []Question    `json:"questions,omitempty"`
	SessionFile    string        `json:"session_file,omitempty"`
	TranscriptFile string        `json:"transcript_file,omitempty"`
	UsageLimit     *UsageLimit   `json:"usage_limit,omitempty"`
	WorksOn        []PullRequest `json:"works_on,omitempty"`
	Claims         []Claim       `json:"claimed_branches,omitempty"`
	Mentions
}

// Membership comes from the admitting hub and follows the origin across one hop.
type Membership struct {
	Enrollment string    `json:"enrollment,omitempty"`
	Expires    time.Time `json:"expires,omitzero"`
}

type Sender struct {
	Membership
	Session     string `json:"session,omitempty"`
	Mailbox     string `json:"mailbox,omitempty"`
	Device      string `json:"device,omitempty"`
	DeviceID    string `json:"device_id,omitempty"`
	Through     string `json:"through,omitempty"`
	ThroughID   string `json:"through_id,omitempty"`
	Description string `json:"description"`
}

type Message struct {
	// Destination is local queue metadata. It is cleared before transmission.
	Destination Membership `json:"destination_membership,omitzero"`
	ID          string     `json:"id"`
	Target      string     `json:"target"`
	DeviceID    string     `json:"device_id,omitempty"`
	ThroughID   string     `json:"through_id,omitempty"`
	Repository  string     `json:"repository,omitempty"`
	From        Sender     `json:"from"`
	InReplyTo   string     `json:"in_reply_to,omitempty"`
	Text        string     `json:"text"`
	SentAt      time.Time  `json:"sent_at"`
}

type InboxRequest struct {
	Mailbox string `json:"mailbox"`
}

type MailboxesRequest struct {
	Session string `json:"session,omitempty"`
	Start   bool   `json:"start,omitempty"`
}

type EndRequest struct {
	Session string `json:"session"`
}

type ReceiveRequest struct {
	Session string `json:"session"`
	Wait    bool   `json:"wait"`
}

type ReplyRequest struct {
	Message string `json:"message"`
	From    Sender `json:"from"`
	Text    string `json:"text"`
}

type SendResult struct {
	Recipient *Session `json:"recipient,omitempty"`
}

type Route struct {
	Relay     string   `json:"relay,omitempty"`
	Addresses []string `json:"addresses,omitempty"`
}

type Greeting struct {
	Route
}

type DeviceStatus struct {
	Grants []enrollment.Grant `json:"grants,omitempty"`
	Route
	Sessions  []Session `json:"sessions"`
	Mailboxes []string  `json:"mailboxes,omitempty"`

	AcceptsPassedOn bool           `json:"accepts_passed_on,omitempty"`
	Shared          []SharedDevice `json:"shared,omitempty"`
}

type SharedDevice struct {
	Membership
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Sessions  []Session `json:"sessions"`
	Mailboxes []string  `json:"mailboxes,omitempty"`
}

type PairRequest struct {
	Secret string `json:"secret"`
	Name   string `json:"name"`
	Route
}

type PairAnswer struct {
	Name     string `json:"name"`
	Reusable bool   `json:"reusable,omitempty"`
}

type InviteRequest struct {
	Reusable bool `json:"reusable,omitempty"`
}

type Invitation struct {
	Code string `json:"code"`
}

type CloudRequest struct {
	Proof enrollment.Proof `json:"proof"`
	Route
}

type Event struct {
	At          time.Time `json:"at"`
	Action      string    `json:"action"`
	Environment string    `json:"environment"`
	Device      string    `json:"device,omitempty"`
}

type Device struct {
	Hub         bool      `json:"hub,omitempty"`
	Environment string    `json:"environment,omitempty"`
	Expires     time.Time `json:"expires,omitzero"`
	Name        string    `json:"name"`
	Reachable   bool      `json:"reachable"`
	Temporary   bool      `json:"temporary,omitempty"`
	Reusable    bool      `json:"reusable,omitempty"`
	Through     string    `json:"through,omitempty"`
}

type DeviceList struct {
	Environments []string `json:"environments,omitempty"`
	Problem      string   `json:"problem,omitempty"`
	Events       []Event  `json:"events,omitempty"`
	Name         string   `json:"name"`
	Relay        string   `json:"relay,omitempty"`
	Devices      []Device `json:"devices"`
}
