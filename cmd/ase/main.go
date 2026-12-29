package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/hook"
	nodeserver "github.com/ghmeier/agent-session/internal/node"
	"github.com/ghmeier/agent-session/internal/protocol"
	"github.com/ghmeier/agent-session/internal/setup"
)

var version string

type program struct {
	node   *client.Client
	input  io.Reader
	output io.Writer
}

func main() {
	code, err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "ase:", err)
	}
	os.Exit(code)
}

func run(arguments []string) (int, error) {
	// No subprocess, including setup plugins and the background node, should
	// inherit the per-environment signing credential.
	credential, supplied := os.LookupEnv(nodeserver.SetupSecret)
	os.Unsetenv(nodeserver.SetupSecret)
	if len(arguments) == 0 || isHelp(arguments[0]) || len(arguments) == 1 && arguments[0] == "help" {
		fmt.Print(usage)
		return 0, nil
	}
	if arguments[0] == "--version" || arguments[0] == "version" {
		fmt.Println(currentVersion())
		return 0, nil
	}
	command, rest := arguments[0], arguments[1:]
	if command == "help" || asksForHelp(rest) {
		if command == "help" {
			command = rest[0]
		}
		text, err := helpFor(command)
		if err != nil {
			return 1, err
		}
		fmt.Print(text)
		return 0, nil
	}
	if command == "setup" {
		if supplied {
			return 1, errors.New("run ase device bootstrap in trusted setup and unset " + nodeserver.SetupSecret + " before ase setup")
		}
		return runSetup(rest)
	}
	directory, err := client.StateDirectory()
	if err != nil {
		return 1, err
	}
	if command == "device" && len(rest) > 0 && rest[0] == "bootstrap" {
		if len(rest) != 1 {
			return 1, misused("device", "bootstrap takes no arguments. Supply the setup credential through "+nodeserver.SetupSecret)
		}
		if err := nodeserver.Bootstrap(directory, credential); err != nil {
			return 1, err
		}
		fmt.Println("Prepared a new cloud identity. Unset " + nodeserver.SetupSecret + " before starting the agent.")
		return 0, nil
	}
	ctx := context.Background()
	ase := program{node: client.Local(directory), input: os.Stdin, output: os.Stdout}
	switch command {
	case "hook":
		return runHook(ctx, ase.node, rest)
	case "node":
		err = nodeserver.Serve(directory)
	default:
		err = ase.run(ctx, command, rest)
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}

func (ase program) run(ctx context.Context, command string, arguments []string) error {
	switch command {
	case "who":
		return ase.who(ctx, arguments)
	case "list":
		return ase.who(ctx, append([]string{"--json"}, arguments...))
	case "send":
		return ase.send(ctx, arguments)
	case "inbox":
		return ase.inbox(ctx, arguments)
	case "reply":
		if len(arguments) > 0 {
			arguments = append([]string{protocol.MessageAddress + arguments[0]}, arguments[1:]...)
		}
		return ase.send(ctx, arguments)
	case "device":
		return ase.device(ctx, arguments)
	}
	return unknownCommand(command)
}

func runSetup(arguments []string) (int, error) {
	options, err := optionsOf("setup", arguments, "--yes", "--check")
	if err != nil {
		return 1, err
	}
	if options["--yes"] && options["--check"] {
		return 1, misused("setup", "--check changes nothing, so it does not go with --yes")
	}
	preparation := setup.Setup{
		CheckOnly: options["--check"], AgreeToAll: options["--yes"], Interactive: isTerminal(os.Stdin) && isTerminal(os.Stdout),
		Version: currentVersion(), Input: os.Stdin, Output: os.Stdout,
	}
	complete, err := preparation.Run(context.Background())
	if err != nil || !complete {
		return 1, err
	}
	return 0, nil
}

func isTerminal(file *os.File) bool {
	found, err := file.Stat()
	return err == nil && found.Mode()&os.ModeCharDevice != 0
}

func currentVersion() string {
	if version != "" {
		return version
	}
	if build, found := debug.ReadBuildInfo(); found {
		return build.Main.Version
	}
	return "unknown"
}

func runHook(ctx context.Context, node *client.Client, arguments []string) (int, error) {
	if len(arguments) == 0 || !slices.Contains([]string{"claude", "codex"}, arguments[0]) {
		return 1, errors.New("hook needs the agent, claude or codex")
	}
	runner := hook.Runner{Client: node, Agent: arguments[0], Input: os.Stdin, Output: os.Stdout, Errors: os.Stderr}
	runner.InTerminal = runner.Agent == "claude" && os.Getenv("CLAUDE_CODE_ENTRYPOINT") == "cli"
	runner.StartedByProgram = runner.Agent == "claude" && strings.HasPrefix(os.Getenv("CLAUDE_CODE_ENTRYPOINT"), "sdk-")
	if slices.Contains(arguments, "--wait") {
		return runner.Wait(untilParentEnds(ctx))
	}
	if err := runner.Run(untilParentEnds(ctx)); err != nil {
		return 1, err
	}
	return 0, nil
}

func untilParentEnds(ctx context.Context) context.Context {
	ctx, cancel := context.WithCancel(ctx)
	parent := os.Getppid()
	go func() {
		for os.Getppid() == parent {
			time.Sleep(time.Second)
		}
		cancel()
	}()
	return ctx
}
