package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ghmeier/agent-session/internal/protocol"
)

type Dial func(ctx context.Context) (net.Conn, error)

// BuiltHeader tells a node when the program that calls it was built, so that an older node can make way.
const BuiltHeader = "Ase-Built"

const (
	replacementTries = 20
	replacementDelay = 100 * time.Millisecond
)

type Client struct {
	http  http.Client
	Built time.Time
}

func New(dial Dial) *Client {
	return &Client{http: http.Client{Transport: &http.Transport{
		DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		DisableKeepAlives: true,
	}}}
}

func (client *Client) Register(ctx context.Context, session protocol.Session) error {
	return client.call(ctx, "register", session, nil)
}

func (client *Client) Claim(ctx context.Context, session string, claim protocol.Claim) error {
	return client.call(ctx, "claim", protocol.ClaimRequest{Session: session, Claim: claim}, nil)
}

func (client *Client) End(ctx context.Context, session string) error {
	return client.call(ctx, "end", protocol.EndRequest{Session: session}, nil)
}

func (client *Client) Sessions(ctx context.Context) ([]protocol.Session, error) {
	var sessions []protocol.Session
	return sessions, client.call(ctx, "sessions", struct{}{}, &sessions)
}

func (client *Client) Receive(ctx context.Context, session string, wait bool) ([]protocol.Message, error) {
	var messages []protocol.Message
	return messages, client.call(ctx, "receive", protocol.ReceiveRequest{Session: session, Wait: wait}, &messages)
}

func (client *Client) Inbox(ctx context.Context, mailbox string) ([]protocol.Message, error) {
	var messages []protocol.Message
	return messages, client.call(ctx, "inbox", protocol.InboxRequest{Mailbox: mailbox}, &messages)
}

func (client *Client) Mailboxes(ctx context.Context) ([]string, error) {
	var mailboxes []string
	return mailboxes, client.call(ctx, "mailboxes", protocol.MailboxesRequest{}, &mailboxes)
}

func (client *Client) UntoldMailboxes(ctx context.Context, session string, start bool) ([]string, error) {
	var mailboxes []string
	return mailboxes, client.call(ctx, "mailboxes", protocol.MailboxesRequest{Session: session, Start: start}, &mailboxes)
}

func (client *Client) Send(ctx context.Context, message protocol.Message) (protocol.SendResult, error) {
	var result protocol.SendResult
	return result, client.call(ctx, "send", message, &result)
}

func (client *Client) Reply(ctx context.Context, reply protocol.ReplyRequest) error {
	return client.call(ctx, "reply", reply, nil)
}

func (client *Client) HoldPrompt(ctx context.Context, prompt protocol.Prompt) (*protocol.PromptAnswer, error) {
	var answer *protocol.PromptAnswer
	return answer, client.call(ctx, "hold-prompt", prompt, &answer)
}

func (client *Client) Prompts(ctx context.Context) ([]protocol.Prompt, error) {
	var prompts []protocol.Prompt
	return prompts, client.call(ctx, "prompts", struct{}{}, &prompts)
}

func (client *Client) AnswerPrompt(ctx context.Context, answer protocol.PromptAnswer) error {
	return client.call(ctx, "answer-prompt", answer, nil)
}

func (client *Client) Greet(ctx context.Context, greeting protocol.Greeting) (protocol.DeviceStatus, error) {
	var status protocol.DeviceStatus
	return status, client.call(ctx, "greet", greeting, &status)
}

func (client *Client) Pair(ctx context.Context, request protocol.PairRequest) (protocol.PairAnswer, error) {
	var answer protocol.PairAnswer
	return answer, client.call(ctx, "pair", request, &answer)
}

func (client *Client) Enroll(ctx context.Context, request protocol.CloudRequest) (protocol.PairAnswer, error) {
	var answer protocol.PairAnswer
	return answer, client.call(ctx, "enroll", request, &answer)
}

func (client *Client) CloudInvite(ctx context.Context, name string) (protocol.Invitation, error) {
	var answer protocol.Invitation
	return answer, client.call(ctx, "cloud-invite", protocol.Device{Name: name}, &answer)
}

func (client *Client) RevokeCloud(ctx context.Context, name string) error {
	return client.call(ctx, "cloud-revoke", protocol.Device{Name: name}, nil)
}

func (client *Client) TrustHub(ctx context.Context, name string) error {
	return client.call(ctx, "hub", protocol.Device{Name: name}, nil)
}

func (client *Client) Devices(ctx context.Context) (protocol.DeviceList, error) {
	var list protocol.DeviceList
	return list, client.call(ctx, "devices", struct{}{}, &list)
}

func (client *Client) Invite(ctx context.Context, request protocol.InviteRequest) (protocol.Invitation, error) {
	var invitation protocol.Invitation
	return invitation, client.call(ctx, "invite", request, &invitation)
}

func (client *Client) Revoke(ctx context.Context) error {
	return client.call(ctx, "revoke", struct{}{}, nil)
}

func (client *Client) Join(ctx context.Context, code string) (protocol.Device, error) {
	var device protocol.Device
	return device, client.call(ctx, "join", protocol.Invitation{Code: code}, &device)
}

func (client *Client) RemoveDevice(ctx context.Context, name string) error {
	return client.call(ctx, "remove", protocol.Device{Name: name}, nil)
}

func (client *Client) SetRelay(ctx context.Context, relay string) error {
	return client.call(ctx, "relay", protocol.Route{Relay: relay}, nil)
}

type ConnectionError struct{ Err error }

func (failure ConnectionError) Error() string {
	return "connecting to the node: " + failure.Err.Error()
}
func (failure ConnectionError) Unwrap() error { return failure.Err }

func (client *Client) post(ctx context.Context, name string, content []byte) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://node/"+name, bytes.NewReader(content))
	if err != nil {
		return nil, err
	}
	if !client.Built.IsZero() {
		request.Header.Set(BuiltHeader, client.Built.Format(time.RFC3339Nano))
	}
	return client.http.Do(request)
}

func (client *Client) call(ctx context.Context, name string, body, result any) error {
	content, err := json.Marshal(body)
	if err != nil {
		return err
	}
	response, err := client.post(ctx, name, content)
	for tries := 0; err == nil && response.StatusCode == http.StatusUpgradeRequired && tries < replacementTries; tries++ {
		response.Body.Close()
		time.Sleep(replacementDelay)
		response, err = client.post(ctx, name, content)
	}
	if err != nil {
		var failure *url.Error
		if errors.As(err, &failure) {
			err = failure.Err
		}
		return ConnectionError{Err: err}
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return ConnectionError{Err: err}
	}
	if response.StatusCode != http.StatusOK {
		return errors.New(strings.TrimSpace(string(answer)))
	}
	if result == nil {
		return nil
	}
	if err := json.Unmarshal(answer, result); err != nil {
		return fmt.Errorf("reading the node's answer: %w", err)
	}
	return nil
}
