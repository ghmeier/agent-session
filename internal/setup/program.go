package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const outputDelay = time.Second

var errInterrupted = errors.New("interrupted")

func runProgram(ctx context.Context, timeout time.Duration, program string, arguments ...string) (string, error) {
	// The program's process group is its own, so the terminal does not interrupt it.
	interruptible, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	limited, cancel := context.WithTimeout(interruptible, timeout)
	defer cancel()

	var output, problems bytes.Buffer
	command := exec.CommandContext(limited, program, arguments...)
	command.Stdout, command.Stderr = &output, &problems
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = outputDelay

	err := command.Run()
	if err == nil || errors.Is(err, exec.ErrWaitDelay) {
		return strings.TrimSpace(output.String()), nil
	}
	if interruptible.Err() != nil {
		return "", errInterrupted
	}
	reason := strings.Join(strings.Fields(output.String()+"\n"+problems.String()), " ")
	if limited.Err() != nil {
		reason = fmt.Sprintf("no answer after %v seconds", timeout.Seconds())
	} else if reason == "" {
		reason = err.Error()
	}
	return "", fmt.Errorf("%s %s failed: %s", filepath.Base(program), strings.Join(arguments, " "), reason)
}
