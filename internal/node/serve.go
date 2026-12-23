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
	node, err := New(device, directory, nil)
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
	server := &http.Server{Handler: node.LocalHandler()}
	go node.maintainUntilUnneeded(server)
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (node *Node) maintainUntilUnneeded(server *http.Server) {
	started, lastUsed := executableTime(), time.Now()
	for range time.Tick(maintenanceInterval) {
		sessions, _ := node.maintain(context.Background())
		if sessions > 0 {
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
