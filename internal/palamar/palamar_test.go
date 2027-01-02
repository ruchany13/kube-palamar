package palamar

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// fakeTool is a tool page with an index, an API and a Drain.
type fakeTool struct {
	drained atomic.Bool
	hosts   []string
}

func (f *fakeTool) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<html><head><title>t</title></head><body>tool</body></html>`)
	case "/api/ping":
		server.WriteJSON(w, 200, map[string]string{"pong": r.Header.Get("X-Fake")})
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeTool) Drain(time.Duration) { f.drained.Store(true) }

type env struct {
	srv   *Server
	store *shared.Store
	tool  *fakeTool
	dir   string
	gate  chan struct{}
}

// newEnv is palamar with a file that turns every tool on.
func newEnv(t *testing.T) *env {
	t.Helper()
	e := newPalamar(t, "{}\n")
	waitFor(t, func() bool { return state(e.srv, "aaa") == "ready" && state(e.srv, "bbb") == "error" })
	return e
}

// newPalamar has file as its palamar.yaml, "" for none. Seed says what the tools' own files hold.
func newPalamar(t *testing.T, file string) *env {
	t.Helper()
	dir := t.TempDir()
	if file != "" {
		if err := os.WriteFile(filepath.Join(dir, "palamar.yaml"), []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e := &env{store: shared.NewStore(filepath.Join(dir, "palamar.yaml")), tool: &fakeTool{}, dir: dir, gate: make(chan struct{})}
	tools := []Tool{
		{Name: "aaa", Title: "Fake A", Build: func(h []string) (http.Handler, error) { e.tool.hosts = h; return e.tool, nil },
			Needs: []Need{{Cmd: "go"}, {Cmd: "no-such-command-palamar", Optional: true}}},
		{Name: "bbb", Title: "Fake B", Build: func([]string) (http.Handler, error) { return nil, errors.New("no Helmfile found") }},
		{Name: "ccc", Title: "Fake C", Build: func([]string) (http.Handler, error) { <-e.gate; return e.tool, nil }},
	}
	set := Settings{Store: e.store, Legacy: func() string { return filepath.Join(dir, "ops.yaml") },
		Seed: func() (shared.Config, error) {
			return Seed(shared.KVMView{Apps: []shared.KVMApp{{Name: "shop", Envs: []shared.AppVault{{Env: "test", Vault: "kv-shop-test-01"}}}}},
				shared.PGPView{}, shared.Helmfile{File: "~/infra/helmfile.yaml"})
		}}
	e.srv = New(tools, set, server.AllowedHosts("NO_SUCH_ENV", nil))
	t.Cleanup(func() {
		select {
		case <-e.gate:
		default:
			close(e.gate)
		}
	})
	return e
}

func state(s *Server, name string) string {
	for _, h := range s.health() {
		if h.Name == name {
			return h.State
		}
	}
	return ""
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func (e *env) do(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:8760"+path, r)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, req)
	return w
}

var api = map[string]string{"X-Palamar": "1"}

func TestToolPageGetsTheBar(t *testing.T) {
	e := newEnv(t)
	w := e.do("GET", "/aaa/", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), barTags+"</head>") {
		t.Fatalf("index: %d %s", w.Code, w.Body)
	}
	if got := w.Header().Get("Content-Length"); got != "" && got != itoa(w.Body.Len()) {
		t.Fatalf("content-length %s for %d bytes", got, w.Body.Len())
	}
	if w.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("security headers missing")
	}
	if w := e.do("GET", "/aaa", "", nil); w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "/aaa/" {
		t.Fatalf("redirect: %d %v", w.Code, w.Header())
	}
	// The API passes through with the prefix stripped; the tool sees palamar's hosts.
	w = e.do("GET", "/aaa/api/ping", "", map[string]string{"X-Fake": "1"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"pong":"1"`) {
		t.Fatalf("api: %d %s", w.Code, w.Body)
	}
	if len(e.tool.hosts) == 0 || e.tool.hosts[0] != "127.0.0.1" {
		t.Fatalf("hosts: %v", e.tool.hosts)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestToolThatFailsOrIsLoading(t *testing.T) {
	e := newEnv(t)
	w := e.do("GET", "/bbb/", "", nil)
	if w.Code != 503 || !strings.Contains(w.Body.String(), "no Helmfile found") || !strings.Contains(w.Body.String(), "Retry") {
		t.Fatalf("error page: %d %s", w.Code, w.Body)
	}
	if w := e.do("GET", "/bbb/api/state", "", nil); w.Code != 503 || !strings.Contains(w.Body.String(), "could not start") {
		t.Fatalf("error api: %d %s", w.Code, w.Body)
	}
	w = e.do("GET", "/ccc/", "", nil)
	if w.Code != 503 || !strings.Contains(w.Body.String(), `http-equiv="refresh"`) {
		t.Fatalf("loading page: %d %s", w.Code, w.Body)
	}
	if w := e.do("GET", "/ccc/api/x", "", nil); w.Code != 503 || !strings.Contains(w.Body.String(), "still starting") {
		t.Fatalf("loading api: %d %s", w.Code, w.Body)
	}
	close(e.gate)
	waitFor(t, func() bool { return state(e.srv, "ccc") == "ready" })
	if w := e.do("GET", "/ccc/", "", nil); w.Code != 200 {
		t.Fatalf("after load: %d", w.Code)
	}

	if w := e.do("POST", "/_palamar/api/tools/aaa/retry", "", api); w.Code != 409 {
		t.Fatalf("retry of a ready tool: %d", w.Code)
	}
	if w := e.do("POST", "/_palamar/api/tools/bbb/retry", "", api); w.Code != 200 {
		t.Fatalf("retry: %d %s", w.Code, w.Body)
	}
	waitFor(t, func() bool { return state(e.srv, "bbb") == "error" })

	var health []ToolHealth
	w = e.do("GET", "/_palamar/api/health", "", api)
	if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil || len(health) != 3 || health[1].Error != "no Helmfile found" {
		t.Fatalf("health: %s", w.Body)
	}
}

func TestSecurity(t *testing.T) {
	e := newEnv(t)
	if w := e.do("GET", "/_palamar/api/health", "", nil); w.Code != 403 {
		t.Fatalf("no header: %d", w.Code)
	}
	if w := e.do("GET", "/_palamar/api/health", "", map[string]string{"X-Palamar": "1", "Origin": "http://evil.example"}); w.Code != 403 {
		t.Fatalf("foreign origin: %d", w.Code)
	}
	req := httptest.NewRequest("GET", "http://evil.example/", nil)
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("host: %d", w.Code)
	}
	if w := e.do("GET", "/", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "palamar") {
		t.Fatalf("portal: %d", w.Code)
	}
	if w := e.do("GET", "/_palamar/static/bar.js", "", nil); w.Code != 200 {
		t.Fatalf("bar.js: %d", w.Code)
	}
}

