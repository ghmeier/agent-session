package setup

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const approvedHooks = `{"id":2,"result":{"data":[{"hooks":[{"pluginId":"agent-session@agent-session","enabled":true,"trustStatus":"trusted"}]}]}}`

type machine struct {
	*testing.T
	claude, codex, programs string
}

func newMachine(t *testing.T, programs ...string) machine {
	t.Helper()
	machine := machine{T: t, claude: t.TempDir(), codex: t.TempDir(), programs: t.TempDir()}
	t.Setenv("CLAUDE_CONFIG_DIR", machine.claude)
	t.Setenv("CODEX_HOME", machine.codex)
	t.Setenv("PATH", machine.programs+":/bin:/usr/bin")
	scripts := map[string]string{
		"ase":      `echo v1.0.0`,
		"ase-link": `true`,
		"claude":   `echo "$@" >> "$CLAUDE_CONFIG_DIR/calls"; [ "$2" = install ] && echo '{"theme":"dark","enabledPlugins":{"agent-session@agent-session":true},"permissions":{"deny":["Read(.env)"],"allow":["Bash(a && b)"]}}' > "$CLAUDE_CONFIG_DIR/settings.json"; true`,
		"codex":    `if [ "$1" = app-server ]; then echo '{"id":1,"result":{}}'; cat "$CODEX_HOME/hooks" 2>/dev/null || echo '` + approvedHooks + `'; exit; fi; echo "$@" >> "$CODEX_HOME/calls"; [ "$2" = add ] && printf '[plugins."agent-session@agent-session"]\nenabled = true\n' > "$CODEX_HOME/config.toml"; true`,
	}
	for _, program := range append(programs, "ase", "ase-link") {
		machine.write(filepath.Join(machine.programs, program), "#!/bin/sh\n"+scripts[program]+"\n")
	}
	return machine
}

func (machine machine) write(path, content string) {
	machine.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		machine.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
		machine.Fatal(err)
	}
}

func (machine machine) read(path string) string {
	machine.Helper()
	content, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		machine.Fatal(err)
	}
	return string(content)
}

func (machine machine) run(setup Setup, answers string) (complete bool, output string) {
	machine.Helper()
	var written bytes.Buffer
	setup.Input, setup.Output, setup.Version = strings.NewReader(answers), &written, "v1.0.0"
	complete, err := setup.Run(machine.Context())
	if err != nil {
		machine.Fatal(err)
	}
	return complete, written.String()
}

func TestSetupInstallsThePluginAndPermissionInBothAgents(t *testing.T) {
	machine := newMachine(t, "claude", "codex")

	complete, output := machine.run(Setup{AgreeToAll: true}, "")

	if !complete {
		t.Fatalf("setup is not complete:\n%s", output)
	}
	if calls := machine.read(filepath.Join(machine.claude, "calls")); calls != "plugin marketplace add ghmeier/agent-session\nplugin install agent-session@agent-session\n" {
		t.Errorf("claude ran with %q", calls)
	}
	if calls := machine.read(filepath.Join(machine.codex, "calls")); calls != "plugin marketplace add ghmeier/agent-session\nplugin add agent-session@agent-session\n" {
		t.Errorf("codex ran with %q", calls)
	}
	if rules := machine.read(filepath.Join(machine.codex, "rules", "default.rules")); rules != codexRule+"\n" {
		t.Errorf("the rules are %q", rules)
	}
}

func TestSetupChangesNothingWhenRunAgain(t *testing.T) {
	machine := newMachine(t, "claude", "codex")
	machine.run(Setup{AgreeToAll: true}, "")
	settings := machine.read(filepath.Join(machine.claude, "settings.json"))
	calls := machine.read(filepath.Join(machine.claude, "calls"))
	rules := machine.read(filepath.Join(machine.codex, "rules", "default.rules"))

	complete, _ := machine.run(Setup{AgreeToAll: true}, "")

	if !complete || machine.read(filepath.Join(machine.claude, "settings.json")) != settings ||
		machine.read(filepath.Join(machine.claude, "calls")) != calls ||
		machine.read(filepath.Join(machine.codex, "rules", "default.rules")) != rules {
		t.Error("a second setup changed something")
	}
}

func TestSetupKeepsTheOtherClaudeSettingsInOrder(t *testing.T) {
	machine := newMachine(t, "claude")

	machine.run(Setup{AgreeToAll: true}, "")

	expected := `{
  "theme": "dark",
  "enabledPlugins": {
    "agent-session@agent-session": true
  },
  "permissions": {
    "deny": [
      "Read(.env)"
    ],
    "allow": [
      "Bash(a && b)",
      "Bash(ase:*)"
    ]
  }
}
`
	if settings := machine.read(filepath.Join(machine.claude, "settings.json")); settings != expected {
		t.Errorf("the settings are\n%s", settings)
	}
}

