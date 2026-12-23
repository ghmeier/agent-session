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
	handle(mux, "end", func(_ context.Context, request protocol.EndRequest) (nothing, error) {
		return nothing{}, node.end(request.Session)
	})
	handle(mux, "sessions", func(ctx context.Context, _ nothing) ([]protocol.Session, error) {
		return node.sessions(ctx), nil
	})
	handle(mux, "receive", func(ctx context.Context, request protocol.ReceiveRequest) ([]protocol.Message, error) {
		return node.receive(ctx, request.Session, request.Wait)
	})
	handle(mux, "inbox", func(_ context.Context, request protocol.InboxRequest) ([]protocol.Message, error) {
		return node.inbox(request.Mailbox), nil
	})
	handle(mux, "send", node.send)
	handle(mux, "reply", func(ctx context.Context, reply protocol.ReplyRequest) (nothing, error) {
		return nothing{}, node.reply(ctx, reply)
	})
	return mux
}

func (node *Node) PeerHandler(device string) http.Handler {
	mux := http.NewServeMux()
	handle(mux, "sessions", func(context.Context, nothing) ([]protocol.Session, error) {
		return node.ownSessions(), nil
	})
	handle(mux, "send", func(_ context.Context, message protocol.Message) (protocol.SendResult, error) {
		message.From.Device = device
		return protocol.SendResult{}, node.accept(message)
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
