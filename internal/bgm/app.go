package bgm

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/keyvault"
	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/web"
)

const (
	// DefaultPort is bgm's port when BGM_PORT sets none.
	DefaultPort = 8768
	// APIHeader must be on every API request (see server.Secure).
	APIHeader = "X-BGM"
)

// Tool is bgm as the bgm binary and palamar run it.
type Tool struct {
	shared *shared.Store
	Port   int
	Hosts  []string
}

// Setup reads the environment and watches the shared file sh, whose kube contexts name the volumes.
func Setup(sh *shared.Store) Tool {
	port := DefaultPort
	if p, err := strconv.Atoi(os.Getenv("BGM_PORT")); err == nil && p > 0 {
		port = p
	}
	return Tool{shared: sh, Port: port, Hosts: server.AllowedHosts("BGM_HOSTS", nil)}
}

// Build creates the handler; hosts is the Host allow-list of the server it runs in.
func (t Tool) Build(hosts []string) (http.Handler, error) {
	azure, err := NewAzure()
	if err != nil {
		return nil, fmt.Errorf("Azure CLI credential: %w", err)
	}
	kube := &Kube{Runner: run.New(nil), Contexts: func() []string { return Contexts(t.shared) }}
	return NewServer(NewService(azure, kube, filepath.Join(config.StateDir("bgm"), "costs")), hosts), nil
}

// Contexts are the kube contexts of the environments in the shared file, each once.
func Contexts(sh *shared.Store) []string {
	cfg, _ := sh.Get()
	seen := map[string]bool{}
	var out []string
	for _, p := range cfg.Products {
		for _, e := range p.Envs {
			if e.KubeContext != "" && !seen[e.KubeContext] {
				seen[e.KubeContext] = true
				out = append(out, e.KubeContext)
			}
		}
	}
	return out
}

// NewServer wires the API and the page. There is no route that changes anything.
func NewServer(s *Service, hosts []string) http.Handler {
	mux := http.NewServeMux()
	h := func(pattern string, f func(r *http.Request) (any, error)) {
		mux.Handle(pattern, server.Handler(http.StatusBadGateway, func(r *http.Request) (any, error) {
			v, err := f(r)
			return v, keyvault.HTTPError(err)
		}))
	}
	subscription := func(r *http.Request) (string, error) {
		sub := r.URL.Query().Get("subscription")
		if !subscriptionRE.MatchString(sub) {
			return "", server.BadRequest("subscription must be a subscription ID.")
		}
		return sub, nil
	}
	h("GET /api/subscriptions", func(r *http.Request) (any, error) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		return s.backend.Subscriptions(ctx)
	})
	h("GET /api/inventory", func(r *http.Request) (any, error) {
		sub, err := subscription(r)
		if err != nil {
			return nil, err
		}
		return s.Inventory(sub, r.URL.Query().Get("refresh") == "true"), nil
	})
	h("GET /api/usage", func(r *http.Request) (any, error) {
		sub, err := subscription(r)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		return s.Usage(ctx, sub, r.URL.Query().Get("id"))
	})

	ui := web.Sub("bgm")
	mux.Handle("GET /static/", http.StripPrefix("/static/", server.Static(ui)))
	mux.Handle("GET /kit/", http.StripPrefix("/kit/", server.Static(web.Sub("kit"))))
	mux.Handle("GET /{$}", server.File(ui, "index.html"))
	mux.Handle("/api/", server.Handler(http.StatusNotFound, func(*http.Request) (any, error) { return nil, server.NotFound("Not found") }))
	return server.Secure(mux, server.Options{APIHeader: APIHeader, Hosts: hosts})
}