func TestSetupKeepsTheOtherCodexRules(t *testing.T) {
	machine := newMachine(t, "codex")
	path := filepath.Join(machine.codex, "rules", "default.rules")
	existing := `prefix_rule(pattern=["ase", "who"], decision="allow")`
	machine.write(path, existing)

	machine.run(Setup{AgreeToAll: true}, "")

	if rules := machine.read(path); rules != existing+"\n"+codexRule+"\n" {
		t.Errorf("the rules are %q", rules)
	}
}

func TestSetupAddsOnlyThePermissionsThatTheUserAgreesTo(t *testing.T) {
	for _, example := range []struct {
		name          string
		interactive   bool
		answers       string
		claude, codex bool
		complete      bool
	}{
		{name: "only Codex", interactive: true, answers: "n\ny\n", codex: true, complete: true},
		{name: "only Claude Code", interactive: true, answers: "y\nn\n", claude: true},
		{name: "nobody can answer", answers: "y\ny\n"},
	} {
		t.Run(example.name, func(t *testing.T) {
			machine := newMachine(t, "claude", "codex")

			complete, _ := machine.run(Setup{Interactive: example.interactive}, example.answers)

			claude := strings.Contains(machine.read(filepath.Join(machine.claude, "settings.json")), claudeRule)
			codex := strings.Contains(machine.read(filepath.Join(machine.codex, "rules", "default.rules")), codexRule)
			if claude != example.claude || codex != example.codex || complete != example.complete {
				t.Errorf("Claude Code allowed: %t, Codex allowed: %t, complete: %t", claude, codex, complete)
			}
		})
	}
}

func TestCheckChangesNothing(t *testing.T) {
	machine := newMachine(t, "claude", "codex")

	complete, output := machine.run(Setup{CheckOnly: true, Interactive: true}, "y\ny\n")

	if complete || !strings.Contains(output, "✗ The plugin is not installed.") || strings.Contains(output, "?") {
		t.Errorf("the check says\n%s", output)
	}
	if machine.read(filepath.Join(machine.claude, "calls")) != "" || machine.read(filepath.Join(machine.codex, "calls")) != "" {
		t.Error("the check ran an agent's program")
	}
	if machine.read(filepath.Join(machine.claude, "settings.json")) != "" || machine.read(filepath.Join(machine.codex, "rules", "default.rules")) != "" {
		t.Error("the check added a permission")
	}
}

func TestCheckReportsCodexHooksThatDoNotRun(t *testing.T) {
	for name, test := range map[string]struct{ hooks, remedy string }{
		"one is not approved": {strings.Replace(approvedHooks, `[{"pluginId"`, `[{"pluginId":"agent-session@agent-session","enabled":true,"trustStatus":"untrusted"},{"pluginId"`, 1), "/hooks"},
		"none are loaded":     {strings.Replace(approvedHooks, plugin, "another@plugin", 1), "Update Codex"},
	} {
		t.Run(name, func(t *testing.T) {
			machine := newMachine(t, "codex")
			machine.run(Setup{AgreeToAll: true}, "")
			machine.write(filepath.Join(machine.codex, "hooks"), test.hooks)

			complete, output := machine.run(Setup{CheckOnly: true}, "")

			if complete || !strings.Contains(output, test.remedy) {
				t.Fatalf("complete = %t:\n%s", complete, output)
			}
		})
	}
}

func TestSetupLeavesAPluginOffThatTheUserTurnedOff(t *testing.T) {
	machine := newMachine(t, "claude", "codex")
	machine.write(filepath.Join(machine.claude, "settings.json"), `{"enabledPlugins":{"agent-session@agent-session":false}}`)
	machine.write(filepath.Join(machine.codex, "config.toml"), "[plugins.\"agent-session@agent-session\"]\nenabled = false\n\n[other]\nenabled = true\n")

	complete, output := machine.run(Setup{AgreeToAll: true}, "")

	if complete || strings.Count(output, "The plugin is turned off.") != 2 {
		t.Errorf("setup says\n%s", output)
	}
}

