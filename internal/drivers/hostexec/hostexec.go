// Package hostexec runs commands on the host the editor is running on.
//
// Loom is meant to run on the machine it manages -- on the Proxmox node itself,
// as root -- so the infrastructure drivers shell out to the local CLI tools
// rather than authenticating against a remote API. That removes API tokens from
// the picture entirely, which is one less secret to store in a graph file.
package hostexec

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// DefaultTimeout bounds any single command. Infrastructure calls that hang
// would otherwise wedge a run with no way to tell what it is waiting for.
const DefaultTimeout = 60 * time.Second

// CommandError is a failed command, carrying everything it wrote to stderr.
//
// Error() gives the first line, which is the whole story for the CLI tools most
// drivers wrap. Interpreters are the exception: a Python traceback puts the
// useful part last, so script errors reach for Stderr instead. Keeping both on
// one type lets each caller take what it needs without a second exec API.
type CommandError struct {
	Name   string
	Stderr string
	Err    error
}

func (e *CommandError) Error() string {
	if msg := strings.TrimSpace(e.Stderr); msg != "" {
		return e.Name + ": " + firstLine(msg)
	}
	return e.Name + ": " + e.Err.Error()
}

func (e *CommandError) Unwrap() error { return e.Err }

// Run executes a command and returns its trimmed stdout.
//
// A failing command's stderr is folded into the error, because "exit status 1"
// on its own tells the user nothing about what their graph just did wrong.
func Run(ctx context.Context, name string, args ...string) (string, error) {
	return RunTimeout(ctx, DefaultTimeout, name, args...)
}

// RunTimeout is Run with an explicit timeout.
func RunTimeout(ctx context.Context, timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			// Some tools report their failure on stdout; better that than
			// nothing but an exit status.
			msg = out
		}
		return out, &CommandError{Name: name, Stderr: msg, Err: err}
	}
	return out, nil
}

// RunJSON executes a command and decodes its stdout into v.
func RunJSON(ctx context.Context, v any, name string, args ...string) error {
	out, err := Run(ctx, name, args...)
	if err != nil {
		return err
	}
	if out == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(out), v); err != nil {
		return fmt.Errorf("%s: unexpected output: %w", name, err)
	}
	return nil
}

// Available reports whether a command exists on this host.
func Available(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
