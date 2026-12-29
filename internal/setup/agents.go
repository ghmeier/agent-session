package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

const plugin = "agent-session@agent-session"

type pluginState int

const (
	pluginMissing pluginState = iota
	pluginOff
	pluginOn
)

type permissionState int

const (
	permissionMissing permissionState = iota
	permissionRefused
	permissionAllowed
)

type agent struct {
	name     string
	program  string
	add      string
	turnOn   string
	nextStep string

	plugin func() (pluginState, error)
	hooks  func(ctx context.Context) (hookState, error)

	addition     string
	settingsName string
	blocked      string
	permission   func() (permissionState, error)
	allow        func() error
}

var agents = []agent{
	{
		name: "Claude Code", program: "claude", add: "install",
		turnOn:   "claude plugin enable " + plugin,
		nextStep: "Start a new Claude Code session.",
		plugin:   claudePlugin, addition: "Bash(ase:*) in " + claudeSettingsName, settingsName: claudeSettingsName,
		permission: claudePermission, allow: allowInClaude,
	},
	{
		name: "Codex", program: "codex", add: "add",
		turnOn:   "enabled = true under [plugins.\"" + plugin + "\"] in config.toml",
		nextStep: "Start a new Codex session, and approve the plugin's hooks when Codex asks.",
		plugin:   codexPlugin, hooks: codexHooks, addition: "a rule in " + codexRulesName, settingsName: codexRulesName,
		blocked:    "Its sandbox blocks ase.",
		permission: codexPermission, allow: allowInCodex,
	},
}

const (
	claudeSettingsName = "settings.json"
	codexRulesName     = "rules/default.rules"
	claudeRule         = "Bash(ase:*)"
	quotedText         = `"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'`
	codexRule          = `prefix_rule(pattern=["ase"], decision="allow")`
)

var (
	codexRulePattern   = regexp.MustCompile(`(?m)^\s*prefix_rule\(((?:#[^\n]*|` + quotedText + `|[^#"')])*)\)`)
	codexRuleArgument  = regexp.MustCompile(`#[^\n]*|(\w+)\s*=\s*(` + quotedText + `|\[[^\]]*\])`)
	codexAsePattern    = regexp.MustCompile(`^\[\s*["']ase["']\s*,?\s*\]$`)
	codexPluginSection = regexp.MustCompile(`(?m)^\[plugins\."` + regexp.QuoteMeta(plugin) + `"\][^\n]*(?:\n|\z)((?:[^\[\n][^\n]*\n?|\n)*)`)
	codexPluginOff     = regexp.MustCompile(`(?m)^\s*enabled\s*=\s*false`)
)

func configuration(variable, fallback, name string) (string, error) {
	if directory := os.Getenv(variable); directory != "" {
		return filepath.Join(directory, name), nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, fallback, name), err
}

func readConfiguration(variable, fallback, name string) (path string, content []byte, err error) {
	path, err = configuration(variable, fallback, name)
	if err != nil {
		return "", nil, err
	}
	content, err = os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return path, content, err
}

