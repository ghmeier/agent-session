package setup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	repository     = "ghmeier/agent-session"
	installTimeout = 3 * time.Minute
	versionTimeout = 5 * time.Second
)

type Setup struct {
	CheckOnly   bool
	AgreeToAll  bool
	Interactive bool
	Version     string
	Input       io.Reader
	Output      io.Writer

	answers    *bufio.Reader
	incomplete bool
	installed  bool
}

func (setup *Setup) Run(ctx context.Context) (complete bool, err error) {
	setup.answers = bufio.NewReader(setup.Input)
	var nextSteps []string
	found := 0
	for _, agent := range agents {
		if _, err := exec.LookPath(agent.program); err != nil {
			continue
		}
		found++
		fmt.Fprintln(setup.Output, agent.name)
		setup.installed = false
		if err := setup.preparePlugin(ctx, agent); err != nil {
			return false, err
		}
		if err := setup.preparePermission(agent); err != nil {
			return false, err
		}
		if setup.installed {
			nextSteps = append(nextSteps, agent.nextStep)
		}
	}
	if found == 0 {
		return false, errors.New("neither claude nor codex is on your PATH; install one, then run ase setup again")
	}
	fmt.Fprintln(setup.Output, "ase")
	setup.checkPrograms(ctx)
	fmt.Fprintln(setup.Output)
	switch {
	case setup.incomplete && setup.CheckOnly:
		fmt.Fprintln(setup.Output, "Run ase setup to fix what is missing.")
	case setup.incomplete:
		fmt.Fprintln(setup.Output, "Setup is not complete; see the lines marked ✗.")
	case len(nextSteps) == 0:
		fmt.Fprintln(setup.Output, "Everything is set up. ase who lists your sessions.")
	}
	for _, step := range nextSteps {
		fmt.Fprintln(setup.Output, step)
	}
	return !setup.incomplete, nil
}

func (setup *Setup) good(format string, values ...any) { setup.line("✓", format, values...) }
func (setup *Setup) note(format string, values ...any) { setup.line("-", format, values...) }
func (setup *Setup) missing(format string, values ...any) {
	setup.incomplete = true
	setup.line("✗", format, values...)
}

func (setup *Setup) line(mark, format string, values ...any) {
	fmt.Fprintf(setup.Output, "  %s %s\n", mark, fmt.Sprintf(format, values...))
}

func (setup *Setup) preparePlugin(ctx context.Context, agent agent) error {
	state, err := agent.plugin()
	if err != nil {
		return err
	}
	if state == pluginMissing && !setup.CheckOnly {
		if err := install(ctx, agent); err != nil {
			return err
		}
		if state, err = agent.plugin(); err != nil {
			return err
		}
		setup.installed = state == pluginOn
	}
	switch state {
	case pluginOn:
		setup.good("The plugin is installed.")
	case pluginOff:
		setup.missing("The plugin is turned off. To turn it on: %s", agent.turnOn)
	default:
		setup.missing("The plugin is not installed.")
	}
	return nil
}

func install(ctx context.Context, agent agent) error {
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	for _, arguments := range [][]string{
		{"plugin", "marketplace", "add", repository},
		{"plugin", agent.add, plugin},
	} {
		if output, err := exec.CommandContext(ctx, agent.program, arguments...).CombinedOutput(); err != nil {
			return fmt.Errorf("%s %s failed: %w\n%s", agent.program, strings.Join(arguments, " "), err, strings.TrimSpace(string(output)))
		}
	}
	return nil
}

func (setup *Setup) preparePermission(agent agent) error {
	allowed, err := agent.allowed()
	if err != nil {
		return err
	}
	if !allowed && !setup.CheckOnly && setup.agrees(agent) {
		if err := agent.allow(); err != nil {
			return err
		}
		allowed = true
	}
	switch {
	case allowed:
		setup.good("It may run ase without asking you.")
	case agent.permissionRequired:
		setup.missing("Its sandbox blocks ase. Agree to it in ase setup, or pass --yes, to add %s.", agent.permission)
	default:
		setup.note("It may ask you before it runs ase. Agree to it in ase setup, or pass --yes, to add %s.", agent.permission)
	}
	return nil
}

func (setup *Setup) agrees(agent agent) bool {
	if setup.AgreeToAll {
		return true
	}
	if !setup.Interactive {
		return false
	}
	fmt.Fprintf(setup.Output, "  ? Let %s run ase without asking you each time? This adds %s. [y/N] ", agent.name, agent.permission)
	answer, err := setup.answers.ReadString('\n')
	if err != nil {
		fmt.Fprintln(setup.Output)
	}
	return slices.Contains([]string{"y", "yes"}, strings.ToLower(strings.TrimSpace(answer)))
}

func (setup *Setup) checkPrograms(ctx context.Context) {
	programs := programsOnPath("ase")
	if len(programs) == 0 {
		setup.missing("ase is not on your PATH, so the agents cannot run it.")
		return
	}
	first := versionOf(ctx, programs[0])
	setup.good("The agents run version %s, at %s.", first, programs[0])
	if first != withoutPrefix(setup.Version) {
		setup.note("You are running another version now, %s.", withoutPrefix(setup.Version))
	}
	for _, other := range programs[1:] {
		if version := versionOf(ctx, other); version != first {
			setup.note("Version %s is also installed, at %s. Remove or update it, so that every program uses the same one.", version, other)
		}
	}
	if len(programsOnPath("ase-link")) == 0 {
		setup.note("ase-link is not on your PATH. Only pairing with other devices needs it.")
	}
}

func programsOnPath(name string) []string {
	var programs, resolved []string
	for _, directory := range filepath.SplitList(os.Getenv("PATH")) {
		path, err := exec.LookPath(filepath.Join(directory, name))
		if err != nil || !filepath.IsAbs(path) {
			continue
		}
		target, err := filepath.EvalSymlinks(path)
		if err != nil || slices.Contains(resolved, target) {
			continue
		}
		programs, resolved = append(programs, path), append(resolved, target)
	}
	return programs
}

func versionOf(ctx context.Context, program string) string {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, program, "--version").Output()
	if err != nil {
		return "unknown"
	}
	return withoutPrefix(strings.TrimSpace(string(output)))
}

func withoutPrefix(version string) string { return strings.TrimPrefix(version, "v") }
