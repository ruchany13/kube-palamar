//go:build !windows

package daemon

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// detach puts the server in its own session, so it outlives the terminal.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// isServer guards against pid reuse: the process must still be our server.
func isServer(name string, pid int) bool {
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	if err != nil {
		return false
	}
	cmd := string(out)
	return strings.Contains(cmd, name) && strings.Contains(cmd, " serve")
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// stopServer signals the server's process group, and kills it when it does not exit within wait.
func stopServer(_ string, pid int, wait time.Duration) error {
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		if !alive(pid) {
			return nil
		}
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	return nil
}

// StopRequests is nil here: `stop` sends SIGTERM.
func StopRequests(string) <-chan struct{} { return nil }
