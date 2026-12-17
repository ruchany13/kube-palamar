// palamar runs hfm, kvm and pgp together on one port, with a portal page and shared settings.
package main

import (
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/cli"
	"github.com/ruchany13/kube-palamar/internal/core/daemon"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/hfm"
	"github.com/ruchany13/kube-palamar/internal/kvm"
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
	// A new tool is one more entry here: the portal, the top bar, Alt+N, setup and Settings follow.
	tools := []palamar.Tool{
		{Name: "hfm", Title: "Helmfile Manager", Icon: "⎈", Build: h.Build,
			About: "Diff and apply Helmfile releases per environment, and bump chart versions.",
			Needs: []palamar.Need{{Cmd: "helmfile"}, {Cmd: "helm", Why: "diff needs the helm-diff plugin"},
				{Cmd: "kubectl", Why: "deployed state and cluster reachability"}}},
		{Name: "kvm", Title: "KV Manager", Icon: "🔐", Build: k.Build,
			About: "Browse, compare and edit Azure Key Vault secrets with your az login session.",
			Needs: []palamar.Need{{Cmd: "az", Why: "run az login once"},
				{Cmd: "kubectl", Why: "finding and syncing ExternalSecrets", Optional: true}}},
		{Name: "pgp", Title: "PG Provision Manager", Icon: "🐘", Build: p.Build,
			About: "Create PostgreSQL roles and databases per service, with or without Key Vault.",
			Needs: []palamar.Need{{Cmd: "az", Why: "only with Key Vault turned on", Optional: true}}},
	}
	set := palamar.Settings{Store: store, Seed: func() (shared.Config, error) {
		return palamar.Seed(k.Source.OwnView(), p.Source.OwnView(), hfm.LoadConfig().File)
	}}
	spec := cli.Spec{
		Prog:        "palamar",
		Description: "hfm, kvm and pgp together on one port",
		Title:       "palamar",
		// The port opens at once; the tools load behind it (hfm renders every environment).
		Daemon:      daemon.New("palamar", 60*time.Second),
		DefaultPort: port,
		Hosts:       hosts,
		EnvPrefixes: []string{"HFM_", "KVM_", "PGP_"},
		Build:       func() (http.Handler, error) { return palamar.New(tools, set, hosts), nil },
	}
	os.Exit(cli.Main(spec, os.Args[1:]))
}
