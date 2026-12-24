package protocol

import "time"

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

// UserWords holds what the user typed into a session, taken from the agent's hook and not from the agent.
type UserWords struct {
	Text  string    `json:"text"`
	At    time.Time `json:"at"`
	After string    `json:"after,omitempty"`
}

type Session struct {
	ID          string    `json:"id"`
	Device      string    `json:"device"`
	DeviceID    string    `json:"device_id,omitempty"`
	Through     string    `json:"through,omitempty"`
	Agent       string    `json:"agent"`
	Directory   string    `json:"directory"`
	Repository  string    `json:"repository"`
	Branch      string    `json:"branch"`
	Status      Status    `json:"status"`
	LastActive  time.Time `json:"last_active"`
	LastReply   *Reply    `json:"last_reply,omitempty"`
	ProcessID   int       `json:"process_id,omitempty"`
	ProcessName string    `json:"process_name,omitempty"`

	LastAnswer string     `json:"last_answer,omitempty"`
	UserWords  *UserWords `json:"user_words,omitempty"`
	Mentions
}

type Sender struct {
	Session     string `json:"session,omitempty"`
	Mailbox     string `json:"mailbox,omitempty"`
	Device      string `json:"device,omitempty"`
	DeviceID    string `json:"device_id,omitempty"`
	Through     string `json:"through,omitempty"`
	ThroughID   string `json:"through_id,omitempty"`
	Description string `json:"description"`
}

type Message struct {
	ID         string `json:"id"`
	Target     string `json:"target"`
	DeviceID   string `json:"device_id,omitempty"`
	ThroughID  string `json:"through_id,omitempty"`
	Repository string `json:"repository,omitempty"`
	From       Sender `json:"from"`
	InReplyTo  string `json:"in_reply_to,omitempty"`
	Text       string `json:"text"`

	UserWords *UserWords `json:"user_words,omitempty"`
	SentAt    time.Time  `json:"sent_at"`
}

type InboxRequest struct {
	Mailbox string `json:"mailbox"`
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

	UserWords *UserWords `json:"user_words,omitempty"`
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
	Route
	Sessions  []Session `json:"sessions"`
	Mailboxes []string  `json:"mailboxes,omitempty"`

	AcceptsPassedOn bool           `json:"accepts_passed_on,omitempty"`
	Shared          []SharedDevice `json:"shared,omitempty"`
}

type SharedDevice struct {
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

type Device struct {
	Name      string `json:"name"`
	Reachable bool   `json:"reachable"`
	Temporary bool   `json:"temporary,omitempty"`
	Reusable  bool   `json:"reusable,omitempty"`
	Through   string `json:"through,omitempty"`
}

type DeviceList struct {
	Name    string   `json:"name"`
	Relay   string   `json:"relay,omitempty"`
	Devices []Device `json:"devices"`
}
