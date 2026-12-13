package kvm

import (
	"fmt"
	"net/http"
	"os"
	"strconv"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// DefaultPort is kvm's port when neither kvm.yaml nor KVM_PORT sets one.
const DefaultPort = 8765

// Tool is kvm as the kvm binary and palamar run it.
type Tool struct {
	Source *Source
	Port   int
	Hosts  []string // kvm's own allow-list (default hosts + kvm.yaml hosts + KVM_HOSTS)
}

// Setup reads kvm.yaml (or $KVM_CONFIG) and watches the shared file sh.
func Setup(sh *shared.Store) Tool {
	path := config.Path("kvm")
	if p := os.Getenv("KVM_CONFIG"); p != "" {
		path = config.ExpandHome(p)
	}
	src := NewSource(path, sh)
	cfg := src.Own.Get()
	port := DefaultPort
	if cfg.Port != 0 {
		port = cfg.Port
	}
	if p, err := strconv.Atoi(os.Getenv("KVM_PORT")); err == nil && p > 0 {
		port = p
	}
	return Tool{Source: src, Port: port, Hosts: server.AllowedHosts("KVM_HOSTS", cfg.Hosts)}
}

// Build creates the handler; hosts is the Host allow-list of the server it runs in.
func (a Tool) Build(hosts []string) (http.Handler, error) {
	runner := run.New(nil)
	backend, err := NewAzureBackend(runner)
	if err != nil {
		return nil, fmt.Errorf("Azure CLI credential: %w", err)
	}
	kube := NewKubectl(runner, func() map[string]string { return a.Source.Get().KubeContexts })
	fmt.Printf("kvm config: %s\n", a.Source.File())
	return NewServer(backend, kube, a.Source.Get, hosts, a.Source), nil
}
