// Package palamar runs hfm, kvm, pgp and bgm in one process on one port: each tool under its own path
// (/hfm/, /kvm/, /pgp/, /bgm/), a portal page at /, a shared top bar, a Settings page for the shared
// palamar.yaml, and a setup page that picks the tools to show on the first run. palamar always works on palamar.yaml:
// setup creates it, or the first tool that is opened.
package palamar

import (
	"bytes"
	"fmt"
	"html"
	"net/http"
	"os"
	"os/exec"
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

// Tool is one tool palamar mounts. A new tool is one more entry in the list given to New: the portal, the
// top bar, Alt+N, the setup page and the Settings page's tool list all come from that list.
type Tool struct {
	Name  string // path segment: hfm, kvm, pgp, bgm
	Title string
	About string // one line for the portal and the setup page
	Needs []Need // the command-line tools it runs, checked on the setup page
	For   string // who an optional tool is for, shown on the setup page
	// InUse makes the tool optional: while palamar.yaml has no tools list, it is on only when this reports true.
	InUse func() bool
	// Build creates the tool's handler for the given Host allow-list. It runs in the background, so a
	// slow tool (hfm renders every environment) does not hold up the others.
	Build func(hosts []string) (http.Handler, error)
}

// Need is a command a tool runs; Optional ones are needed only for some of its features (Why says which).
type Need struct {
	Cmd      string `json:"cmd"`
	Why      string `json:"why,omitempty"`
	Optional bool   `json:"optional,omitempty"`
}

// mount is a tool and its build state.
type mount struct {
	Tool
	mu      sync.RWMutex
	state   string // off (turned off in palamar.yaml, not built yet), loading, ready, error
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

// start builds a tool that was turned off at startup and has been turned on since.
func (m *mount) start(hosts []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != "off" {
		return
	}
	m.state, m.since = "loading", time.Now()
	go m.build(hosts)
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
	// Seed is what the tools' own files (kvm.yaml, pgp.yaml, hfm.yaml) hold, for a first palamar.yaml.
	Seed func() (shared.Config, error)
	// Legacy is the earlier tools' settings file (shared.LegacyPath when nil).
	Legacy func() string
}

// Server is palamar's handler.
type Server struct {
	http.Handler
	mounts   []*mount
	set      Settings
	hosts    []string
	creating sync.Mutex
}

// New mounts the tools and starts building those palamar.yaml turns on (when it lists none, all but the optional
// tools that are not in use); hosts is palamar's Host allow-list. Without the file, and for a tool turned on later,
// that waits until it is first asked for.
func New(tools []Tool, set Settings, hosts []string) *Server {
	s := &Server{set: set, hosts: hosts}
	mux := http.NewServeMux()
	ui := web.Sub("palamar")
	cfg := s.config()
	for _, t := range tools {
		m := &mount{Tool: t, state: "off", since: time.Now()}
		s.mounts = append(s.mounts, m)
		if set.Store.Active() && m.on(cfg) {
			m.start(hosts)
		}
		prefix := "/" + t.Name
		mux.Handle("GET "+prefix, http.RedirectHandler(prefix+"/", http.StatusMovedPermanently))
		mux.Handle(prefix+"/", http.StripPrefix(prefix, s.serveTool(m)))
	}
	mux.Handle("GET /_palamar/static/", http.StripPrefix("/_palamar/static/", server.Static(ui)))
	mux.Handle("GET /_palamar/kit/", http.StripPrefix("/_palamar/kit/", server.Static(web.Sub("kit"))))
	mux.Handle("GET /{$}", server.File(ui, "index.html"))
	mux.Handle("GET /settings", http.RedirectHandler("/#settings", http.StatusFound))
	mux.Handle("GET /_palamar/api/health", server.Handler(500, func(*http.Request) (any, error) { return s.health(), nil }))
	mux.Handle("GET /_palamar/api/tools", server.Handler(500, func(*http.Request) (any, error) { return s.toolList(), nil }))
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
	set.routes(mux, s.names())
	s.setupRoutes(mux)
	mux.Handle("/_palamar/api/", server.Handler(404, func(*http.Request) (any, error) { return nil, server.NotFound("Not found") }))
	s.Handler = server.Secure(mux, server.Options{APIHeader: APIHeader, Hosts: hosts, APIPrefix: "/_palamar/api/"})
	return s
}

// config is the current palamar.yaml (empty when there is none).
func (s *Server) config() shared.Config {
	c, _ := s.set.Store.Get()
	return c
}

// names are the tools' names in their order.
func (s *Server) names() []string {
	var out []string
	for _, m := range s.mounts {
		out = append(out, m.Name)
	}
	return out
}

// on reports whether the settings turn m on.
func (m *mount) on(cfg shared.Config) bool {
	return cfg.ToolOn(m.Name) && (len(cfg.Tools) > 0 || m.InUse == nil || m.InUse())
}

// on reports whether m is turned on, and builds it if it was turned on since startup.
func (s *Server) on(m *mount, cfg shared.Config) bool {
	if !m.on(cfg) {
		return false
	}
	m.start(s.hosts)
	return true
}

// ToolHealth is one tool on the portal and in the top bar.
type ToolHealth struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	About string `json:"about,omitempty"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// health lists the tools that are turned on; none before setup.
func (s *Server) health() []ToolHealth {
	out := []ToolHealth{}
	if !s.set.Store.Active() {
		return out
	}
	cfg := s.config()
	for _, m := range s.mounts {
		if !s.on(m, cfg) {
			continue
		}
		state, err, _ := m.get()
		out = append(out, ToolHealth{Name: m.Name, Title: m.Title, About: m.About, State: state, Error: err})
	}
	return out
}

// ToolInfo is one tool on the setup page and the Settings page, turned on or not.
type ToolInfo struct {
	Name  string  `json:"name"`
	Title string  `json:"title"`
	About string  `json:"about,omitempty"`
	For   string  `json:"for,omitempty"`
	On    bool    `json:"on"`
	Needs []Check `json:"needs"`
}

// Check is a Need and where it was found on PATH ("" when it was not).
type Check struct {
	Need
	Path string `json:"path"`
}

func (s *Server) toolList() []ToolInfo {
	out := []ToolInfo{}
	cfg := s.config()
	for _, m := range s.mounts {
		ti := ToolInfo{Name: m.Name, Title: m.Title, About: m.About, For: m.For, On: m.on(cfg), Needs: []Check{}}
		for _, n := range m.Needs {
			path, _ := exec.LookPath(n.Cmd)
			ti.Needs = append(ti.Needs, Check{Need: n, Path: path})
		}
		out = append(out, ti)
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
		if err := s.create(nil); err != nil {
			if !strings.HasPrefix(r.URL.Path, "/api/") {
				http.Redirect(w, r, "/", http.StatusFound) // the setup page says why
				return
			}
			s.notReady(w, r, m, "error", err.Error())
			return
		}
		if !s.on(m, s.config()) {
			s.notReady(w, r, m, "off", "")
			return
		}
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
		code, detail := http.StatusServiceUnavailable, m.Title+" is still starting."
		switch state {
		case "error":
			detail = m.Title + " could not start: " + msg
		case "off":
			code, detail = http.StatusNotFound, m.Title+" is turned off in palamar's settings."
		}
		server.WriteJSON(w, code, map[string]string{"detail": detail})
		return
	}
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	title := html.EscapeString(m.Title)
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>` + html.EscapeString(m.Title) + `</title>`)
	b.WriteString(`<link rel="stylesheet" href="/_palamar/kit/base.css"><link rel="stylesheet" href="/_palamar/static/style.css">`)
	if state == "loading" {
		b.WriteString(`<meta http-equiv="refresh" content="2">`)
	}
	b.WriteString(barTags + `</head><body><main class="portal"><h1>` + title + `</h1>`)
	// Like the pages of the tools: the texts are English here and i18n.js translates them.
	const end = `</main><script src="/_palamar/kit/tr.js"></script><script src="/_palamar/static/tr.js"></script><script src="/_palamar/kit/i18n.js"></script><script src="/_palamar/kit/ui.js"></script></body></html>`
	switch state {
	case "off":
		b.WriteString(`<p>It is turned off. Turn it on under Tools on the <a href="/#settings">Shared settings</a> page.</p>`)
		b.WriteString(end)
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(b.String()))
		return
	case "loading":
		fmt.Fprintf(&b, `<p class="muted">Starting… (%ds). This page reloads by itself.</p>`, int(time.Since(m.since).Seconds()))
	default:
		b.WriteString(`<p>It could not start:</p><pre class="box err-text">` + html.EscapeString(msg) + `</pre>`)
		b.WriteString(`<p class="muted">Fix this, then press Retry on the <a href="/">portal</a>.</p>`)
	}
	b.WriteString(end)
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
