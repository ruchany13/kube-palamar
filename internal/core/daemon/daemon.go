// Package daemon runs a local web UI in the background: start / stop / restart / status / logs.
//
// The server is started as a detached child (its own session) running "<binary> serve ...", with output
// appended to a log file; a pid file records it. Stop signals the child's process group.
package daemon

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/config"
)

type Daemon struct {
	Name         string
	ReadyTimeout time.Duration
	Dir          string
}

func New(name string, ready time.Duration) *Daemon {
	return &Daemon{Name: name, ReadyTimeout: ready, Dir: config.StateDir(name)}
}

func (d *Daemon) pidFile() string { return filepath.Join(d.Dir, d.Name+".pid") }

// LogFile is where the background server writes its output.
func (d *Daemon) LogFile() string { return filepath.Join(d.Dir, d.Name+".log") }

// PortOpen reports whether something listens on 127.0.0.1:port.
func PortOpen(port int) bool {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 300*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func (d *Daemon) pid() int {
	data, err := os.ReadFile(d.pidFile())
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	if err != nil {
		return 0
	}
	// Guard against pid reuse: the process must still be our server.
	if cmd := string(out); strings.Contains(cmd, d.Name) && strings.Contains(cmd, " serve") {
		return pid
	}
	return 0
}

// Start runs "<this binary> serve --port N args..." in the background and waits until the port opens.
func (d *Daemon) Start(port int, args []string, url string) int {
	if pid := d.pid(); pid != 0 {
		fmt.Printf("%s is already running (pid %d): %s\n", d.Name, pid, url)
		return 0
	}
	if PortOpen(port) {
		fmt.Fprintf(os.Stderr, "Port %d is in use by another process; stop it or pass --port.\n", port)
		return 1
	}
	if err := os.MkdirAll(d.Dir, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	log, err := os.OpenFile(d.LogFile(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer log.Close()
	fmt.Fprintf(log, "\n--- %s start ---\n", time.Now().Format("2006-01-02 15:04:05"))
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	cmd := exec.Command(exe, append([]string{"serve", "--port", strconv.Itoa(port)}, args...)...)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.Dir, _ = os.UserHomeDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	pid := cmd.Process.Pid
	_ = os.WriteFile(d.pidFile(), []byte(strconv.Itoa(pid)), 0o600)
	fmt.Printf("Starting %s (pid %d)…\n", d.Name, pid)
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.Now().Add(d.ReadyTimeout)
	for time.Now().Before(deadline) {
		select {
		case err := <-exited:
			os.Remove(d.pidFile())
			fmt.Fprintf(os.Stderr, "%s exited while starting (%v). Last log lines:\n%s\n", d.Name, err, d.Tail(20))
			return 1
		case <-time.After(500 * time.Millisecond):
		}
		if PortOpen(port) {
			fmt.Printf("%s is running: %s\nLog: %s\n", d.Name, url, d.LogFile())
			return 0
		}
	}
	fmt.Fprintf(os.Stderr, "%s did not open port %d within %s; see %s\n", d.Name, port, d.ReadyTimeout, d.LogFile())
	return 1
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func (d *Daemon) Stop() int {
	pid := d.pid()
	if pid == 0 {
		os.Remove(d.pidFile())
		fmt.Printf("%s is not running.\n", d.Name)
		return 0
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	stopped := false
	for i := 0; i < 40; i++ {
		if !alive(pid) {
			stopped = true
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !stopped {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
	os.Remove(d.pidFile())
	fmt.Printf("%s stopped.\n", d.Name)
	return 0
}

func (d *Daemon) Status(port int, url string) int {
	pid := d.pid()
	switch {
	case pid != 0 && PortOpen(port):
		fmt.Printf("%s is running (pid %d): %s\n", d.Name, pid, url)
		return 0
	case pid != 0:
		fmt.Printf("%s is starting (pid %d), port %d is not open yet. Log: %s\n", d.Name, pid, port, d.LogFile())
		return 0
	}
	fmt.Printf("%s is not running.\n", d.Name)
	return 3
}

func (d *Daemon) Logs(follow bool) int {
	if _, err := os.Stat(d.LogFile()); err != nil {
		fmt.Println("No log file yet.")
		return 0
	}
	if follow {
		tail, err := exec.LookPath("tail")
		if err == nil {
			_ = syscall.Exec(tail, []string{"tail", "-n", "50", "-f", d.LogFile()}, os.Environ())
		}
	}
	fmt.Println(d.Tail(50))
	return 0
}

// Tail returns the last n lines of the log file.
func (d *Daemon) Tail(n int) string {
	data, err := os.ReadFile(d.LogFile())
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