type settingsResp struct {
	File         string        `json:"file"`
	SHA          string        `json:"sha"`
	Config       shared.Config `json:"config"`
	LegacyExists bool          `json:"legacy_exists"`
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSettingsEdit(t *testing.T) {
	e := newEnv(t)
	st := decode[settingsResp](t, e.do("GET", "/_palamar/api/settings", "", api))
	seed, err := e.srv.set.Seed()
	if err != nil || st.LegacyExists {
		t.Fatalf("%+v %v", st, err)
	}
	body, _ := json.Marshal(map[string]any{"sha": st.SHA, "config": seed})
	st = decode[settingsResp](t, e.do("PUT", "/_palamar/api/settings", string(body), api))
	if len(st.Config.Products) != 1 || st.Config.Helmfile.File != "~/infra/helmfile.yaml" {
		t.Fatalf("saved: %+v", st)
	}
	raw, _ := os.ReadFile(e.store.File())
	if !strings.Contains(string(raw), "kv-shop-test-01") || !strings.HasPrefix(string(raw), "# palamar") {
		t.Fatalf("file: %s", raw)
	}

	// Stale hash: rejected; invalid names: 400.
	c := st.Config
	c.Products[0].Envs[0].Prod = true
	body, _ = json.Marshal(map[string]any{"sha": "0000", "config": c})
	if w := e.do("PUT", "/_palamar/api/settings", string(body), api); w.Code != 400 || !strings.Contains(w.Body.String(), "changed since") {
		t.Fatalf("stale: %d %s", w.Code, w.Body)
	}
	bad := shared.Clone(c)
	bad.Products[0].Name = "Shop!"
	body, _ = json.Marshal(map[string]any{"sha": st.SHA, "config": bad})
	if w := e.do("PUT", "/_palamar/api/settings", string(body), api); w.Code != 400 {
		t.Fatalf("invalid: %d %s", w.Code, w.Body)
	}
	body, _ = json.Marshal(map[string]any{"sha": st.SHA, "config": c})
	st = decode[settingsResp](t, e.do("PUT", "/_palamar/api/settings", string(body), api))
	if !st.Config.Products[0].Envs[0].Prod {
		t.Fatalf("prod not saved: %+v", st.Config)
	}
	if _, err := os.Stat(e.store.File() + ".bak"); err != nil {
		t.Fatal("no backup:", err)
	}
}

func TestSettingsKeepNaming(t *testing.T) {
	e := newEnv(t)
	const file = `products: {shop: {environments: {test: {vault: kv-shop-test-01}}}}
naming: {groups: [{prefix: infra, label: Infra}]}
`
	if err := os.WriteFile(e.store.File(), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	st := decode[settingsResp](t, e.do("GET", "/_palamar/api/settings", "", api))
	put := func(config any) settingsResp {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"sha": st.SHA, "config": config})
		return decode[settingsResp](t, e.do("PUT", "/_palamar/api/settings", string(body), api))
	}
	check := func(what string) {
		t.Helper()
		if n := st.Config.Naming; n == nil || len(n.Groups) != 1 || n.Groups[0].Prefix != "infra" {
			t.Fatalf("%s: %+v", what, n)
		}
	}
	check("read")
	st = put(st.Config)
	check("saved as it was loaded")
	st = put(map[string]any{"products": st.Config.Products}) // e.g. a page from before naming
	check("saved without it")
}

