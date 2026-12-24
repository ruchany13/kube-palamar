//go:build !windows

package run

import (
	"os"
	"os/exec"
	"syscall"
)

// proc is a running command.
type proc struct{ p *os.Process }

func newProc(*exec.Cmd) *proc { return &proc{} }

func (p *proc) started(c *exec.Cmd) { p.p = c.Process }

func (p *proc) close() {}

// Terminate asks the command to exit.
func (p *proc) Terminate() { _ = p.p.Signal(syscall.SIGTERM) }
