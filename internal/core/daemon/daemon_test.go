package daemon

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The test binary is also the server that Start runs: "<binary> serve --port N [stubborn]".
func TestMain(m *testing.M) {
	if len(os.Args) > 3 && os.Args[1] == "serve" {
		term := make(chan os.Signal, 1)
		signal.Notify(term, syscall.SIGTERM)
		requests := StopRequests("daemon")
		ln, err := net.Listen("tcp", "127.0.0.1:"+os.Args[3])
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		defer ln.Close()
		fmt.Println("serving")
		select {
		case <-term:
		case <-requests:
		case <-time.After(time.Minute): // never outlive a failed test for long
		}
		if len(os.Args) > 4 {
			time.Sleep(time.Minute)
		}
		fmt.Println("clean exit")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestStartStop(t *testing.T) {
	d := &Daemon{Name: "daemon", ReadyTimeout: 20 * time.Second, Dir: t.TempDir()}
	port := freePort(t)
	if code := d.Start(port, nil, "url"); code != 0 {
		t.Fatalf("start: %d", code)
	}
	defer d.Stop()
	if code := d.Status(port, "url"); code != 0 {
		t.Fatalf("status: %d", code)
	}
	pid := d.pid()
	if code := d.Start(port, nil, "url"); code != 0 || d.pid() != pid {
		t.Fatalf("second start: %d", code)
	}
	if code := d.Stop(); code != 0 || PortOpen(port) {
		t.Fatalf("stop: %d", code)
	}
	if code := d.Status(port, "url"); code != 3 {
		t.Fatalf("status after stop: %d", code)
	}
	if log := d.Tail(10); !strings.Contains(log, "clean exit") {
		t.Fatalf("the server was killed, not asked to stop:\n%s", log)
	}
}

func TestStopKillsAStuckServer(t *testing.T) {
	d := &Daemon{Name: "daemon", ReadyTimeout: 20 * time.Second, Dir: t.TempDir()}
	port := freePort(t)
	if code := d.Start(port, []string{"stubborn"}, "url"); code != 0 {
		t.Fatalf("start: %d", code)
	}
	if err := stopServer(d.Name, d.pid(), time.Second); err != nil {
		t.Fatal(err)
	}
	for i := 0; PortOpen(port); i++ {
		if i > 50 {
			t.Fatal("still running")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestAnotherProcessIsNotOurServer(t *testing.T) {
	d := &Daemon{Name: "daemon", Dir: t.TempDir()}
	if err := os.WriteFile(d.pidFile(), []byte(fmt.Sprint(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	if pid := d.pid(); pid != 0 {
		t.Fatalf("a reused pid was taken for the server: %d", pid)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestFollowFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	if err := os.WriteFile(path, []byte("old line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() { done <- followFile(path, &out, stop) }()
	time.Sleep(200 * time.Millisecond) // let it reach the end
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(f, "new line")
	f.Close()
	for i := 0; i < 50 && out.String() == ""; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	close(stop)
	if err := <-done; err != nil || out.String() != "new line\n" {
		t.Fatalf("%q %v", out.String(), err)
	}
}
