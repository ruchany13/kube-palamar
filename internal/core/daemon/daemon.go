// Package daemon runs a local web UI in the background: start / stop / restart / status / logs.
//
// The server is started as a detached child (its own session) running "<binary> serve ...", with output
// appended to a log file; a pid file records it. Stop asks it to exit (a signal to its process group, or an
// event on Windows) and kills it when it does not.
package daemon

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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
	if !isServer(d.Name, pid) {
		return 0
	}
	return pid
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
	detach(cmd)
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

func (d *Daemon) Stop() int {
	pid := d.pid()
	if pid == 0 {
		os.Remove(d.pidFile())
		fmt.Printf("%s is not running.\n", d.Name)
		return 0
	}
	if err := stopServer(d.Name, pid, 10*time.Second); err != nil {
		fmt.Fprintf(os.Stderr, "Could not stop %s (pid %d): %v\n", d.Name, pid, err)
		return 1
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
	fmt.Println(d.Tail(50))
	if follow {
		if err := followFile(d.LogFile(), os.Stdout, nil); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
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

// followFile copies what is appended to path to w, like tail -f, until stop closes. A file that got
// shorter was truncated and is read from the start.
func followFile(path string, w io.Writer, stop <-chan struct{}) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	pos, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	for {
		if info, err := f.Stat(); err == nil && info.Size() < pos {
			if pos, err = f.Seek(0, io.SeekStart); err != nil {
				return err
			}
		}
		n, err := io.Copy(w, f)
		if err != nil {
			return err
		}
		pos += n
		select {
		case <-stop:
			return nil
		case <-time.After(300 * time.Millisecond):
		}
	}
}
