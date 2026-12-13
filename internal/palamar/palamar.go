// Package palamar runs hfm, kvm and pgp in one process on one port: each tool under its own path
// (/hfm/, /kvm/, /pgp/), a portal page at /, a shared top bar, and a Settings page for the shared
// palamar.yaml.
package palamar

import (
	"bytes"
	"fmt"
	"html"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/web"
)

// DefaultPort is palamar's port when neither palamar.yaml nor PALAMAR_PORT sets one.
const DefaultPort = 8760

// APIHeader is required on palamar's own API (/_palamar/api/).
const APIHeader = "X-Palamar"

// Tool is one tool palamar mounts.
type Tool struct {
	Name  string // path segment: hfm, kvm, pgp
	Title string
	Icon  string
	// Build creates the tool's handler for the given Host allow-list. It runs in the background, so a
	// slow tool (hfm renders every environment) does not hold up the others.
	Build func(hosts []string) (http.Handler, error)
}

// mount is a tool and its build state.
type mount struct {
	Tool
	mu      sync.RWMutex
	state   string // loading, ready, error
	err     string
	handler http.Handler
	since   time.Time
}

func (m *mount) get() (string, string, http.Handler) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.state, m.err, m.handler
}

func (m *mount) build(hosts []string) {
	h, err := m.Build(hosts)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.state, m.err = "error", err.Error()
		fmt.Fprintf(os.Stderr, "%s could not start: %v\n", m.Name, err)
		return
	}
	m.state, m.handler = "ready", h
	fmt.Printf("%s is ready: /%s/\n", m.Name, m.Name)
}

// retry builds a tool that failed again (after its settings were fixed).
func (m *mount) retry(hosts []string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != "error" {
		return false
	}
	m.state, m.err, m.since = "loading", "", time.Now()
	go m.build(hosts)
	return true
}

// Settings reads and writes the shared file for the Settings page.
type Settings struct {
	Store *shared.Store
	// Seed builds a first palamar.yaml from the tools' own files (kvm.yaml, pgp.yaml, hfm.yaml).
	Seed func() (shared.Config, error)
	// Legacy is the earlier tools' settings file (shared.LegacyPath when nil).
	Legacy func() string
}

// Server is palamar's handler.
type Server struct {
	http.Handler
	mounts []*mount
}

// New mounts the tools and starts building them; hosts is palamar's Host allow-list.
func New(tools []Tool, set Settings, hosts []string) *Server {
	s := &Server{}
	mux := http.NewServeMux()
	ui := web.Sub("palamar")
	for _, t := range tools {
		m := &mount{Tool: t, state: "loading", since: time.Now()}
		s.mounts = append(s.mounts, m)
		go m.build(hosts)
		prefix := "/" + t.Name
		mux.Handle("GET "+prefix, http.RedirectHandler(prefix+"/", http.StatusMovedPermanently))
		mux.Handle(prefix+"/", http.StripPrefix(prefix, s.serveTool(m)))
	}
	mux.Handle("GET /_palamar/static/", http.StripPrefix("/_palamar/static/", server.Static(ui)))
	mux.Handle("GET /_palamar/kit/", http.StripPrefix("/_palamar/kit/", server.Static(web.Sub("kit"))))
	mux.Handle("GET /{$}", server.File(ui, "index.html"))
	mux.Handle("GET /settings", http.RedirectHandler("/#settings", http.StatusFound))
	mux.Handle("GET /_palamar/api/health", server.Handler(500, func(*http.Request) (any, error) { return s.health(), nil }))
	mux.Handle("POST /_palamar/api/tools/{name}/retry", server.Handler(500, func(r *http.Request) (any, error) {
		for _, m := range s.mounts {
			if m.Name == r.PathValue("name") {
				if !m.retry(hosts) {
					return nil, server.Conflict("%s is not in the error state.", m.Title)
				}
				return s.health(), nil
			}
		}
		return nil, server.NotFound("No tool called %s.", r.PathValue("name"))
	}))
	set.routes(mux)
	mux.Handle("/_palamar/api/", server.Handler(404, func(*http.Request) (any, error) { return nil, server.NotFound("Not found") }))
	s.Handler = server.Secure(mux, server.Options{APIHeader: APIHeader, Hosts: hosts, APIPrefix: "/_palamar/api/"})
	return s
}