func TestSetupContinuesAfterSettingsItLeavesAlone(t *testing.T) {
	for settings, reason := range map[string]string{
		"{ // a comment\n}":      "it is not valid JSON",
		`{"enabledPlugins": []}`: `"enabledPlugins" is not an object`,
	} {
		for _, setup := range []Setup{{AgreeToAll: true}, {CheckOnly: true}} {
			machine := newMachine(t, "claude", "codex")
			path := filepath.Join(machine.claude, "settings.json")
			machine.write(path, settings)

			complete, output := machine.run(setup, "")

			problem := "Claude Code\n  ✗ " + path + " was left alone, because " + reason + ". Fix it first.\nCodex\n"
			if complete || !strings.HasPrefix(output, problem) || !strings.Contains(output, "The agents run version 1.0.0") {
				t.Errorf("setup says\n%s", output)
			}
			if found := machine.read(path); found != settings {
				t.Errorf("the settings are %q", found)
			}
		}
	}
}

func TestSetupCreatesTheFileThatALinkLeadsTo(t *testing.T) {
	machine := newMachine(t, "codex")
	target := filepath.Join(t.TempDir(), "default.rules")
	path := filepath.Join(machine.codex, "rules", "default.rules")
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.Symlink(target, path)); err != nil {
		t.Fatal(err)
	}

	machine.run(Setup{AgreeToAll: true}, "")

	if rules := machine.read(target); rules != codexRule+"\n" {
		t.Errorf("the rules are %q", rules)
	}
	if link, err := os.Readlink(path); link != target {
		t.Errorf("the link leads to %q, %v", link, err)
	}
}

func TestSetupReportsAnAseThatDoesNotStart(t *testing.T) {
	machine := newMachine(t, "claude")
	program := filepath.Join(machine.programs, "ase")
	machine.write(program, "#!/bin/sh\nexit 1\n")

	complete, output := machine.run(Setup{AgreeToAll: true}, "")

	if complete || !strings.Contains(output, "✗ The agents cannot run "+program+", because it does not start.") {
		t.Errorf("setup says\n%s", output)
	}
}

func TestSetupLeavesTheUsersOwnRulesInCharge(t *testing.T) {
	for _, example := range []struct{ name, program, file, content, line string }{
		{"Claude Code asks", "claude", "settings.json", `{"enabledPlugins":{"agent-session@agent-session":true},"permissions":{"allow":["Bash"],"ask":["Bash(ase:*)"]}}`,
			"- It may ask you before it runs ase. Your own rule in settings.json keeps it that way, and was left alone."},
		{"Claude Code denies", "claude", "settings.json", `{"enabledPlugins":{"agent-session@agent-session":true},"permissions":{"deny":["Bash(ase *)"]}}`,
			"- It may ask you before it runs ase. Your own rule in settings.json keeps it that way, and was left alone."},
		{"Codex forbids", "codex", "rules/default.rules", codexRule + "\n" + `prefix_rule(pattern=["ase"], decision="forbidden")` + "\n",
			"✗ Its sandbox blocks ase. Your own rule in rules/default.rules keeps it that way, and was left alone."},
		{"Codex asks, with the arguments in another order", "codex", "rules/default.rules", codexRule + "\nprefix_rule(\n  decision = 'prompt', # it's mine (for now)\n  justification = \"not decision=\\\"allow\\\" (yet)\",\n  pattern = ['ase'],\n)\n",
			"✗ Its sandbox blocks ase. Your own rule in rules/default.rules keeps it that way, and was left alone."},
		{"Codex allows, without a decision", "codex", "rules/default.rules", `prefix_rule(justification="mine", pattern=["ase"])`,
			"✓ It may run ase without asking you."},
	} {
		t.Run(example.name, func(t *testing.T) {
			machine := newMachine(t, example.program)
			path := filepath.Join(map[string]string{"claude": machine.claude, "codex": machine.codex}[example.program], example.file)
			machine.write(path, example.content)

			_, output := machine.run(Setup{AgreeToAll: true}, "")

			if !strings.Contains(output, example.line) {
				t.Errorf("setup says\n%s", output)
			}
			if content := machine.read(path); content != example.content {
				t.Errorf("%s is now\n%s", example.file, content)
			}
		})
	}
}

func TestSetupReplacesSettingsInOneStep(t *testing.T) {
	machine := newMachine(t, "codex")
	const existing = "# mine\n"
	elsewhere := t.TempDir()
	target, previous := filepath.Join(elsewhere, "rules"), filepath.Join(t.TempDir(), "previous")
	path := filepath.Join(machine.codex, "rules", "default.rules")
	machine.write(target, existing)
	if err := errors.Join(os.Chmod(target, 0o640), os.Link(target, previous), os.Mkdir(filepath.Dir(path), 0o700), os.Symlink(target, path)); err != nil {
		t.Fatal(err)
	}

	machine.run(Setup{AgreeToAll: true}, "")

	if rules := machine.read(target); rules != existing+codexRule+"\n" {
		t.Errorf("the rules are %q", rules)
	}
	if rules := machine.read(previous); rules != existing {
		t.Errorf("the previous file was changed in place to %q", rules)
	}
	if link, err := os.Readlink(path); link != target {
		t.Errorf("the link leads to %q, %v", link, err)
	}
	if found, err := os.Stat(target); err != nil || found.Mode().Perm() != 0o640 {
		t.Errorf("the rules are %v, %v", found, err)
	}
	if files, err := os.ReadDir(elsewhere); err != nil || len(files) != 1 {
		t.Errorf("the directory has %v, %v", files, err)
	}
}

