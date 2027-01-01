package setup

import (
	"bytes"
	"crypto/sha256"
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
		wanted := sealed(piExtension)
		edited := current != nil && !isSealed(current)
		return setup.installHooks(path, edited, bytes.Equal(current, wanted), wanted)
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

const seal = "// Installed by ase setup, which updates this file as long as you do not edit it: "

func sealed(content []byte) []byte {
	return fmt.Appendf(bytes.Clone(content), "%s%x\n", seal, sha256.Sum256(content))
}

func isSealed(file []byte) bool {
	start := bytes.LastIndex(file, []byte(seal))
	return start >= 0 && bytes.Equal(file, sealed(file[:start]))
}

func (setup *Setup) installHooks(path string, edited, installed bool, content []byte) error {
	switch {
	case installed:
		setup.good("Hooks installed in %s.", path)
	case edited:
		return fmt.Errorf("different agent-session hooks in %s, left unchanged", path)
	case setup.CheckOnly:
		setup.missing("Hooks missing or out of date in %s.", path)
	default:
		if err := writeConfiguration(path, content); err != nil {
			return err
		}
		setup.good("Installed hooks in %s. Start a new session.", path)
	}
	return nil
}
