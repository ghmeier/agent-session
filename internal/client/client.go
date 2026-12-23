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
	"strings"

	"github.com/ghmeier/agent-session/internal/protocol"
)

type Dial func(ctx context.Context) (net.Conn, error)

type Client struct {
	http http.Client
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

func (client *Client) Send(ctx context.Context, message protocol.Message) (protocol.SendResult, error) {
	var result protocol.SendResult
	return result, client.call(ctx, "send", message, &result)
}

func (client *Client) Reply(ctx context.Context, reply protocol.ReplyRequest) error {
	return client.call(ctx, "reply", reply, nil)
}

type ConnectionError struct{ Err error }

func (failure ConnectionError) Error() string {
	return "connecting to the node: " + failure.Err.Error()
}
func (failure ConnectionError) Unwrap() error { return failure.Err }

func (client *Client) call(ctx context.Context, name string, body, result any) error {
	content, err := json.Marshal(body)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://node/"+name, bytes.NewReader(content))
	if err != nil {
		return err
	}
	response, err := client.http.Do(request)
	if err != nil {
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