func writeConfiguration(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var existing fs.FileInfo
	if _, err := os.Lstat(path); err == nil {
		if path, err = targetOf(path); err != nil {
			return err
		}
		if existing, err = os.Stat(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return replaceFile(path, content, existing)
}

func targetOf(path string) (string, error) {
	target, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return target, err
	}
	target, err = os.Readlink(path)
	if err == nil && !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return target, err
}

func replaceFile(path string, content []byte, existing fs.FileInfo) error {
	mode := fs.FileMode(0o600)
	if existing != nil {
		mode = existing.Mode().Perm()
	}
	replacement, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(replacement.Name())
	_, err = replacement.Write(content)
	if err = errors.Join(err, replacement.Chmod(mode), replacement.Sync(), replacement.Close()); err != nil {
		return err
	}
	if existing != nil {
		if owner, known := existing.Sys().(*syscall.Stat_t); known {
			// Only root may give a file away. Anyone else owns the file already.
			_ = os.Chown(replacement.Name(), int(owner.Uid), int(owner.Gid))
		}
	}
	return os.Rename(replacement.Name(), path)
}

func claudeSettings() (path string, settings object, err error) {
	path, content, err := readConfiguration("CLAUDE_CONFIG_DIR", ".claude", claudeSettingsName)
	if err != nil {
		return path, nil, err
	}
	if settings, err = parseObject(content); err != nil {
		return path, nil, leftAlone(path, err.Error())
	}
	return path, settings, nil
}

func claudePlugin() (pluginState, error) {
	path, settings, err := claudeSettings()
	if err != nil {
		return pluginMissing, err
	}
	var enabled map[string]json.RawMessage
	if err := settings.read("enabledPlugins", &enabled); err != nil {
		return pluginMissing, leftAlone(path, `"enabledPlugins" is not an object`)
	}
	value, found := enabled[plugin]
	switch {
	case !found:
		return pluginMissing, nil
	case string(value) == "false":
		return pluginOff, nil
	}
	return pluginOn, nil
}

type leftAloneError struct{ error }

func leftAlone(path, reason string) error {
	return leftAloneError{fmt.Errorf("%s was left alone, because %s. Fix it first.", path, reason)}
}

func claudePermissions() (path string, settings, permissions object, err error) {
	path, settings, err = claudeSettings()
	if err != nil {
		return
	}
	if permissions, err = parseObject(settings.get("permissions")); err != nil {
		err = leftAlone(path, `"permissions" is not an object`)
	}
	return
}

func claudeRules(path string, permissions object, list string) (rules []string, err error) {
	if permissions.read(list, &rules) != nil {
		return nil, leftAlone(path, fmt.Sprintf("%q is not a list of rules", list))
	}
	return rules, nil
}

func claudePermission() (permissionState, error) {
	path, _, permissions, err := claudePermissions()
	if err != nil {
		return permissionMissing, err
	}
	for _, list := range []struct {
		name  string
		state permissionState
	}{{"deny", permissionRefused}, {"ask", permissionRefused}, {"allow", permissionAllowed}} {
		rules, err := claudeRules(path, permissions, list.name)
		if err != nil {
			return permissionMissing, err
		}
		if slices.ContainsFunc(rules, coversAse) {
			return list.state, nil
		}
	}
	return permissionMissing, nil
}

func coversAse(rule string) bool {
	return slices.Contains([]string{"Bash", "Bash(*)", "Bash(ase *)", claudeRule}, rule)
}

func allowInClaude() error {
	path, settings, permissions, err := claudePermissions()
	if err != nil {
		return err
	}
	allowed, err := claudeRules(path, permissions, "allow")
	if err != nil {
		return err
	}
	var rules bytes.Buffer
	encoder := json.NewEncoder(&rules)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(append(allowed, claudeRule)); err != nil {
		return err
	}
	permissions = permissions.with("allow", rules.Bytes())
	content, err := settings.with("permissions", permissions.encode()).indented()
	if err != nil {
		return err
	}
	return writeConfiguration(path, content)
}

func codexPlugin() (pluginState, error) {
	_, content, err := readConfiguration("CODEX_HOME", ".codex", "config.toml")
	if err != nil {
		return pluginMissing, err
	}
	section := codexPluginSection.FindSubmatch(content)
	switch {
	case section == nil:
		return pluginMissing, nil
	case codexPluginOff.Match(section[1]):
		return pluginOff, nil
	}
	return pluginOn, nil
}

func codexPermission() (permissionState, error) {
	_, content, err := readConfiguration("CODEX_HOME", ".codex", codexRulesName)
	if err != nil {
		return permissionMissing, err
	}
	state := permissionMissing
	// Codex follows the strictest of the rules that match a command.
	for _, rule := range codexRulePattern.FindAllSubmatch(content, -1) {
		pattern, decision := codexRuleArguments(string(rule[1]))
		if !codexAsePattern.MatchString(pattern) {
			continue
		}
		if decision != "allow" {
			return permissionRefused, nil
		}
		state = permissionAllowed
	}
	return state, nil
}

func codexRuleArguments(rule string) (pattern, decision string) {
	// Codex allows a command when its rule has no decision.
	decision = "allow"
	for _, argument := range codexRuleArgument.FindAllStringSubmatch(rule, -1) {
		switch argument[1] {
		case "pattern":
			pattern = argument[2]
		case "decision":
			decision = strings.Trim(argument[2], `"'`)
		}
	}
	return pattern, decision
}

func allowInCodex() error {
	path, content, err := readConfiguration("CODEX_HOME", ".codex", codexRulesName)
	if err != nil {
		return err
	}
	if len(content) > 0 && !bytes.HasSuffix(content, []byte("\n")) {
		content = append(content, '\n')
	}
	return writeConfiguration(path, append(content, codexRule+"\n"...))
}
