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
		installed, pluginError := setup.preparePlugin(ctx, agent)
		if errors.Is(pluginError, errInterrupted) {
			return false, pluginError
		}
		if pluginError != nil {
			setup.missing("%v", pluginError)
		}
		if !errors.As(pluginError, new(leftAloneError)) {
			// A file that cannot be opened fails both steps in the same way.
			if err := setup.preparePermission(agent); err != nil && (pluginError == nil || err.Error() != pluginError.Error()) {
				setup.missing("%v", err)
			}
		}
		if installed {
			nextSteps = append(nextSteps, agent.nextStep)
		}
	}
	for _, harness := range []struct{ name, program string }{{"Pi", "pi"}, {"Antigravity", "agy"}} {
		if _, err := exec.LookPath(harness.program); err != nil {
			continue
		}
		found++
		fmt.Fprintln(setup.Output, harness.name)
		if err := setup.prepareHooks(harness.program); err != nil {
			setup.missing("%v", err)
		}
	}
	if found == 0 {
		return false, errors.New("none of claude, codex, pi or agy is on your PATH; install one, then run ase setup again")
	}
	fmt.Fprintln(setup.Output, "ase")
	if err := setup.checkPrograms(ctx); err != nil {
		return false, err
	}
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

func (setup *Setup) preparePlugin(ctx context.Context, agent agent) (installed bool, err error) {
	state, err := agent.plugin()
	if err != nil {
		return false, err
	}
	if state == pluginMissing && !setup.CheckOnly {
		if err := install(ctx, agent); err != nil {
			return false, err
		}
		if state, err = agent.plugin(); err != nil {
			return false, err
		}
		installed = state == pluginOn
	}
	switch state {
	case pluginOn:
		setup.good("The plugin is installed.")
		if agent.hooks != nil {
			setup.checkHooks(ctx, agent, installed)
		}
	case pluginOff:
		setup.missing("The plugin is turned off. To turn it on: %s", agent.turnOn)
	default:
		setup.missing("The plugin is not installed.")
	}
	return installed, nil
}

func (setup *Setup) checkHooks(ctx context.Context, agent agent, installed bool) {
	state, err := agent.hooks(ctx)
	switch {
	case err != nil:
		setup.note("Whether %s runs the plugin's hooks is not known: %v", agent.name, err)
	case state == hooksNotLoaded:
		setup.missing("This version of %s does not load the plugin's hooks, so ase does not see its sessions. Update %s.", agent.name, agent.name)
	case state == hooksSkipped && !installed:
		setup.missing("%s skips hooks of the plugin until you approve them. Type /hooks in %s to do that.", agent.name, agent.name)
	}
}

func install(ctx context.Context, agent agent) error {
	for _, arguments := range [][]string{
		{"plugin", "marketplace", "add", repository},
		{"plugin", agent.add, plugin},
	} {
		if _, err := runProgram(ctx, installTimeout, agent.program, arguments...); err != nil {
			return err
		}
	}
	return nil
}

func (setup *Setup) preparePermission(agent agent) error {
	state, err := agent.permission()
	if err != nil {
		return err
	}
	if state == permissionMissing && !setup.CheckOnly && setup.agrees(agent) {
		if err := agent.allow(); err != nil {
			return err
		}
		if state, err = agent.permission(); err != nil {
			return err
		}
	}
	if state == permissionAllowed {
		setup.good("It may run ase without asking you.")
		return nil
	}
	remedy := fmt.Sprintf("Agree to it in ase setup, or pass --yes, to add %s.", agent.addition)
	if state == permissionRefused {
		remedy = fmt.Sprintf("Your own rule in %s keeps it that way, and was left alone.", agent.settingsName)
	}
	if agent.blocked != "" {
		setup.missing("%s %s", agent.blocked, remedy)
	} else {
		setup.note("It may ask you before it runs ase. %s", remedy)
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
	fmt.Fprintf(setup.Output, "  ? Let %s run ase without asking you each time? This adds %s. [y/N] ", agent.name, agent.addition)
	answer, err := setup.answers.ReadString('\n')
	if err != nil {
		fmt.Fprintln(setup.Output)
	}
	return slices.Contains([]string{"y", "yes"}, strings.ToLower(strings.TrimSpace(answer)))
}

func (setup *Setup) checkPrograms(ctx context.Context) error {
	programs := programsOnPath("ase")
	if len(programs) == 0 {
		setup.missing("ase is not on your PATH, so the agents cannot run it.")
		return nil
	}
	first, err := versionOf(ctx, programs[0])
	if errors.Is(err, errInterrupted) {
		return err
	}
	if err != nil {
		setup.missing("The agents cannot run %s, because it does not start.", programs[0])
		return nil
	}
	setup.good("The agents run version %s, at %s.", first, programs[0])
	if first != withoutPrefix(setup.Version) {
		setup.note("You are running another version now, %s.", withoutPrefix(setup.Version))
	}
	for _, other := range programs[1:] {
		version, err := versionOf(ctx, other)
		if errors.Is(err, errInterrupted) {
			return err
		}
		if err != nil {
			version = "unknown"
		}
		if version != first {
			setup.note("Version %s is also installed, at %s. Remove or update it, so that every program uses the same one.", version, other)
		}
	}
	if len(programsOnPath("ase-link")) == 0 {
		setup.note("ase-link is not on your PATH. Only pairing with other devices needs it.")
	}
	return nil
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

func versionOf(ctx context.Context, program string) (string, error) {
	output, err := runProgram(ctx, versionTimeout, program, "--version")
	return withoutPrefix(output), err
}

func withoutPrefix(version string) string { return strings.TrimPrefix(version, "v") }
