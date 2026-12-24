package setup

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestTheTimeLimitEndsAProgramAndItsChildren(t *testing.T) {
	directory := t.TempDir()
	program, child := filepath.Join(directory, "program"), filepath.Join(directory, "child")
	script := "#!/bin/sh\nsleep 30 &\necho $! > " + child + "\nwait\n"
	if err := os.WriteFile(program, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	started := time.Now()

	_, err := runProgram(t.Context(), time.Second, program)

	if err == nil || !strings.Contains(err.Error(), "no answer after 1 seconds") || time.Since(started) > 10*time.Second {
		t.Errorf("the program ended after %v with %v", time.Since(started), err)
	}
	content, err := os.ReadFile(child)
	if err != nil {
		t.Fatal(err)
	}
	id, err := strconv.Atoi(strings.TrimSpace(string(content)))
	if err != nil {
		t.Fatal(err)
	}
	for syscall.Kill(id, 0) == nil {
		if time.Since(started) > 10*time.Second {
			t.Fatal("the child is still running")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAProgramIsNotWaitedForWhenItsChildKeepsTheOutputOpen(t *testing.T) {
	program := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nsleep 15 &\necho v1.0.0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	started := time.Now()

	output, err := runProgram(t.Context(), time.Minute, program)

	if output != "v1.0.0" || err != nil || time.Since(started) > 10*time.Second {
		t.Errorf("the program answered %q, %v after %v", output, err, time.Since(started))
	}
}
