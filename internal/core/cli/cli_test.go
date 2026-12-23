package cli

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/daemon"
	"github.com/ruchany13/kube-palamar/internal/core/service"
)

// fakeLaunchd pretends to be launchctl: bootstrap starts a listener on the port in the plist.
type fakeLaunchd struct {
	mu    sync.Mutex
	m     *service.Manager
	ln    net.Listener
	calls []string
}

func (f *fakeLaunchd) run(name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, cmd)
	switch {
	case strings.HasPrefix(cmd, "launchctl bootstrap"), strings.HasPrefix(cmd, "launchctl kickstart"):
		if f.ln == nil {
			ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", f.m.Port("hfm")))
			if err != nil {
				return err.Error(), err
			}
			f.ln = ln
		}
	case strings.HasPrefix(cmd, "launchctl bootout"):
		if f.ln != nil {
			f.ln.Close()
			f.ln = nil
		}
	case strings.HasPrefix(cmd, "launchctl print"):
		if f.ln != nil {
			return "state = running", nil
		}
		return "", fmt.Errorf("not loaded")
	}
	return "", nil
}

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestServiceLifecycleAndPortChoice(t *testing.T) {
	home := t.TempDir()
	m := &service.Manager{OS: "darwin", Home: home, UID: 501, Config: filepath.Join(home, ".config")}
	f := &fakeLaunchd{m: m}
	m.Run = f.run
	defer func() {
		if f.ln != nil {
			f.ln.Close()
		}
	}()
	executable = func() (string, error) { return "/usr/local/bin/hfm", nil }
	defer func() { executable = os.Executable }()

	d := &daemon.Daemon{Name: "hfm", ReadyTimeout: 3 * time.Second, Dir: filepath.Join(home, "state")}
	spec := Spec{Prog: "hfm", Title: "Helmfile Manager", Daemon: d, DefaultPort: 1, Service: m,
		ServeArgs: func() []string { return []string{"--concurrency", "4"} },
		Build:     func() (http.Handler, error) { return http.NotFoundHandler(), nil }}

	if code := Main(spec, []string{"service"}); code != 2 {
		t.Fatalf("service without subcommand: %d", code)
	}
	port := freePort(t)
	if code := Main(spec, []string{"service", "install", "--port", fmt.Sprint(port)}); code != 0 {
		t.Fatalf("install: %d %v", code, f.calls)
	}
	plist, _ := os.ReadFile(m.Path("hfm"))
	for _, want := range []string{"<string>/usr/local/bin/hfm</string>", "<string>serve</string>",
		fmt.Sprintf("<string>%d</string>", port), "<string>--concurrency</string>"} {
		if !strings.Contains(string(plist), want) {
			t.Fatalf("plist lacks %s:\n%s", want, plist)
		}
	}

	// Other commands use the service's port, not the default.
	if code := Main(spec, []string{"status"}); code != 0 {
		t.Fatalf("status: %d", code)
	}
	if code := Main(spec, []string{"start"}); code != 0 {
		t.Fatalf("start with service: %d", code)
	}
	if code := Main(spec, []string{"stop"}); code != 1 {
		t.Fatalf("stop must refuse while the service owns the server: %d", code)
	}
	if code := Main(spec, []string{"restart"}); code != 0 {
		t.Fatalf("restart: %d", code)
	}

	// Reinstall on the same port is allowed; a port taken by someone else is not.
	if code := Main(spec, []string{"service", "install", "--port", fmt.Sprint(port)}); code != 0 {
		t.Fatalf("reinstall: %d", code)
	}
	busy, _ := net.Listen("tcp", "127.0.0.1:0")
	defer busy.Close()
	if code := Main(spec, []string{"service", "install", "--port", fmt.Sprint(busy.Addr().(*net.TCPAddr).Port)}); code != 1 {
		t.Fatalf("busy port: %d", code)
	}

	if code := Main(spec, []string{"service", "uninstall"}); code != 0 || m.Installed("hfm") {
		t.Fatalf("uninstall: %d", code)
	}
	if code := Main(spec, []string{"service", "restart"}); code != 1 {
		t.Fatalf("restart without service: %d", code)
	}
}

func TestGoRunBinaryIsRefused(t *testing.T) {
	home := t.TempDir()
	m := &service.Manager{OS: "darwin", Home: home, UID: 501, Run: func(string, ...string) (string, error) { return "", nil }}
	executable = func() (string, error) { return "/tmp/go-build123/b001/exe/hfm", nil }
	defer func() { executable = os.Executable }()
	d := &daemon.Daemon{Name: "hfm", ReadyTimeout: time.Second, Dir: filepath.Join(home, "state")}
	spec := Spec{Prog: "hfm", Daemon: d, DefaultPort: freePort(t), Service: m}
	if code := Main(spec, []string{"service", "install"}); code != 1 || m.Installed("hfm") {
		t.Fatalf("go run binary: %d", code)
	}
}

func TestExtraCommand(t *testing.T) {
	home := t.TempDir()
	got := ""
	s := Spec{Prog: "x", DefaultPort: 4000, Service: &service.Manager{OS: "darwin", Home: home, Config: home},
		Commands: []Command{{Name: "extra", Run: func(url string) int { got = url; return 7 }}}}
	for _, args := range [][]string{{"extra", "--port", "4001"}, {"--port", "4001", "extra"}} {
		got = ""
		if code := Main(s, args); code != 7 || got != "http://127.0.0.1:4001/" {
			t.Errorf("%v: code %d, url %q", args, code, got)
		}
	}
	s.Commands = nil
	if code := Main(s, []string{"extra"}); code != 2 {
		t.Errorf("a tool without the command: code %d", code)
	}
}
