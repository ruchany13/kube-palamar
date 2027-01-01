// Package demo is hfm, kvm, pgp and bgm on made-up data: a helmfile, clusters, Key Vaults, PostgreSQL servers and costs that exist only in data/
// and in memory. It runs no command and opens no connection, so it needs no helmfile, helm, kubectl, az,
// cluster or login and cannot reach real ones. cmd/palamar-demo serves it; tests can use it too.
package demo

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/ruchany13/kube-palamar/internal/bgm"
	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/hfm"
	"github.com/ruchany13/kube-palamar/internal/kvm"
	"github.com/ruchany13/kube-palamar/internal/palamar"
)

//go:embed data
var data embed.FS

// Options for New.
type Options struct {
	// Dir holds the working copy of data/; the page edits it (version bumps, settings). Missing files are
	// written, existing ones kept.
	Dir   string
	Hosts []string
	// Delay is how long a fake diff or apply takes, so progress and Stop can be seen.
	Delay time.Duration
}

// New is palamar with its tools on the demo data.
func New(o Options) (*palamar.Server, error) {
	if err := unpack(o.Dir); err != nil {
		return nil, err
	}
	helmfile := filepath.Join(o.Dir, "helmfile.yaml.gotmpl")
	cli, err := newCLI(o.Dir, helmfile, o.Delay)
	if err != nil {
		return nil, err
	}
	vaults, err := loadAzure(filepath.Join(o.Dir, "azure.yaml"))
	if err != nil {
		return nil, err
	}
	costs, err := loadBudget(filepath.Join(o.Dir, "budget.yaml"), o.Delay)
	if err != nil {
		return nil, err
	}
	servers, err := loadPostgres(filepath.Join(o.Dir, "postgres.yaml"), o.Delay)
	if err != nil {
		return nil, err
	}
	store := shared.NewStore(filepath.Join(o.Dir, "palamar.yaml"))
	tools := []palamar.Tool{
		{Name: "hfm", Title: "Helmfile Manager", Icon: "⎈", About: "Demo helmfile and clusters.",
			Build: func(hosts []string) (http.Handler, error) {
				state := hfm.NewState(helmfile, cli)
				// The demo's own files, never this computer's hfm.yaml.
				state.Settings = hfm.NewSettings(store, filepath.Join(o.Dir, "hfm.yaml"))
				if _, err := state.Load(); err != nil {
					return nil, err
				}
				return hfm.NewServer(state, cli, hfm.Options{Hosts: hosts, Registry: cli}), nil
			}},
		{Name: "kvm", Title: "KV Manager", Icon: "🔐", About: "Demo Key Vaults.",
			Build: func(hosts []string) (http.Handler, error) {
				src := kvm.NewSource(filepath.Join(o.Dir, "kvm.yaml"), store)
				kube := kubectl{kvm.NewKubectl(cli, func() map[string]string { return src.Get().KubeContexts })}
				return kvm.NewServer(vaults, kube, src.Get, hosts, src), nil
			}},
		{Name: "pgp", Title: "PG Provision", Icon: "🐘", About: "Demo PostgreSQL servers. Every password is: demo",
			Build: func(hosts []string) (http.Handler, error) {
				return servers.tool(o.Dir, store, vaults, hosts)
			}},
		{Name: "bgm", Title: "Budget Manager", Icon: "💰", About: "Demo resources and costs.",
			Build: func(hosts []string) (http.Handler, error) {
				kube := &bgm.Kube{Runner: cli, Contexts: func() []string { return bgm.Contexts(store) }}
				return bgm.NewServer(bgm.NewService(costs, kube, ""), hosts), nil
			}},
	}
	// Never offer to import this computer's real settings.
	none := func() string { return filepath.Join(o.Dir, "none.yaml") }
	seed := func() (shared.Config, error) { return shared.Config{}, nil }
	return palamar.New(tools, palamar.Settings{Store: store, Seed: seed, Legacy: none}, o.Hosts), nil
}

// kubectl is kvm's kubectl client on the fake CLI: available without kubectl on PATH.
type kubectl struct{ *kvm.Kubectl }

func (kubectl) Available() bool { return true }

func unpack(dir string) error {
	return fs.WalkDir(data, "data", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel("data", filepath.FromSlash(path))
		if err != nil {
			return err
		}
		target := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if _, err := os.Stat(target); err == nil || !errors.Is(err, os.ErrNotExist) {
			return err
		}
		content, err := data.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o600)
	})
}

func load(path string, out any) error {
	found, err := config.LoadFile(path, out)
	if err == nil && !found {
		err = fmt.Errorf("%s not found", path)
	}
	return err
}
