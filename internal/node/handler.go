package node

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/ghmeier/agent-session/internal/protocol"
)

type nothing struct{}

func (node *Node) LocalHandler() http.Handler {
	mux := http.NewServeMux()
	handle(mux, "register", func(_ context.Context, session protocol.Session) (nothing, error) {
		return nothing{}, node.register(session)
	})
	handle(mux, "claim", func(_ context.Context, request protocol.ClaimRequest) (nothing, error) {
		return nothing{}, node.claim(request)
	})
	handle(mux, "end", func(_ context.Context, request protocol.EndRequest) (nothing, error) {
		return nothing{}, node.end(request.Session)
	})
	handle(mux, "sessions", func(context.Context, nothing) ([]protocol.Session, error) {
		sessions := described(node.sessions())
		node.transcripts.Describe(sessions, node.now())
		return sessions, nil
	})
	handle(mux, "receive", func(ctx context.Context, request protocol.ReceiveRequest) ([]protocol.Message, error) {
		return node.receive(ctx, request.Session, request.Wait)
	})
	handle(mux, "inbox", func(_ context.Context, request protocol.InboxRequest) ([]protocol.Message, error) {
		return node.inbox(request.Mailbox), nil
	})
	handle(mux, "mailboxes", func(_ context.Context, request protocol.MailboxesRequest) ([]string, error) {
		return node.mailboxes(request), nil
	})
	handle(mux, "devices", func(context.Context, nothing) (protocol.DeviceList, error) { return node.listDevices(), nil })
	handle(mux, "hub", func(_ context.Context, d protocol.Device) (nothing, error) { return nothing{}, node.trustHub(d.Name) })
	handle(mux, "cloud-invite", func(_ context.Context, d protocol.Device) (protocol.Invitation, error) {
		return node.cloudInvite(d.Name)
	})
	handle(mux, "cloud-revoke", func(_ context.Context, d protocol.Device) (nothing, error) {
		return nothing{}, node.revokeCloud(d.Name)
	})
	handle(mux, "invite", func(_ context.Context, request protocol.InviteRequest) (protocol.Invitation, error) {
		if request.Reusable {
			return node.inviteReusably()
		}
		return node.invite()
	})
	handle(mux, "revoke", func(context.Context, nothing) (nothing, error) { return nothing{}, node.revoke() })
	handle(mux, "join", func(ctx context.Context, invitation protocol.Invitation) (protocol.Device, error) {
		return node.join(ctx, invitation.Code)
	})
	handle(mux, "remove", func(_ context.Context, device protocol.Device) (nothing, error) {
		return nothing{}, node.removeDevice(device.Name)
	})
	handle(mux, "relay", func(_ context.Context, route protocol.Route) (nothing, error) {
		return nothing{}, node.setRelay(route.Relay)
	})
	handle(mux, "hold-prompt", node.holdPrompt)
	handle(mux, "prompts", func(context.Context, nothing) ([]protocol.Prompt, error) { return node.openPrompts(), nil })
	handle(mux, "answer-prompt", func(_ context.Context, answer protocol.PromptAnswer) (nothing, error) {
		return nothing{}, node.answerPrompt(answer)
	})
	handle(mux, "send", node.send)
	handle(mux, "reply", func(ctx context.Context, reply protocol.ReplyRequest) (nothing, error) {
		return nothing{}, node.reply(ctx, reply)
	})
	return mux
}

func (node *Node) PeerHandler(id string) http.Handler {
	mux := http.NewServeMux()
	handle(mux, "enroll", func(_ context.Context, r protocol.CloudRequest) (protocol.PairAnswer, error) {
		return node.enroll(id, r)
	})
	handle(mux, "pair", func(_ context.Context, request protocol.PairRequest) (protocol.PairAnswer, error) {
		return node.pair(id, request)
	})
	handle(mux, "greet", func(_ context.Context, greeting protocol.Greeting) (protocol.DeviceStatus, error) {
		return node.greeted(id, greeting)
	})
	handle(mux, "send", func(_ context.Context, message protocol.Message) (protocol.SendResult, error) {
		return protocol.SendResult{}, node.acceptFromDevice(id, message)
	})
	return mux
}

func handle[Request, Answer any](mux *http.ServeMux, name string, answer func(context.Context, Request) (Answer, error)) {
	mux.HandleFunc("POST /"+name, func(writer http.ResponseWriter, request *http.Request) {
		var body Request
		if err := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 1<<20)).Decode(&body); err != nil {
			http.Error(writer, "reading the request: "+err.Error(), http.StatusBadRequest)
			return
		}
		result, err := answer(request.Context(), body)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		json.NewEncoder(writer).Encode(result)
	})
}
