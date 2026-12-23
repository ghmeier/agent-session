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
)

const (
	maintenanceInterval = 5 * time.Second
	lifetimeWhenUnused  = 10 * time.Minute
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
	node, err := New(device, directory)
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
	local := node.LocalHandler()
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		node.lastRequest.Store(time.Now().UnixNano())
		local.ServeHTTP(writer, request)
	})}
	go node.maintainUntilUnneeded(server)
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (node *Node) maintainUntilUnneeded(server *http.Server) {
	started, lastUsed := executableTime(), time.Now()
	for range time.Tick(maintenanceInterval) {
		node.keepConnected()
		sessions, _ := node.maintain(context.Background())
		if requested := time.Unix(0, node.lastRequest.Load()); requested.After(lastUsed) {
			lastUsed = requested
		}
		if sessions > 0 || node.waitsForDevice() {
			lastUsed = time.Now()
		}
		// A new version was installed. The next client starts it, and waiting hooks connect again.
		replaced := !executableTime().Equal(started)
		if replaced || time.Since(lastUsed) > lifetimeWhenUnused {
			server.Close()
			return
		}
	}
}

func executableTime() time.Time {
	path, err := os.Executable()
	if err != nil {
		return time.Time{}
	}
	found, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return found.ModTime()
}