// ToolHealth is one tool on the portal and in the top bar.
type ToolHealth struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Icon  string `json:"icon"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

func (s *Server) health() []ToolHealth {
	out := []ToolHealth{}
	for _, m := range s.mounts {
		state, err, _ := m.get()
		out = append(out, ToolHealth{Name: m.Name, Title: m.Title, Icon: m.Icon, State: state, Error: err})
	}
	return out
}

// Wait blocks until every tool is built or failed (tests).
func (s *Server) Wait(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		done := true
		for _, m := range s.mounts {
			if st, _, _ := m.get(); st == "loading" {
				done = false
			}
		}
		if done {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Drain lets each tool finish its running work (pgp's current step) on shutdown.
func (s *Server) Drain(timeout time.Duration) {
	var wg sync.WaitGroup
	for _, m := range s.mounts {
		if _, _, h := m.get(); h != nil {
			if d, ok := h.(interface{ Drain(time.Duration) }); ok {
				wg.Add(1)
				go func() { defer wg.Done(); d.Drain(timeout) }()
			}
		}
	}
	wg.Wait()
}

// barTags load the shared top bar into a tool's page (same origin, so the tools' CSP allows them).
const barTags = `<link rel="stylesheet" href="/_palamar/static/bar.css"><script src="/_palamar/static/bar.js" defer></script>`

func (s *Server) serveTool(m *mount) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state, msg, h := m.get()
		if h == nil {
			s.notReady(w, r, m, state, msg)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/" {
			h.ServeHTTP(w, r)
			return
		}
		rec := &recorder{header: http.Header{}, status: http.StatusOK}
		h.ServeHTTP(rec, r)
		body := rec.body.Bytes()
		if rec.status == http.StatusOK && strings.HasPrefix(rec.header.Get("Content-Type"), "text/html") {
			body = bytes.Replace(body, []byte("</head>"), []byte(barTags+"</head>"), 1)
		}
		for k, v := range rec.header {
			w.Header()[k] = v
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(rec.status)
		_, _ = w.Write(body)
	})
}

// notReady answers for a tool that is still loading or failed to start.
func (s *Server) notReady(w http.ResponseWriter, r *http.Request, m *mount, state, msg string) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		detail := m.Title + " is still starting."
		if state == "error" {
			detail = m.Title + " could not start: " + msg
		}
		server.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": detail})
		return
	}
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	title := html.EscapeString(m.Icon + " " + m.Title)
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>` + html.EscapeString(m.Title) + `</title>`)
	b.WriteString(`<link rel="stylesheet" href="/_palamar/kit/base.css"><link rel="stylesheet" href="/_palamar/static/style.css">`)
	if state == "loading" {
		b.WriteString(`<meta http-equiv="refresh" content="2">`)
	}
	b.WriteString(barTags + `</head><body><main class="portal"><h1>` + title + `</h1>`)
	if state == "loading" {
		fmt.Fprintf(&b, `<p class="muted">Starting… (%ds). This page reloads by itself.</p>`, int(time.Since(m.since).Seconds()))
	} else {
		b.WriteString(`<p>It could not start:</p><pre class="err">` + html.EscapeString(msg) + `</pre>`)
		b.WriteString(`<p class="muted">Fix the settings (<a href="/#settings">⚙ Settings</a>) or the tool's own file, then press Retry on the <a href="/">portal</a>.</p>`)
	}
	b.WriteString(`</main></body></html>`)
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(b.String()))
}

// recorder buffers a tool's index page so the top bar can be added.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
	wrote  bool
}

func (r *recorder) Header() http.Header { return r.header }
func (r *recorder) Write(p []byte) (int, error) {
	r.wrote = true
	return r.body.Write(p)
}
func (r *recorder) WriteHeader(code int) {
	if !r.wrote {
		r.status = code
		r.wrote = true
	}
}