func TestSettingsKeepPortAndUpgradePostgres(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile(e.store.File(), []byte(`port: 9000
hosts: [palamar.example.internal]
products:
  shop:
    environments:
      test:
        vault: kv-shop-test-01
        postgres: {admin_host: pg.example.internal, app_host: app.example.internal, app_port: 5432}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	st := decode[settingsResp](t, e.do("GET", "/_palamar/api/settings", "", api))
	if st.Config.Products[0].Envs[0].Postgres != "shop-test" {
		t.Fatalf("postgres not shown: %+v", st.Config)
	}
	c := st.Config
	c.Products[0].Envs[0].KubeContext = "shop-test"
	body, _ := json.Marshal(map[string]any{"sha": st.SHA, "config": c})
	decode[settingsResp](t, e.do("PUT", "/_palamar/api/settings", string(body), api))
	raw, _ := os.ReadFile(e.store.File())
	for _, want := range []string{"port: 9000", "palamar.example.internal", "admin_host: pg.example.internal", "kube_context: shop-test", "postgres: shop-test"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("missing %q in:\n%s", want, raw)
		}
	}
}

func TestSettingsLegacyImport(t *testing.T) {
	e := newEnv(t)
	if w := e.do("GET", "/_palamar/api/settings/legacy", "", api); w.Code != 404 {
		t.Fatalf("missing: %d", w.Code)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "ops.yaml"), []byte("products:\n  shop:\n    environments:\n      prod: {vault: kv-shop-prod-01, prod: true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := decode[struct{ Config shared.Config }](t, e.do("GET", "/_palamar/api/settings/legacy", "", api))
	if len(got.Config.Products) != 1 || !got.Config.Products[0].Envs[0].Prod {
		t.Fatalf("legacy: %+v", got.Config)
	}
	if c, _ := e.store.Get(); len(c.Products) != 0 {
		t.Fatal("import must not write")
	}
}

func TestSeedFromToolFiles(t *testing.T) {
	srv := shared.Servers{{Name: "shop-test", AdminHost: "pg.example.internal", AppHost: "app.example.internal", AppPort: 5432}}
	services := &shared.ProductPGP{Services: []shared.Service{{Role: "orders"}}}
	c, err := Seed(
		shared.KVMView{Apps: []shared.KVMApp{{Name: "shop", Envs: []shared.AppVault{{Env: "test", Vault: "kv-shop-test-01"}, {Env: "prod", Vault: "kv-shop-prod-01"}}}},
			ProdVaults: []string{"kv-shop-prod-01"}},
		shared.PGPView{PGP: shared.PGP{KeyVault: true, Servers: srv},
			Products: shared.Products{{Name: "shop", PGP: services, Envs: shared.Envs{{Name: "test", Vault: "kv-shop-test-01", Postgres: "shop-test"}}}}},
		shared.Helmfile{File: "~/infra/helmfile.yaml", Environments: map[string]shared.HelmfileEnv{"dev": {Test: true}}, TestEnvs: []string{"lab"}, Concurrency: 3})
	if err != nil {
		t.Fatal(err)
	}
	p := c.Products[0]
	if p.Name != "shop" || len(p.Envs) != 2 || p.Envs[0].Postgres != "shop-test" || !c.PGP.KeyVault || !c.Helmfile.Environments["dev"].Test || len(c.Helmfile.TestEnvs) != 1 || c.Helmfile.Concurrency != 3 || c.Helmfile.File == "" || p.PGP == nil {
		t.Fatalf("seed: %+v", c)
	}
	if kv := c.KVM(); len(kv.ProdVaults) != 1 || !p.Envs[1].Prod || len(c.Keyvault.ProdVaults) != 0 {
		t.Fatalf("prod vaults: %+v %+v", kv, c.Keyvault)
	}
	if p.Envs[0].Vault != "kv-shop-test-01" || p.Envs[1].Vault != "kv-shop-prod-01" {
		t.Fatalf("vaults: %+v", p.Envs)
	}
	// pgp.yaml without Key Vault does not clear kvm's vaults.
	c, err = Seed(shared.KVMView{Apps: []shared.KVMApp{{Name: "shop", Envs: []shared.AppVault{{Env: "test", Vault: "kv-shop-test-01"}}}}},
		shared.PGPView{PGP: shared.PGP{Servers: srv}, Products: shared.Products{{Name: "shop",
			Envs: shared.Envs{{Name: "test", Postgres: "shop-test"}, {Name: "prod", Prod: true, Postgres: "shop-test"}}}}}, shared.Helmfile{})
	if err != nil {
		t.Fatal(err)
	}
	if e := c.Products[0].Envs; len(e) != 2 || e[0].Vault != "kv-shop-test-01" || e[0].Postgres == "" || !e[1].Prod {
		t.Fatalf("merge: %+v", e)
	}
	// an empty pgp.yaml is skipped, not an error.
	if _, err := Seed(shared.KVMView{}, shared.PGPView{}, shared.Helmfile{}); err != nil {
		t.Fatal(err)
	}
}

func TestSeedTakesKVMsNaming(t *testing.T) {
	n := &eso.Naming{Template: "{env}-{app}--{scope}--{key}"}
	c, err := Seed(shared.KVMView{Naming: n}, shared.PGPView{}, shared.Helmfile{})
	if err != nil || c.Naming == nil || c.Naming.Template != n.Template {
		t.Fatalf("%+v %v", c.Naming, err)
	}
}

func TestDrainReachesTools(t *testing.T) {
	e := newEnv(t)
	e.srv.Drain(time.Second)
	if !e.tool.drained.Load() {
		t.Fatal("tool not drained")
	}
}

// What hfm asks on its own page cannot be changed, or lost, by saving this one.
func TestSettingsPageLeavesHfmsAnswers(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile(e.store.File(), []byte("helmfile: {file: ~/x.yaml, environments: {dev: {test: true, contexts: [c1]}}, test_envs: [lab], concurrency: 3}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := decode[settingsResp](t, e.do("GET", "/_palamar/api/settings", "", api))
	c := st.Config
	c.Helmfile = shared.Helmfile{File: "~/y.yaml", ProdConfirmation: new(bool), Environments: map[string]shared.HelmfileEnv{"live": {Test: true}}}
	body, _ := json.Marshal(map[string]any{"sha": st.SHA, "config": c})
	got := decode[settingsResp](t, e.do("PUT", "/_palamar/api/settings", string(body), api)).Config.Helmfile
	if got.File != "~/y.yaml" || got.ProdConfirmation != nil || len(got.Environments) != 1 || !got.Environments["dev"].Test || len(got.TestEnvs) != 1 {
		t.Fatalf("saved: %+v", got)
	}
}
