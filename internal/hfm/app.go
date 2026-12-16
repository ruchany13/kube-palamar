package hfm

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// Config is ~/.config/palamar/hfm.yaml.
type Config struct {
	File        string   `yaml:"file"`
	Port        int      `yaml:"port"`
	Concurrency int      `yaml:"concurrency"`
	Hosts       []string `yaml:"hosts"`
	TestEnvs    []string `yaml:"test_envs"`
}

// DefaultPort is hfm's port when neither hfm.yaml nor HFM_PORT sets one.
const DefaultPort = 8766

// DefaultConcurrency is how many helmfile diffs run at once; applies always run one at a time.
const DefaultConcurrency = 8

var candidates = []string{"helmfile.yaml.gotmpl", "helmfile.yaml", "helmfile.yml", "helmfile.yaml.tmpl"}

// LoadConfig reads hfm.yaml; a broken file is a warning and gives the defaults.
func LoadConfig() Config {
	var c Config
	if _, err := config.Load("hfm", &c); err != nil {
		fmt.Fprintln(os.Stderr, "warning:", err)
	}
	return c
}

// Tool is hfm as the hfm binary and palamar run it.
type Tool struct {
	Shared      *shared.Store
	Port        int
	Concurrency int
	Hosts       []string
	// File is --file; empty means HFM_FILE, the shared file, hfm.yaml, then the working directory.
	File string
}

// Setup reads hfm.yaml and the environment.
func Setup(sh *shared.Store) *Tool {
	cfg := LoadConfig()
	t := &Tool{Shared: sh, Port: DefaultPort, Concurrency: DefaultConcurrency, Hosts: server.AllowedHosts("HFM_HOSTS", cfg.Hosts)}
	if cfg.Port != 0 {
		t.Port = cfg.Port
	}
	if p, err := strconv.Atoi(os.Getenv("HFM_PORT")); err == nil && p > 0 {
		t.Port = p
	}
	if cfg.Concurrency > 0 {
		t.Concurrency = cfg.Concurrency
	}
	return t
}

// HelmfilePath: --file, then HFM_FILE, then palamar.yaml's helmfile.file, then hfm.yaml's file, then a
// Helmfile in the working directory. explicit is true when the path does not come from a settings file.
func (t *Tool) HelmfilePath() (path string, explicit bool, err error) {
	if t.File != "" {
		return config.ExpandHome(t.File), true, nil
	}
	if env := os.Getenv("HFM_FILE"); env != "" {
		return config.ExpandHome(env), true, nil
	}
	if t.Shared.Active() {
		if c, _ := t.Shared.Get(); c.Helmfile.File != "" {
			return config.ExpandHome(c.Helmfile.File), false, nil
		}
	}
	if f := LoadConfig().File; f != "" {
		return config.ExpandHome(f), false, nil
	}
	for _, name := range candidates {
		if _, err := os.Stat(name); err == nil {
			abs, _ := filepath.Abs(name)
			return abs, true, nil
		}
	}
	where := config.Path("hfm")
	if t.Shared.Active() {
		where = t.Shared.File() + " (helmfile.file) or " + where
	}
	return "", false, fmt.Errorf("no Helmfile found: pass --file, set HFM_FILE, set `file:` in %s, or run hfm in the Helmfile's directory", where)
}

// Build loads the Helmfile and creates the handler; hosts is the allow-list of the server it runs in.
func (t *Tool) Build(hosts []string) (http.Handler, error) {
	path, explicit, err := t.HelmfilePath()
	if err != nil {
		return nil, err
	}
	runner := run.New(map[string]string{"HELM_DIFF_COLOR": "false", "NO_COLOR": "1"})
	state := NewState(path, runner)
	state.TestEnvs = LoadConfig().TestEnvs
	if !explicit {
		// Reload picks up a file changed in the settings.
		state.PathProvider = func() string {
			if p, _, err := t.HelmfilePath(); err == nil {
				return p
			}
			return path
		}
	}
	fmt.Printf("Loading Helmfile: %s\n", state.Path())
	snap, err := state.Load()
	if err != nil {
		return nil, fmt.Errorf("could not load Helmfile: %w", err)
	}
	fmt.Printf("%d environments, %d release definitions.\n", len(snap.EnvNames), len(snap.Definitions))
	for _, f := range snap.Failed {
		fmt.Fprintf(os.Stderr, "Skipped environment %s (shown in the UI):\n%s\n", f.Name, f.Error)
	}
	return NewServer(state, runner, Options{Concurrency: t.Concurrency, Hosts: hosts}), nil
}
