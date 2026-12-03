package executor

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
)

type ExecutionResult struct {
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
	Error    string `json:"error,omitempty"`
}

func ExecuteShell(command string, timeout time.Duration) *ExecutionResult {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	// A login shell loads the user's profile (PATH with ~/.local/bin, etc.),
	// which a systemd user service does not have.
	shell, args := "sh", []string{"-c", command}
	if _, err := exec.LookPath("bash"); err == nil {
		shell, args = "bash", []string{"-lc", command}
	}
	cmd := exec.CommandContext(ctx, shell, args...)
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	cmd.Stdin = nil

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()

	exitCode := 0
	errMsg := ""

	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			exitCode = -1
			errMsg = fmt.Sprintf("Command timed out after %v", timeout)
		} else if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
			errMsg = stderr.String()
		} else {
			exitCode = 1
			errMsg = err.Error()
		}
	}

	outStr := stdout.String()
	if errMsg == "" && stderr.Len() > 0 {
		errMsg = stderr.String()
	}

	return &ExecutionResult{
		ExitCode: exitCode,
		Output:   outStr,
		Error:    errMsg,
	}
}
