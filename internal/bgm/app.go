package bgm

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/i18n"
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
	// subscriptions are the IDs in ?subscription=a,b, each once.
	subscriptions := func(r *http.Request) ([]string, error) {
		var out []string
		for _, sub := range strings.Split(r.URL.Query().Get("subscription"), ",") {
			if !subscriptionRE.MatchString(sub) {
				return nil, server.BadRequest("subscription must be subscription IDs, separated by commas.")
			}
			if sub = strings.ToLower(sub); !slices.Contains(out, sub) {
				out = append(out, sub)
			}
		}
		return out, nil
	}
	// report reads what a report is about; it can take a minute the first time, for the usage of the clusters.
	report := func(r *http.Request) (Report, error) {
		subs, err := subscriptions(r)
		if err != nil {
			return Report{}, err
		}
		months, err := strconv.Atoi(r.URL.Query().Get("months"))
		if err != nil || months < 1 || months > closedMonths {
			return Report{}, server.BadRequest("months must be 1 to %d.", closedMonths)
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		return s.Report(ctx, subs, months, i18n.Of(r, "bgm"))
	}
	h("GET /api/subscriptions", func(r *http.Request) (any, error) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		return s.Subscriptions(ctx)
	})
	h("GET /api/inventory", func(r *http.Request) (any, error) {
		subs, err := subscriptions(r)
		if err != nil {
			return nil, err
		}
		return s.Views(subs, r.URL.Query().Get("refresh") == "true"), nil
	})
	h("GET /api/usage", func(r *http.Request) (any, error) {
		subs, err := subscriptions(r)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		return s.Usage(ctx, subs[0], r.URL.Query().Get("id"))
	})
	h("GET /api/report", func(r *http.Request) (any, error) { return report(r) })
	// advice leaves out of its total what is in ?skip=id,id: the recommendations the user does not want.
	advice := func(r *http.Request) (Advice, error) {
		subs, err := subscriptions(r)
		if err != nil {
			return Advice{}, err
		}
		skip := []string{}
		for _, id := range strings.Split(r.URL.Query().Get("skip"), ",") {
			if id != "" {
				if !adviceRE.MatchString(id) {
					return Advice{}, server.BadRequest("skip must be IDs of recommendations, separated by commas.")
				}
				skip = append(skip, id)
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		return s.Advice(ctx, subs, skip, i18n.Of(r, "bgm"))
	}
	h("GET /api/advice", func(r *http.Request) (any, error) { return advice(r) })
	mux.HandleFunc("GET /api/export.xlsx", func(w http.ResponseWriter, r *http.Request) {
		rep, err := report(r)
		var (
			adv Advice
			b   bytes.Buffer
		)
		if err == nil {
			adv, err = advice(r)
		}
		if err == nil {
			err = writeXLSX(&b, append(workbook(rep, s.name), adviceSheet(adv)...))
		}
		if err != nil {
			server.WriteJSON(w, server.StatusOf(err, http.StatusInternalServerError), map[string]string{"detail": err.Error()})
			return
		}
		w.Header().Set("Content-Type", xlsxType)
		w.Header().Set("Content-Disposition", `attachment; filename="budget.xlsx"`)
		_, _ = w.Write(b.Bytes())
	})

	ui := web.Sub("bgm")
	mux.Handle("GET /static/", http.StripPrefix("/static/", server.Static(ui)))
	mux.Handle("GET /kit/", http.StripPrefix("/kit/", server.Static(web.Sub("kit"))))
	mux.Handle("GET /{$}", server.File(ui, "index.html"))
	mux.Handle("/api/", server.Handler(http.StatusNotFound, func(*http.Request) (any, error) { return nil, server.NotFound("Not found") }))
	return server.Secure(mux, server.Options{APIHeader: APIHeader, Hosts: hosts})
}
