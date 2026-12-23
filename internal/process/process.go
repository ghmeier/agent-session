package process

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type Process struct {
	ID     int
	Parent int
	Name   string
}

type Table map[int]Process

var shells = []string{"sh", "bash", "dash", "zsh", "fish", "ksh", "env", "timeout"}

func Running() (Table, error) {
	output, err := exec.Command("ps", "-axo", "pid=,ppid=,comm=").Output()
	if err != nil {
		return nil, err
	}
	return parse(string(output)), nil
}

func parse(output string) Table {
	table := Table{}
	for line := range strings.Lines(output) {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		id, idError := strconv.Atoi(fields[0])
		parent, parentError := strconv.Atoi(fields[1])
		if idError != nil || parentError != nil {
			continue
		}
		name := filepath.Base(strings.TrimPrefix(strings.Join(fields[2:], " "), "-"))
		table[id] = Process{ID: id, Parent: parent, Name: name}
	}
	return table
}

func (table Table) Ancestors(id int) []Process {
	var ancestors []Process
	seen := map[int]bool{id: true}
	for current := table[id].Parent; current > 1 && !seen[current]; current = table[current].Parent {
		found, exists := table[current]
		if !exists {
			break
		}
		seen[current] = true
		ancestors = append(ancestors, found)
	}
	return ancestors
}

func (table Table) Agent() Process {
	for _, ancestor := range table.Ancestors(os.Getpid()) {
		if !slices.Contains(shells, ancestor.Name) {
			return ancestor
		}
	}
	return Process{}
}
