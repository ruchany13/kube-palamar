package service

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type recorder struct {
	mu    sync.Mutex
	calls []string
	reply map[string]string // command prefix -> output
	fail  map[string]bool   // command prefix -> error
}

func (r *recorder) run(name string, args ...string) (string, error) {
	cmd := strings.Join(append([]string{name}, args...), " ")
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, cmd)
	for p, failing := range r.fail {
		if failing && strings.HasPrefix(cmd, p) {
			return "boom", errors.New("exit 1")
		}
	}
	for p, out := range r.reply {
		if strings.HasPrefix(cmd, p) {
			return out, nil
		}
	}
	return "", nil
}

func manager(t *testing.T, goos string) (*Manager, *recorder) {
	t.Helper()
	home := t.TempDir()
	r := &recorder{reply: map[string]string{}, fail: map[string]bool{}}
	return &Manager{OS: goos, Home: home, UID: 501, Config: filepath.Join(home, ".config"), Run: r.run}, r
}

func unit(home string) Unit {
	return Unit{Name: "hfm", Exe: "/usr/local/bin/hfm", WorkDir: home, LogFile: filepath.ToSlash(filepath.Join(home, "state", "hfm.log")),
		Args: []string{"serve", "--port", "9100", "--file", "/src/my infra/helmfile.yaml"},
		Env:  map[string]string{"PATH": "/opt/homebrew/bin:/usr/bin", "KUBECONFIG": "/k/a & b"}}
}

func TestPlistEscapesAndKeepsPort(t *testing.T) {
	p := Plist("io.github.ruchany13.palamar.hfm", unit("/home/u"))
	for _, want := range []string{
		"<string>/usr/local/bin/hfm</string>", "<string>--port</string>\n    <string>9100</string>",
		"<string>/src/my infra/helmfile.yaml</string>", "<key>KUBECONFIG</key>\n    <string>/k/a &amp; b</string>",
		"<key>RunAtLoad</key>", "<string>/home/u/state/hfm.log</string>",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("plist lacks %q:\n%s", want, p)
		}
	}
}

func TestSystemdUnitQuotes(t *testing.T) {
	u := SystemdUnit(unit("/home/u"))
	for _, want := range []string{
		`ExecStart=/usr/local/bin/hfm serve --port 9100 --file "/src/my infra/helmfile.yaml"`,
		`Environment="KUBECONFIG=/k/a & b"`, "Environment=PATH=/opt/homebrew/bin:/usr/bin",
		"StandardOutput=append:/home/u/state/hfm.log", "Restart=on-failure", "WantedBy=default.target",
	} {
		if !strings.Contains(u, want) {
			t.Fatalf("unit lacks %q:\n%s", want, u)
		}
	}
	if got := systemdQuote(`50% $HOME "x"`); got != `"50%% $$HOME \"x\""` {
		t.Fatal(got)
	}
}

func TestInstallUninstallDarwin(t *testing.T) {
	m, r := manager(t, "darwin")
	if err := m.Install(unit(m.Home)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(m.Home, "Library", "LaunchAgents", "io.github.ruchany13.palamar.hfm.plist")
	if !m.Installed("hfm") || m.Path("hfm") != path || m.Port("hfm") != 9100 {
		t.Fatalf("installed=%v path=%s port=%d", m.Installed("hfm"), m.Path("hfm"), m.Port("hfm"))
	}
	want := []string{"launchctl bootout gui/501/io.github.ruchany13.palamar.hfm", "launchctl bootstrap gui/501 " + path}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls: %v", r.calls)
	}
	if _, err := os.Stat(filepath.Join(m.Home, "state")); err != nil {
		t.Fatal("log directory must exist before launchd opens the log")
	}

	r.reply["launchctl print"] = "state = running\npid = 42"
	if !m.Running("hfm") {
		t.Fatal("running")
	}
	r.calls = nil
	if err := m.Restart("hfm"); err != nil || r.calls[0] != "launchctl kickstart -k gui/501/io.github.ruchany13.palamar.hfm" {
		t.Fatalf("%v %v", err, r.calls)
	}
	if err := m.Uninstall("hfm"); err != nil || m.Installed("hfm") {
		t.Fatalf("uninstall: %v", err)
	}
}

func TestInstallLinuxAndErrors(t *testing.T) {
	m, r := manager(t, "linux")
	if err := m.Install(unit(m.Home)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(m.Home, ".config", "systemd", "user", "palamar-hfm.service")
	if m.Path("hfm") != path || m.Port("hfm") != 9100 {
		t.Fatalf("path=%s port=%d", m.Path("hfm"), m.Port("hfm"))
	}
	want := []string{"systemctl --user daemon-reload", "systemctl --user enable palamar-hfm.service",
		"systemctl --user restart palamar-hfm.service"}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls: %v", r.calls)
	}
	r.reply["systemctl --user is-active"] = "active"
	if !m.Running("hfm") {
		t.Fatal("running")
	}
	r.fail["systemctl --user restart"] = true
	if err := m.Restart("hfm"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("restart error should carry the output: %v", err)
	}
	if err := m.Uninstall("hfm"); err != nil || m.Installed("hfm") {
		t.Fatal(err)
	}

	w, _ := manager(t, "windows")
	if err := w.Install(unit(w.Home)); !errors.Is(err, ErrUnsupported) || w.Installed("hfm") {
		t.Fatalf("windows: %v", err)
	}
}

func TestCaptureEnv(t *testing.T) {
	t.Setenv("PATH", "/a:/b")
	t.Setenv("HFM_FILE", "/x.yaml")
	t.Setenv("KVM_PORT", "1")
	t.Setenv("SECRET_TOKEN", "nope")
	env := CaptureEnv("HFM_")
	if env["PATH"] != "/a:/b" || env["HFM_FILE"] != "/x.yaml" {
		t.Fatalf("%v", env)
	}
	if _, ok := env["KVM_PORT"]; ok {
		t.Fatal("other tool's variables must not leak in")
	}
	if _, ok := env["SECRET_TOKEN"]; ok {
		t.Fatal("unrelated variables must not be captured")
	}
}
