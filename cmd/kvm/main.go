// kvm is a local Azure Key Vault UI that uses the `az login` session.
package main

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/cli"
	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/daemon"
	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/kvm"
)

const defaultPort = 8765

func main() {
	path := config.Path("kvm")
	if p := os.Getenv("KVM_CONFIG"); p != "" {
		path = config.ExpandHome(p)
	}
	live := kvm.NewLiveConfig(path)
	cfg := live.Get()
	port := defaultPort
	if cfg.Port != 0 {
		port = cfg.Port
	}
	if p, err := strconv.Atoi(os.Getenv("KVM_PORT")); err == nil && p > 0 {
		port = p
	}
	hosts := server.AllowedHosts("KVM_HOSTS", cfg.Hosts)

	spec := cli.Spec{
		Prog:        "kvm",
		Description: "local Azure Key Vault UI (uses your az login session)",
		Title:       "KV Manager",
		Daemon:      daemon.New("kvm", 60*time.Second),
		DefaultPort: port,
		Hosts:       hosts,
		Build: func() (http.Handler, error) {
			runner := run.New(nil)
			backend, err := kvm.NewAzureBackend(runner)
			if err != nil {
				return nil, fmt.Errorf("Azure CLI credential: %w", err)
			}
			kube := kvm.NewKubectl(runner, func() map[string]string { return live.Get().KubeContexts })
			fmt.Printf("Config: %s\n", path)
			return kvm.NewServer(backend, kube, live.Get, hosts, live), nil
		},
	}
	os.Exit(cli.Main(spec, os.Args[1:]))
}
