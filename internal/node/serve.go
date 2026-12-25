package node

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/enrollment"
)

const (
	maintenanceInterval = 5 * time.Second
	lifetimeWhenUnused  = 10 * time.Minute

	// JoinVariable holds a cloud credential or a reusable code. A machine that is new each time joins with it by itself.
	// The agent can read it, unlike SetupSecret.
	JoinVariable = "ASE_JOIN"
)

func Serve(directory string) error {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(directory, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return nil
	}
	device, err := os.Hostname()
	if err != nil {
		return err
	}
	node, err := newJoiningNode(device, directory, os.Getenv(JoinVariable))
	if err != nil {
		return err
	}
	socket := client.SocketPath(directory)
	if err := os.Remove(socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	peers, err := node.servePeers(directory)
	if err != nil {
		return err
	}
	defer node.network.Stop()
	defer peers.Close()
	started := client.ExecutableTime()
	server := &http.Server{}
	server.Handler = node.makeWayForNewer(started, func() { server.Close() }, node.LocalHandler())
	go node.maintainUntilUnneeded(server, started)
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func newJoiningNode(device, directory, code string) (*Node, error) {
	enrolling := enrollment.IsCredential(code)
	var problem error
	if enrolling {
		problem = enrollAtStart(directory, code)
	}
	node, err := New(device, directory)
	if err != nil {
		return nil, err
	}
	if problem != nil {
		// Sessions on this machine can still message each other.
		node.problem = "Not enrolled with " + JoinVariable + ": " + problem.Error()
	}
	if node.ticket == nil && !enrolling {
		node.standingCode = code
	}
	return node, nil
}

func (node *Node) makeWayForNewer(started time.Time, stop func(), local http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		built, err := time.Parse(time.RFC3339Nano, request.Header.Get(client.BuiltHeader))
		if err == nil && built.After(started) {
			writer.WriteHeader(http.StatusUpgradeRequired)
			http.NewResponseController(writer).Flush()
			go stop()
			return
		}
		node.lastRequest.Store(time.Now().UnixNano())
		local.ServeHTTP(writer, request)
	})
}

func (node *Node) maintainUntilUnneeded(server *http.Server, started time.Time) {
	lastUsed := time.Now()
	for ; ; node.passOnFor(maintenanceInterval) {
		node.keepConnected()
		sessions, _ := node.maintain(context.Background())
		if requested := time.Unix(0, node.lastRequest.Load()); requested.After(lastUsed) {
			lastUsed = requested
		}
		if sessions > 0 || node.waitsForDevice() || node.acceptsNewDevices() {
			lastUsed = time.Now()
		}
		// A new version was installed. The next client starts it, and waiting hooks connect again.
		replaced := !client.ExecutableTime().Equal(started)
		if replaced || time.Since(lastUsed) > lifetimeWhenUnused {
			server.Close()
			return
		}
	}
}