func TestSetupAddsThePermissionWhenThePluginCannotBeInstalled(t *testing.T) {
	machine := newMachine(t, "claude")
	machine.write(filepath.Join(machine.programs, "claude"), "#!/bin/sh\necho no network\nexit 1\n")

	complete, output := machine.run(Setup{AgreeToAll: true}, "")

	if complete || !strings.Contains(output, "failed: no network\n  ✓ It may run ase without asking you.") {
		t.Errorf("setup says\n%s", output)
	}
}

func TestSetupStopsWhenItIsInterrupted(t *testing.T) {
	for _, program := range []string{"claude", "ase"} {
		t.Run(program, func(t *testing.T) {
			machine := newMachine(t, "claude", "codex")
			machine.write(filepath.Join(machine.programs, program), "#!/bin/sh\nkill -INT $PPID\nsleep 15\n")
			var output bytes.Buffer
			setup := Setup{AgreeToAll: true, Input: strings.NewReader(""), Output: &output}
			started := time.Now()

			_, err := setup.Run(t.Context())

			if !errors.Is(err, errInterrupted) || time.Since(started) > 10*time.Second || strings.Contains(output.String(), "✗") {
				t.Errorf("setup answered %v after %v:\n%s", err, time.Since(started), output.String())
			}
			if calls := machine.read(filepath.Join(machine.codex, "calls")); program == "claude" && calls != "" {
				t.Errorf("codex ran with %q", calls)
			}
		})
	}
}

func TestSetupFindsACodexPluginOnTheLastLine(t *testing.T) {
	machine := newMachine(t, "codex")
	machine.write(filepath.Join(machine.codex, "config.toml"), `[plugins."agent-session@agent-session"]`)

	_, output := machine.run(Setup{CheckOnly: true}, "")

	if !strings.Contains(output, "✓ The plugin is installed.") {
		t.Errorf("setup says\n%s", output)
	}
}

func TestSetupReportsAnotherVersionOnPath(t *testing.T) {
	machine := newMachine(t, "claude")
	other := t.TempDir()
	machine.write(filepath.Join(other, "ase"), "#!/bin/sh\necho 0.9.0\n")
	t.Setenv("PATH", os.Getenv("PATH")+":"+other)

	_, output := machine.run(Setup{CheckOnly: true}, "")

	if !strings.Contains(output, "Version 0.9.0 is also installed") {
		t.Errorf("setup says\n%s", output)
	}
}

func TestPortableSetup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	m := newMachine(t, "pi", "agy")
	hooks := filepath.Join(home, ".gemini/config/hooks.json")
	extension := filepath.Join(home, ".pi/agent/extensions/agent-session.ts")
	m.write(hooks, `{"agent-plan":{"Stop":[]}}`)
	if ok, _ := m.run(Setup{CheckOnly: true}, ""); ok {
		t.Fatal("missing hooks passed check")
	}
	if _, err := os.Stat(extension); !os.IsNotExist(err) {
		t.Fatal("check wrote extension")
	}
	for _, check := range []bool{false, true} {
		if ok, out := m.run(Setup{CheckOnly: check}, ""); !ok {
			t.Fatal(out)
		}
	}
	if !strings.Contains(m.read(extension), "session_start") || !strings.Contains(m.read(hooks), "agent-plan") || !strings.Contains(m.read(hooks), "ase hook antigravity") {
		t.Fatal(m.read(hooks))
	}
	m.write(extension, string(sealed([]byte("an earlier release\n"))))
	if ok, _ := m.run(Setup{CheckOnly: true}, ""); ok {
		t.Fatal("outdated extension passed check")
	}
	if ok, out := m.run(Setup{}, ""); !ok || !strings.Contains(m.read(extension), "session_start") {
		t.Fatal("outdated extension was not updated", out)
	}
	m.write(extension, m.read(extension)+"custom")
	if ok, _ := m.run(Setup{}, ""); ok || !strings.HasSuffix(m.read(extension), "custom") {
		t.Fatal("overwrote user extension")
	}
}
