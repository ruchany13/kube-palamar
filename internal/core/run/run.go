// Package run executes external CLIs (helmfile, helm, kubectl) without a shell.
package run

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// StripANSI removes terminal color/control sequences.
func StripANSI(s string) string { return ansiRE.ReplaceAllString(s, "") }

// Process is a started command that can be asked to stop.
type Process interface{ Terminate() }

// Result of Run. Parse Stdout only: tools print warnings on stderr.
type Result struct {
	Code   int
	Stdout string
	Stderr string
}

// Output is stdout followed by stderr, for messages.
func (r Result) Output() string { return r.Stdout + r.Stderr }

// Runner runs commands. Tests replace it with a fake.
type Runner interface {
	// Run waits for the command.
	Run(cmd []string, cwd string, timeout time.Duration) Result
	// Stream calls onLine for every output line (stdout and stderr merged) and returns the exit code.
	Stream(cmd []string, cwd string, onLine func(string), onStart func(Process)) int
}

// Exec is the real Runner.
type Exec struct{ Env []string }

// New returns a Runner with the current environment plus extra variables.
func New(extra map[string]string) *Exec {
	env := os.Environ()
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return &Exec{Env: env}
}

func (e *Exec) command(ctx context.Context, cmd []string, cwd string) *exec.Cmd {
	c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
	c.Dir = cwd
	c.Env = e.Env
	return c
}

func (e *Exec) Run(cmd []string, cwd string, timeout time.Duration) Result {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := e.command(ctx, cmd, cwd)
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	p := newProc(c)
	defer p.close()
	err := c.Start()
	if err == nil {
		p.started(c)
		err = c.Wait()
	}
	if errors.Is(err, exec.ErrNotFound) {
		return Result{Code: 127, Stderr: cmd[0] + " not found."}
	}
	if ctx.Err() == context.DeadlineExceeded {
		return Result{Code: 124, Stderr: fmt.Sprintf("Timed out (%ds): %s", int(timeout.Seconds()), CommandText(cmd))}
	}
	return Result{Code: exitCode(err), Stdout: StripANSI(stdout.String()), Stderr: StripANSI(stderr.String())}
}

func (e *Exec) Stream(cmd []string, cwd string, onLine func(string), onStart func(Process)) int {
	c := e.command(context.Background(), cmd, cwd)
	pr, pw := io.Pipe()
	c.Stdout, c.Stderr = pw, pw
	p := newProc(c)
	defer p.close()
	if err := c.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			onLine(cmd[0] + " not found.")
			return 127
		}
		onLine(err.Error())
		return 127
	}
	p.started(c)
	if onStart != nil {
		onStart(p)
	}
	done := make(chan error, 1)
	go func() {
		err := c.Wait()
		pw.Close()
		done <- err
	}()
	sc := bufio.NewScanner(pr)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		onLine(StripANSI(sc.Text()))
	}
	_, _ = io.Copy(io.Discard, pr)
	return exitCode(<-done)
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if code := ee.ExitCode(); code >= 0 {
			return code
		}
		return -1 // killed by a signal
	}
	return 1
}

var safeArg = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// CommandText renders a command for logs (POSIX shell quoting).
func CommandText(cmd []string) string {
	parts := make([]string, len(cmd))
	for i, a := range cmd {
		if safeArg.MatchString(a) {
			parts[i] = a
		} else {
			parts[i] = "'" + strings.ReplaceAll(a, "'", `'"'"'`) + "'"
		}
	}
	return strings.Join(parts, " ")
}
