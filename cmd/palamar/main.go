// palamar runs hfm, kvm, pgp and bgm together on one port, with a portal page and shared settings.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/ruchany13/kube-palamar/internal/bgm"
	"github.com/ruchany13/kube-palamar/internal/core/cli"
	"github.com/ruchany13/kube-palamar/internal/core/daemon"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/hfm"
	"github.com/ruchany13/kube-palamar/internal/kvm"
	"github.com/ruchany13/kube-palamar/internal/mcp"
	"github.com/ruchany13/kube-palamar/internal/palamar"
	"github.com/ruchany13/kube-palamar/internal/pgp"
)

func main() {
	store := shared.NewStore("")
	cfg, _ := store.Get()
	port := palamar.DefaultPort
	if cfg.Port != 0 {
		port = cfg.Port
	}
	if p, err := strconv.Atoi(os.Getenv("PALAMAR_PORT")); err == nil && p > 0 {
		port = p
	}
	hosts := server.AllowedHosts("PALAMAR_HOSTS", cfg.Hosts)

	h := hfm.Setup(store)
	k := kvm.Setup(store)
	p := pgp.Setup(store)
	b := bgm.Setup(store)
	// A new tool is one more entry here: the portal, the top bar, Alt+N, setup and Settings follow.
	tools := []palamar.Tool{
		{Name: "hfm", Title: "Helmfile Manager", Build: h.Build,
			About: "Diff and apply Helmfile releases per environment, and bump chart versions.",
			Needs: []palamar.Need{{Cmd: "helmfile"}, {Cmd: "helm", Why: "diff needs the helm-diff plugin"},
				{Cmd: "kubectl", Why: "deployed state and cluster reachability"}}},
		{Name: "kvm", Title: "KV Manager", Build: k.Build,
			About: "Browse, compare and edit Azure Key Vault secrets with your az login session.",
			Needs: []palamar.Need{{Cmd: "az", Why: "run az login once"},
				{Cmd: "kubectl", Why: "finding and syncing ExternalSecrets", Optional: true}}},
		{Name: "pgp", Title: "PG Provision Manager", Build: p.Build, InUse: p.InUse,
			About: "Create PostgreSQL roles and databases per service, with or without Key Vault.",
			For:   "Optional: for teams with many services that each get a database.",
			Needs: []palamar.Need{{Cmd: "az", Why: "only with Key Vault turned on", Optional: true}}},
		{Name: "bgm", Title: "Budget Manager", Build: b.Build,
			About: "See what an Azure subscription contains and what each kind of resource costs.",
			Needs: []palamar.Need{{Cmd: "az", Why: "run az login once"},
				{Cmd: "kubectl", Why: "naming the PVC of a disk that carries no tag", Optional: true}}},
	}
	set := palamar.Settings{Store: store, Seed: func() (shared.Config, error) {
		kv, kvErr := k.Source.OwnView()
		pg, pgErr := p.Source.OwnView()
		hf, hfErr := hfm.ReadConfig()
		if err := errors.Join(kvErr, pgErr, hfErr); err != nil {
			return shared.Config{}, err
		}
		return palamar.Seed(kv, pg, hf.Helmfile)
	}}
	diffText := false
	spec := cli.Spec{
		Prog:        "palamar",
		Description: "hfm, kvm, pgp and bgm together on one port",
		Title:       "palamar",
		// The port opens at once; the tools load behind it (hfm renders every environment).
		Daemon:      daemon.New("palamar", 60*time.Second),
		DefaultPort: port,
		Hosts:       hosts,
		EnvPrefixes: []string{"HFM_", "KVM_", "PGP_", "BGM_"},
		Build:       func() (http.Handler, error) { return palamar.New(tools, set, hosts), nil },
		Flags: func(fs *flag.FlagSet) {
			fs.BoolVar(&diffText, "diff-text", false, "mcp: let the assistant read the changed lines of a diff")
		},
		Commands: []cli.Command{{Name: "mcp", Help: "read-only MCP server on stdin/stdout for an AI assistant on this computer",
			Run: func(url string) int {
				if err := mcp.Serve(context.Background(), mcp.Options{URL: url, Version: cli.Version, DiffText: diffText}); err != nil {
					fmt.Fprintln(os.Stderr, err)
					return 1
				}
				return 0
			}}},
	}
	os.Exit(cli.Main(spec, os.Args[1:]))
}
