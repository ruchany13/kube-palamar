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

func TestSetupCreatesTheFileWithTheChosenTools(t *testing.T) {
	e := newEnv(t)
	var st setupState
	w := e.do("GET", "/_palamar/api/setup", "", api)
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || !st.Needed || st.Seed == nil || len(st.Seed.Products) != 1 || len(st.Tools) != 3 {
		t.Fatalf("setup state: %s", w.Body)
	}
	needs := st.Tools[0].Needs
	if len(needs) != 2 || needs[0].Path == "" || needs[1].Path != "" || !needs[1].Optional {
		t.Fatalf("needs: %+v", needs)
	}
	for body, code := range map[string]int{
		`{"tools":[],"start":"tools"}`:       400,
		`{"tools":["zzz"],"start":"tools"}`:  400,
		`{"tools":["aaa"],"start":"what"}`:   400,
		`{"tools":["aaa"],"start":"legacy"}`: 404, // no ops.yaml in the test dir
	} {
		if w := e.do("POST", "/_palamar/api/setup", body, api); w.Code != code {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if e.store.Active() {
		t.Fatal("a rejected setup wrote the file")
	}

	w = e.do("POST", "/_palamar/api/setup", `{"tools":["ccc","aaa"],"start":"tools","helmfile":"~/other/helmfile.yaml"}`, api)
	if w.Code != 200 {
		t.Fatalf("setup: %d %s", w.Code, w.Body)
	}
	c, ok := e.store.Get()
	if !ok || strings.Join(c.Tools, ",") != "aaa,ccc" || c.Helmfile.File != "~/other/helmfile.yaml" || len(c.Products) != 1 {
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
	if w := e.do("POST", "/_palamar/api/setup", `{"tools":["aaa"],"start":"empty"}`, api); w.Code != 409 {
		t.Fatalf("second setup: %d", w.Code)
	}
	w = e.do("GET", "/_palamar/api/setup", "", api)
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || st.Needed {
		t.Fatalf("setup after: %s", w.Body)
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

// A new installation starts plain, and the file says so.
func TestSetupStartsKVMPlain(t *testing.T) {
	e := newEnv(t)
	if w := e.do("POST", "/_palamar/api/setup", `{"tools":["aaa"],"start":"empty"}`, api); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if c, _ := e.store.Get(); c.Keyvault.UseNaming == nil || *c.Keyvault.UseNaming {
		t.Errorf("%+v", c.Keyvault)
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
	for range 2 { // a new file, then an existing one
		put("false")
		if c, _ := e.store.Get(); !c.Keyvault.ProdConfirmationOn() {
			t.Fatal("turned off")
		}
	}
	if err := os.WriteFile(e.store.File(), []byte("keyvault: {prod_confirmation: false}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	put("true")
	if c, _ := e.store.Get(); c.Keyvault.ProdConfirmationOn() {
		t.Fatal("an older page must not change it either")
	}
}
