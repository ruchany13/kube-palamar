// hfm is a local web UI for an existing Helmfile.
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/cli"
	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/daemon"
	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/hfm"
)

// Config is ~/.config/palamar/hfm.yaml.
type Config struct {
	File        string   `yaml:"file"`
	Port        int      `yaml:"port"`
	Concurrency int      `yaml:"concurrency"`
	Hosts       []string `yaml:"hosts"`
	TestEnvs    []string `yaml:"test_envs"`
}

const defaultPort = 8766

var candidates = []string{"helmfile.yaml.gotmpl", "helmfile.yaml", "helmfile.yml", "helmfile.yaml.tmpl"}

func loadConfig() Config {
	var c Config
	if _, err := config.Load("hfm", &c); err != nil {
		fmt.Fprintln(os.Stderr, "warning:", err)
	}
	return c
}

// helmfilePath: --file, then HFM_FILE, then the config file, then a Helmfile in the working directory.
func helmfilePath(flagValue string, cfg Config) (string, bool, error) {
	if flagValue != "" {
		return config.ExpandHome(flagValue), true, nil
	}
	if env := os.Getenv("HFM_FILE"); env != "" {
		return config.ExpandHome(env), true, nil
	}
	if cfg.File != "" {
		return config.ExpandHome(cfg.File), false, nil
	}
	for _, name := range candidates {
		if _, err := os.Stat(name); err == nil {
			abs, _ := filepath.Abs(name)
			return abs, true, nil
		}
	}
	return "", false, fmt.Errorf("no Helmfile found: pass --file, set HFM_FILE, set `file:` in %s, or run hfm in the Helmfile's directory", config.Path("hfm"))
}

func main() {
	cfg := loadConfig()
	port := defaultPort
	if cfg.Port != 0 {
		port = cfg.Port
	}
	if p, err := strconv.Atoi(os.Getenv("HFM_PORT")); err == nil && p > 0 {
		port = p
	}
	concurrencyDefault := 4
	if cfg.Concurrency > 0 {
		concurrencyDefault = cfg.Concurrency
	}
	hosts := server.AllowedHosts("HFM_HOSTS", cfg.Hosts)

	var file *string
	var concurrency *int
	spec := cli.Spec{
		Prog:        "hfm",
		Description: "local web UI for an existing Helmfile",
		Title:       "Helmfile Manager",
		Daemon:      daemon.New("hfm", 180*time.Second), // every env is rendered at startup
		DefaultPort: port,
		Hosts:       hosts,
		Flags: func(fs *flag.FlagSet) {
			file = fs.String("file", "", "helmfile.yaml(.gotmpl) (default: HFM_FILE, config file, working directory)")
			fs.StringVar(file, "f", "", "short for --file")
			concurrency = fs.Int("concurrency", concurrencyDefault, "parallel diffs")
		},
		ServeArgs: func() []string {
			args := []string{"--concurrency", strconv.Itoa(*concurrency)}
			// The background server runs in the home directory: pass a file found here as an absolute path.
			if path, explicit, err := helmfilePath(*file, cfg); err == nil && explicit {
				args = append(args, "--file", path)
			}
			return args
		},
		Build: func() (http.Handler, error) {
			path, explicit, err := helmfilePath(*file, cfg)
			if err != nil {
				return nil, err
			}
			runner := run.New(map[string]string{"HELM_DIFF_COLOR": "false", "NO_COLOR": "1"})
			state := hfm.NewState(path, runner)
			state.TestEnvs = cfg.TestEnvs
			if !explicit {
				// Reload picks up a file changed in the config file.
				state.PathProvider = func() string {
					if p, _, err := helmfilePath("", loadConfig()); err == nil {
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
			return hfm.NewServer(state, runner, hfm.Options{Concurrency: *concurrency, Hosts: hosts}), nil
		},
	}
	os.Exit(cli.Main(spec, os.Args[1:]))
}
