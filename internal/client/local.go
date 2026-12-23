package client

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

func StateDirectory() (string, error) {
	if directory := os.Getenv("AGENT_SESSION_HOME"); directory != "" {
		return filepath.Abs(directory)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state", "agent-session"), nil
}

func SocketPath(directory string) string { return filepath.Join(directory, "socket") }

func Local(directory string) *Client {
	client := New(func(ctx context.Context) (net.Conn, error) {
		var dialer net.Dialer
		connection, err := dialer.DialContext(ctx, "unix", SocketPath(directory))
		if err == nil {
			return connection, nil
		}
		for attempt := range 100 {
			// A node that is still stopping holds the lock, and one started meanwhile gives up.
			if attempt%10 == 0 {
				if err := startNode(); err != nil {
					return nil, err
				}
			}
			if connection, err = dialer.DialContext(ctx, "unix", SocketPath(directory)); err == nil {
				return connection, nil
			}
			time.Sleep(30 * time.Millisecond)
		}
		return nil, err
	})
	client.Built = ExecutableTime()
	return client
}

func ExecutableTime() time.Time {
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

func startNode() error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	command := exec.Command(executable, "node")
	command.Dir = "/"
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}
