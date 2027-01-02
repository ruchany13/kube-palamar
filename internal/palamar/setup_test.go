package palamar

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

func healthNames(t *testing.T, e *env) []string {
	t.Helper()
	var hs []ToolHealth
	w := e.do("GET", "/_palamar/api/health", "", api)
	if err := json.Unmarshal(w.Body.Bytes(), &hs); err != nil {
		t.Fatalf("health: %d %s", w.Code, w.Body)
	}
	var out []string
	for _, h := range hs {
		out = append(out, h.Name)
	}
	return out
}

func (e *env) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSetupCreatesTheFileWithTheChosenTools(t *testing.T) {
	e := newPalamar(t, "")
	st := decode[setupState](t, e.do("GET", "/_palamar/api/setup", "", api))
	if !st.Needed || st.Error != "" || st.Found == nil || len(st.Found.Products) != 1 || len(st.Tools) != 3 {
		t.Fatalf("setup state: %+v", st)
	}
	needs := st.Tools[0].Needs
	if len(needs) != 2 || needs[0].Path == "" || needs[1].Path != "" || !needs[1].Optional {
		t.Fatalf("needs: %+v", needs)
	}
	for _, body := range []string{`{"tools":[]}`, `{"tools":["zzz"]}`} {
		if w := e.do("POST", "/_palamar/api/setup", body, api); w.Code != 400 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if got := healthNames(t, e); len(got) != 0 || e.store.Active() {
		t.Fatalf("nothing may start or be written before setup: %v", got)
	}

	if w := e.do("POST", "/_palamar/api/setup", `{"tools":["ccc","aaa"]}`, api); w.Code != 200 {
		t.Fatalf("setup: %d %s", w.Code, w.Body)
	}
	c, ok := e.store.Get()
	if !ok || strings.Join(c.Tools, ",") != "aaa,ccc" || c.Helmfile.File != "~/infra/helmfile.yaml" || len(c.Products) != 1 {
		t.Fatalf("written: %+v", c)
	}
	if got := strings.Join(healthNames(t, e), ","); got != "aaa,ccc" {
		t.Fatalf("health after setup: %s", got)
	}
	if w := e.do("GET", "/bbb/", "", nil); w.Code != 404 || !strings.Contains(w.Body.String(), "turned off") {
		t.Fatalf("off page: %d %s", w.Code, w.Body)
	}
	if w := e.do("GET", "/bbb/api/x", "", nil); w.Code != 404 || !strings.Contains(w.Body.String(), "turned off") {
		t.Fatalf("off api: %d %s", w.Code, w.Body)
	}
	if w := e.do("POST", "/_palamar/api/setup", `{"tools":["aaa"]}`, api); w.Code != 409 {
		t.Fatalf("second setup: %d", w.Code)
	}
	if st := decode[setupState](t, e.do("GET", "/_palamar/api/setup", "", api)); st.Needed {
		t.Fatalf("setup after: %+v", st)
	}
}

// Whoever goes past the setup page gets the same file.
func TestTheFirstToolOpenedCreatesTheFile(t *testing.T) {
	for _, path := range []string{"/aaa/", "/aaa/api/ping"} {
		e := newPalamar(t, "")
		e.do("GET", path, "", nil)
		if c, ok := e.store.Get(); !ok || len(c.Products) != 1 || len(c.Tools) != 0 {
			t.Fatalf("%s: %+v", path, c)
		}
		waitFor(t, func() bool { return state(e.srv, "aaa") == "ready" })
		if w := e.do("GET", "/aaa/", "", nil); w.Code != 200 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	const own = "# mine\nhelmfile: {file: ~/x.yaml}\n"
	e := newPalamar(t, own)
	e.do("GET", "/aaa/", "", nil)
	if b, _ := os.ReadFile(e.store.File()); string(b) != own {
		t.Fatalf("an existing file was changed: %s", b)
	}
}

// The tools' own files come first, then the earlier ops config, then an empty start. Production is protected in each.
func TestWhatANewFileStartsFrom(t *testing.T) {
	const ops = "products: {blog: {environments: {prod: {vault: kv-blog-prod-01, prod: true}}}}\nkeyvault: {prod_confirmation: false}\nhelmfile: {file: ~/ops.yaml, prod_confirmation: false}\n"
	own := shared.Config{Products: shared.Products{{Name: "shop", Envs: shared.Envs{{Name: "test", Vault: "kv-shop-test-01"}}}},
		Keyvault: shared.Keyvault{Features: shared.Features{ProdConfirmation: shared.Bool(false)}}, Helmfile: shared.Helmfile{ProdConfirmation: shared.Bool(false)}}
	for name, x := range map[string]struct {
		own     shared.Config
		ops     string
		product string
	}{
		"own files":                             {own, ops, "shop"},
		"ops":                                   {shared.Config{}, ops, "blog"},
		"nothing":                               {shared.Config{}, "", ""},
		"own files, no ops":                     {own, "", "shop"},
		"ops cannot be read, but is not needed": {own, "products: [", "shop"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newPalamar(t, "")
			e.srv.set.Seed = func() (shared.Config, error) { return shared.Clone(x.own), nil }
			if x.ops != "" {
				e.write(t, "ops.yaml", x.ops)
			}
			st := decode[setupState](t, e.do("GET", "/_palamar/api/setup", "", api))
			if (st.Found != nil) != (x.product != "") {
				t.Fatalf("shown: %+v", st.Found)
			}
			if w := e.do("POST", "/_palamar/api/setup", `{"tools":["aaa"]}`, api); w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			c, _ := e.store.Get()
			if x.product == "" && len(c.Products) != 0 || x.product != "" && (len(c.Products) != 1 || c.Products[0].Name != x.product) {
				t.Errorf("products: %+v", c.Products)
			}
			if !c.Keyvault.ProdConfirmationOn() || c.Helmfile.ProdConfirmation != nil {
				t.Error("a new file must protect production")
			}
			// A new installation starts plain, and the file says so.
			if x.product == "" && c.Keyvault.NamingOn() {
				t.Errorf("%+v", c.Keyvault)
			}
		})
	}
}

func TestSettingsThatCannotBeReadStopSetup(t *testing.T) {
	for name, seed := range map[string]func() (shared.Config, error){
		"own file": func() (shared.Config, error) { return shared.Config{}, errors.New("kvm.yaml: line 1: broken") },
		"ops":      func() (shared.Config, error) { return shared.Config{}, nil },
	} {
		t.Run(name, func(t *testing.T) {
			e := newPalamar(t, "")
			e.srv.set.Seed = seed
			e.write(t, "ops.yaml", "products: [")
			if st := decode[setupState](t, e.do("GET", "/_palamar/api/setup", "", api)); !st.Needed || !strings.Contains(st.Error, "nothing was written") || !strings.Contains(st.Error, "line 1") {
				t.Errorf("the page must say why: %+v", st)
			}
			if w := e.do("POST", "/_palamar/api/setup", `{"tools":["aaa"]}`, api); w.Code != 409 {
				t.Errorf("setup: %d", w.Code)
			}
			if w := e.do("GET", "/aaa/", "", nil); w.Code != 302 || w.Header().Get("Location") != "/" {
				t.Errorf("a tool leads to the setup page: %d", w.Code)
			}
			if w := e.do("GET", "/aaa/api/ping", "", nil); w.Code != 503 {
				t.Errorf("api: %d", w.Code)
			}
			if files, _ := filepath.Glob(filepath.Join(e.dir, "*")); len(files) != 1 {
				t.Errorf("written: %v", files)
			}
		})
	}
}

func TestToolTurnedOffAtStartIsBuiltWhenTurnedOn(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "palamar.yaml")
	if err := os.WriteFile(path, []byte("tools: [aaa]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var builds atomic.Int32
	tool := &fakeTool{}
	e := &env{store: shared.NewStore(path), tool: tool, dir: dir}
	e.srv = New([]Tool{
		{Name: "aaa", Title: "A", Build: func([]string) (http.Handler, error) { return tool, nil }},
		{Name: "bbb", Title: "B", Build: func([]string) (http.Handler, error) { builds.Add(1); return nil, errors.New("broken") }},
	}, Settings{Store: e.store}, server.AllowedHosts("NO_SUCH_ENV", nil))
	waitFor(t, func() bool { return state(e.srv, "aaa") == "ready" })
	if got := strings.Join(healthNames(t, e), ","); got != "aaa" || builds.Load() != 0 {
		t.Fatalf("at start: %s, %d builds", got, builds.Load())
	}

	_, sha, _ := e.store.Raw()
	if w := e.do("PUT", "/_palamar/api/settings", `{"sha":"`+sha+`","config":{"tools":["aaa","nope"]}}`, api); w.Code != 400 {
		t.Fatalf("unknown tool: %d %s", w.Code, w.Body)
	}
	if w := e.do("PUT", "/_palamar/api/settings", `{"sha":"`+sha+`","config":{"tools":["aaa","bbb"]}}`, api); w.Code != 200 {
		t.Fatalf("turn on: %d %s", w.Code, w.Body)
	}
	waitFor(t, func() bool { return state(e.srv, "bbb") == "error" })
	if builds.Load() != 1 {
		t.Fatalf("builds: %d", builds.Load())
	}
}

// Only kvm's page turns the protection off: it warns and asks first.
func TestSharedSettingsCannotTurnKVMsProtectionOff(t *testing.T) {
	e := newEnv(t)
	put := func(on string) {
		st := decode[settingsResp](t, e.do("GET", "/_palamar/api/settings", "", api))
		if w := e.do("PUT", "/_palamar/api/settings", `{"sha":"`+st.SHA+`","config":{"keyvault":{"prod_confirmation":`+on+`}}}`, api); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	put("false")
	if c, _ := e.store.Get(); !c.Keyvault.ProdConfirmationOn() {
		t.Fatal("turned off")
	}
	if err := os.WriteFile(e.store.File(), []byte("keyvault: {prod_confirmation: false}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	put("true")
	if c, _ := e.store.Get(); c.Keyvault.ProdConfirmationOn() {
		t.Fatal("an older page must not change it either")
	}
}
