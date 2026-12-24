// Package service installs a tool as a per-user background service that starts at login and restarts
// when it crashes: a launchd LaunchAgent on macOS, a systemd user unit on Linux.
//
// The service runs "<binary> serve --port N ..." and appends its output to the same log file as
// `<tool> start`, so `<tool> logs` works for both.
package service

import (
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// ErrUnsupported is returned on systems without launchd or systemd support here.
var ErrUnsupported = errors.New("background services are supported on macOS (launchd) and Linux (systemd); on Windows use `start`")

// Unit describes the service to install.
type Unit struct {
	Name    string            // tool name, e.g. "hfm"
	Exe     string            // absolute path of the binary
	Args    []string          // e.g. serve --port 8766 --file /abs/helmfile.yaml
	Env     map[string]string // environment of the service (PATH, KUBECONFIG, ...)
	LogFile string
	WorkDir string
}

// Manager installs and controls services. Its fields are replaceable in tests.
type Manager struct {
	OS     string // runtime.GOOS
	Home   string
	UID    int
	Config string // XDG config dir (Linux), default ~/.config
	// Run executes a command and returns its combined output.
	Run func(name string, args ...string) (string, error)
}

// New returns a Manager for this machine.
func New() *Manager {
	home, _ := os.UserHomeDir()
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		cfg = filepath.Join(home, ".config")
	}
	return &Manager{OS: runtime.GOOS, Home: home, UID: os.Getuid(), Config: cfg, Run: func(name string, args ...string) (string, error) {
		out, err := exec.Command(name, args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}}
}

// Label is the launchd label / systemd unit name of a tool.
func (m *Manager) Label(name string) string {
	if m.OS == "darwin" {
		return "io.github.ruchany13.palamar." + name
	}
	return "palamar-" + name + ".service"
}

// Path of the service file.
func (m *Manager) Path(name string) string {
	if m.OS == "darwin" {
		return filepath.Join(m.Home, "Library", "LaunchAgents", m.Label(name)+".plist")
	}
	return filepath.Join(m.Config, "systemd", "user", m.Label(name))
}

// Supported returns ErrUnsupported where services cannot be installed.
func (m *Manager) Supported() error {
	if m.OS != "darwin" && m.OS != "linux" {
		return ErrUnsupported
	}
	return nil
}

// Installed reports whether the service file exists.
func (m *Manager) Installed(name string) bool {
	if m.Supported() != nil {
		return false
	}
	_, err := os.Stat(m.Path(name))
	return err == nil
}

var portRE = regexp.MustCompile(`--port(?:</string>\s*<string>|\s+)(\d+)`)

// Port reads the port from the installed service file (0 if unknown).
func (m *Manager) Port(name string) int {
	data, err := os.ReadFile(m.Path(name))
	if err != nil {
		return 0
	}
	if g := portRE.FindSubmatch(data); g != nil {
		p, _ := strconv.Atoi(string(g[1]))
		return p
	}
	return 0
}

func (m *Manager) domain() string { return fmt.Sprintf("gui/%d", m.UID) }

func (m *Manager) run(name string, args ...string) error {
	out, err := m.Run(name, args...)
	if err != nil {
		if out != "" {
			return fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), out)
		}
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

// Install writes the service file and (re)starts the service.
func (m *Manager) Install(u Unit) error {
	if err := m.Supported(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(u.LogFile), 0o700); err != nil {
		return err
	}
	path := m.Path(u.Name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if m.OS == "darwin" {
		// Replace a loaded older definition; an error only means it was not loaded.
		_, _ = m.Run("launchctl", "bootout", m.domain()+"/"+m.Label(u.Name))
		if err := os.WriteFile(path, []byte(Plist(m.Label(u.Name), u)), 0o644); err != nil {
			return err
		}
		return m.run("launchctl", "bootstrap", m.domain(), path)
	}
	if err := os.WriteFile(path, []byte(SystemdUnit(u)), 0o644); err != nil {
		return err
	}
	if err := m.run("systemctl", "--user", "daemon-reload"); err != nil {
		return err
	}
	if err := m.run("systemctl", "--user", "enable", m.Label(u.Name)); err != nil {
		return err
	}
	return m.run("systemctl", "--user", "restart", m.Label(u.Name))
}

// Uninstall stops the service and removes its file.
func (m *Manager) Uninstall(name string) error {
	if err := m.Supported(); err != nil {
		return err
	}
	if m.OS == "darwin" {
		_, _ = m.Run("launchctl", "bootout", m.domain()+"/"+m.Label(name))
	} else {
		_, _ = m.Run("systemctl", "--user", "disable", "--now", m.Label(name))
	}
	if err := os.Remove(m.Path(name)); err != nil && !os.IsNotExist(err) {
		return err
	}
	if m.OS == "linux" {
		_, _ = m.Run("systemctl", "--user", "daemon-reload")
	}
	return nil
}

// Restart restarts the service, e.g. after the binary was upgraded.
func (m *Manager) Restart(name string) error {
	if err := m.Supported(); err != nil {
		return err
	}
	if m.OS == "darwin" {
		return m.run("launchctl", "kickstart", "-k", m.domain()+"/"+m.Label(name))
	}
	return m.run("systemctl", "--user", "restart", m.Label(name))
}

// Running reports whether the service manager says the service runs.
func (m *Manager) Running(name string) bool {
	if m.Supported() != nil {
		return false
	}
	if m.OS == "darwin" {
		out, err := m.Run("launchctl", "print", m.domain()+"/"+m.Label(name))
		return err == nil && strings.Contains(out, "state = running")
	}
	out, err := m.Run("systemctl", "--user", "is-active", m.Label(name))
	return err == nil && out == "active"
}

// CaptureEnv picks the environment the service needs from the installing shell: launchd and systemd
// start services with a minimal PATH, so helm, helmfile, kubectl and az would not be found otherwise.
func CaptureEnv(prefixes ...string) map[string]string {
	keep := map[string]bool{"PATH": true, "KUBECONFIG": true, "AZURE_CONFIG_DIR": true, "HELM_CONFIG_HOME": true,
		"HELM_CACHE_HOME": true, "HELM_DATA_HOME": true, "PALAMAR_CONFIG_DIR": true, "PALAMAR_CONFIG": true, "OPS_CONFIG": true, "XDG_CONFIG_HOME": true,
		"XDG_STATE_HOME": true, "XDG_CACHE_HOME": true}
	out := map[string]string{}
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || v == "" {
			continue
		}
		match := keep[k]
		for _, p := range prefixes {
			match = match || strings.HasPrefix(k, p)
		}
		if match {
			out[k] = v
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Plist renders a launchd LaunchAgent.
func Plist(label string, u Unit) string {
	e := html.EscapeString
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + e(label) + `</string>
  <key>ProgramArguments</key>
  <array>
`)
	for _, a := range append([]string{u.Exe}, u.Args...) {
		b.WriteString("    <string>" + e(a) + "</string>\n")
	}
	b.WriteString("  </array>\n")
	if len(u.Env) > 0 {
		b.WriteString("  <key>EnvironmentVariables</key>\n  <dict>\n")
		for _, k := range sortedKeys(u.Env) {
			b.WriteString("    <key>" + e(k) + "</key>\n    <string>" + e(u.Env[k]) + "</string>\n")
		}
		b.WriteString("  </dict>\n")
	}
	b.WriteString(`  <key>WorkingDirectory</key>
  <string>` + e(u.WorkDir) + `</string>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
  </dict>
  <key>ThrottleInterval</key>
  <integer>10</integer>
  <key>StandardOutPath</key>
  <string>` + e(u.LogFile) + `</string>
  <key>StandardErrorPath</key>
  <string>` + e(u.LogFile) + `</string>
</dict>
</plist>
`)
	return b.String()
}

// systemdQuote quotes one word for ExecStart / Environment.
func systemdQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"'\\$%") {
		return s
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", "$$", "%", "%%")
	return `"` + r.Replace(s) + `"`
}

// SystemdUnit renders a systemd user unit.
func SystemdUnit(u Unit) string {
	words := []string{systemdQuote(u.Exe)}
	for _, a := range u.Args {
		words = append(words, systemdQuote(a))
	}
	var b strings.Builder
	b.WriteString("[Unit]\nDescription=kube-palamar " + u.Name + "\nAfter=network-online.target\n\n[Service]\nType=simple\n")
	b.WriteString("ExecStart=" + strings.Join(words, " ") + "\n")
	b.WriteString("WorkingDirectory=" + systemdQuote(u.WorkDir) + "\n")
	for _, k := range sortedKeys(u.Env) {
		b.WriteString("Environment=" + systemdQuote(k+"="+u.Env[k]) + "\n")
	}
	b.WriteString("StandardOutput=append:" + u.LogFile + "\nStandardError=append:" + u.LogFile + "\n")
	b.WriteString("Restart=on-failure\nRestartSec=10\n\n[Install]\nWantedBy=default.target\n")
	return b.String()
}
