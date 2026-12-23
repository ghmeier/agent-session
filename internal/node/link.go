package node

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ghmeier/agent-session/internal/protocol"
)

const (
	linkProgram      = "ase-link"
	linkStartLimit   = 10 * time.Second
	introductionTime = 5 * time.Second
	lineLimit        = 4096
	acceptPause      = 100 * time.Millisecond
)

type link struct {
	directory string

	mutex   sync.Mutex
	id      string
	relay   string
	stdin   io.Closer
	stopped chan struct{}
}

func (link *link) Start(relay string) (string, error) {
	link.mutex.Lock()
	defer link.mutex.Unlock()
	if link.running() {
		if link.relay == relay {
			return link.id, nil
		}
		link.stop()
	}
	program, err := findLinkProgram()
	if err != nil {
		return "", err
	}
	command := exec.Command(program, link.directory)
	log, err := os.OpenFile(filepath.Join(link.directory, "link.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer log.Close()
	command.Stderr = log
	stdin, err := command.StdinPipe()
	if err != nil {
		return "", err
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := command.Start(); err != nil {
		return "", err
	}
	io.WriteString(stdin, relay+"\n")
	timer := time.AfterFunc(linkStartLimit, func() { command.Process.Kill() })
	id, readError := bufio.NewReader(stdout).ReadString('\n')
	timer.Stop()
	stopped := make(chan struct{})
	go func() {
		command.Wait()
		close(stopped)
	}()
	if readError != nil {
		stdin.Close()
		return "", fmt.Errorf("%s did not start; %s says why", linkProgram, log.Name())
	}
	link.id, link.relay, link.stdin, link.stopped = strings.TrimSpace(id), relay, stdin, stopped
	return link.id, nil
}

func (link *link) running() bool {
	if link.stopped == nil {
		return false
	}
	select {
	case <-link.stopped:
		return false
	default:
		return true
	}
}

func (link *link) Stop() {
	link.mutex.Lock()
	defer link.mutex.Unlock()
	if link.running() {
		link.stop()
	}
}

func (link *link) stop() {
	link.stdin.Close()
	<-link.stopped
}

func (link *link) Addresses() []string {
	connection, err := net.Dial("unix", filepath.Join(link.directory, "link.socket"))
	if err != nil {
		return nil
	}
	defer connection.Close()
	connection.SetDeadline(time.Now().Add(introductionTime))
	answer, err := introduce(connection, "addresses")
	if err != nil {
		return nil
	}
	return strings.Fields(answer)
}

func (link *link) Dial(ctx context.Context, device string, route protocol.Route) (net.Conn, error) {
	var dialer net.Dialer
	connection, err := dialer.DialContext(ctx, "unix", filepath.Join(link.directory, "link.socket"))
	if err != nil {
		return nil, err
	}
	cancelled := context.AfterFunc(ctx, func() { connection.Close() })
	answer, err := introduce(connection, strings.Join(append([]string{device, cmp.Or(route.Relay, "-")}, route.Addresses...), " "))
	if !cancelled() && err == nil {
		err = ctx.Err()
	}
	if err == nil && answer != "ok" {
		err = errors.New(answer)
	}
	if err != nil {
		connection.Close()
		return nil, err
	}
	return connection, nil
}

func introduce(connection net.Conn, line string) (answer string, err error) {
	if _, err := io.WriteString(connection, line+"\n"); err != nil {
		return "", err
	}
	return readLine(connection)
}

func readLine(connection net.Conn) (string, error) {
	var line []byte
	for next := make([]byte, 1); len(line) < lineLimit; {
		if _, err := io.ReadFull(connection, next); err != nil {
			return "", err
		}
		if next[0] == '\n' {
			return string(line), nil
		}
		line = append(line, next[0])
	}
	return "", errors.New("the line is too long")
}

func findLinkProgram() (string, error) {
	if own, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(own); err == nil {
			own = resolved
		}
		beside := filepath.Join(filepath.Dir(own), linkProgram)
		if _, err := os.Stat(beside); err == nil {
			return beside, nil
		}
	}
	found, err := exec.LookPath(linkProgram)
	if err != nil {
		return "", fmt.Errorf("connecting devices needs %s, which is not installed; the Homebrew package and the release downloads include it", linkProgram)
	}
	return found, nil
}

type deviceKey struct{}

type deviceConnection struct {
	net.Conn
	device string
}

type deviceListener struct {
	net.Listener
	connections chan net.Conn
	closed      chan struct{}
	paired      func(device string) bool
}

func (node *Node) servePeers(directory string) (*http.Server, error) {
	path := filepath.Join(directory, "peer.socket")
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	server := &http.Server{
		ReadHeaderTimeout: introductionTime,
		ReadTimeout:       introductionTime,
		ConnContext: func(ctx context.Context, connection net.Conn) context.Context {
			return context.WithValue(ctx, deviceKey{}, connection.(deviceConnection).device)
		},
		Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			node.PeerHandler(request.Context().Value(deviceKey{}).(string)).ServeHTTP(writer, request)
		}),
	}
	introduced := &deviceListener{Listener: listener, connections: make(chan net.Conn), closed: make(chan struct{}), paired: func(device string) bool {
		_, paired := node.nameOf(device)
		return paired
	}}
	go introduced.accept()
	go server.Serve(introduced)
	return server, nil
}

func (listener *deviceListener) accept() {
	defer close(listener.closed)
	for {
		connection, err := listener.Listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(acceptPause)
			continue
		}
		go func() {
			connection.SetReadDeadline(time.Now().Add(introductionTime))
			device, err := readLine(connection)
			if err == nil {
				standing := "stranger\n"
				if listener.paired(device) {
					standing = "paired\n"
				}
				_, err = io.WriteString(connection, standing)
			}
			if err != nil {
				connection.Close()
				return
			}
			connection.SetReadDeadline(time.Time{})
			select {
			case listener.connections <- deviceConnection{Conn: connection, device: device}:
			case <-listener.closed:
				connection.Close()
			}
		}()
	}
}

func (listener *deviceListener) Accept() (net.Conn, error) {
	select {
	case connection := <-listener.connections:
		return connection, nil
	case <-listener.closed:
		return nil, net.ErrClosed
	}
}
