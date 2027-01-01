package setup

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
)

//go:embed agent-session.ts
var piExtension []byte

func (setup *Setup) prepareHooks(program string) error {
	if program == "pi" {
		path, current, err := readConfiguration("PI_CODING_AGENT_DIR", ".pi/agent", "extensions/agent-session.ts")
		if err != nil {
			return err
		}
		return setup.installHooks(path, current != nil, bytes.Equal(current, piExtension), piExtension)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := filepath.Join(home, ".gemini/config/hooks.json")
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	hooks, err := parseObject(data)
	if err != nil {
		return leftAlone(path, err.Error())
	}
	entry := map[string][]map[string]string{}
	for _, event := range []string{"SessionStart", "PreInvocation", "Stop"} {
		entry[event] = []map[string]string{{"type": "command", "command": "ase hook antigravity"}}
	}
	wanted, _ := json.Marshal(entry)
	var current map[string][]map[string]string
	if err := hooks.read("agent-session", &current); err != nil {
		return leftAlone(path, err.Error())
	}
	return setup.installHooks(path, hooks.get("agent-session") != nil, reflect.DeepEqual(current, entry), hooks.with("agent-session", wanted).encode())
}

func (setup *Setup) installHooks(path string, exists, installed bool, content []byte) error {
	switch {
	case installed:
		setup.good("Hooks installed in %s.", path)
	case exists:
		return fmt.Errorf("different agent-session hooks in %s, left unchanged", path)
	case setup.CheckOnly:
		setup.missing("Hooks missing in %s.", path)
	default:
		if err := writeConfiguration(path, content); err != nil {
			return err
		}
		setup.good("Installed hooks in %s. Start a new session.", path)
	}
	return nil
}
