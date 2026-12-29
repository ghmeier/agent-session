package setup

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"time"
)

const hooksTimeout = 10 * time.Second

type hookState int

const (
	hooksRun hookState = iota
	hooksSkipped
	hooksNotLoaded
)

func codexHooks(ctx context.Context) (hookState, error) {
	ctx, cancel := context.WithTimeout(ctx, hooksTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, "codex", "app-server")
	requests, err := command.StdinPipe()
	if err != nil {
		return hooksRun, err
	}
	answers, err := command.StdoutPipe()
	if err != nil {
		return hooksRun, err
	}
	if err := command.Start(); err != nil {
		return hooksRun, err
	}
	defer command.Wait()
	defer cancel()
	const initialized, listed = 1, 2
	encoder := json.NewEncoder(requests)
	encoder.Encode(map[string]any{"id": initialized, "method": "initialize", "params": map[string]any{
		"clientInfo": map[string]string{"name": "ase", "version": "1"},
	}})
	for decoder := json.NewDecoder(answers); ; {
		var answer struct {
			ID     int             `json:"id"`
			Error  json.RawMessage `json:"error"`
			Result struct {
				Data []struct {
					Hooks []codexHook `json:"hooks"`
				} `json:"data"`
			} `json:"result"`
		}
		if err := decoder.Decode(&answer); err != nil {
			return hooksRun, err
		}
		switch {
		case answer.ID != 0 && answer.Error != nil:
			return hooksRun, errors.New(string(answer.Error))
		case answer.ID == initialized:
			encoder.Encode(map[string]string{"method": "initialized"})
			encoder.Encode(map[string]any{"id": listed, "method": "hooks/list", "params": struct{}{}})
		case answer.ID == listed:
			var hooks []codexHook
			for _, place := range answer.Result.Data {
				hooks = append(hooks, place.Hooks...)
			}
			return stateOfHooks(hooks), nil
		}
	}
}

type codexHook struct {
	Plugin  string `json:"pluginId"`
	Enabled bool   `json:"enabled"`
	Trust   string `json:"trustStatus"`
}

func stateOfHooks(hooks []codexHook) hookState {
	own := slices.DeleteFunc(hooks, func(hook codexHook) bool { return hook.Plugin != plugin })
	switch {
	case len(own) == 0:
		return hooksNotLoaded
	case slices.ContainsFunc(own, func(hook codexHook) bool {
		return !hook.Enabled || hook.Trust != "trusted" && hook.Trust != "managed"
	}):
		return hooksSkipped
	}
	return hooksRun
}
