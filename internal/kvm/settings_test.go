package kvm

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

func eq(t *testing.T, got, want any, what string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: got %#v, want %#v", what, got, want)
	}
}

const legacyFile = `products:
  shop:
    environments:
      test:
        vault: kv-shop-test-01
        kube_context: shop-test
        prod: false
      stage:
        vault: kv-shop-test-01
        kube_context: shop-stage
        prod: false
      prod:
        vault: kv-shop-prod-01
        kube_context: shop-prod
        prod: true
  blog:
    environments:
      dev:
        vault: ""
helmfile:
  file: ~/infra/helmfile.yaml
keyvault:
  prod_vaults: [kv-legacy-prod]
  non_prod_vaults: [kv-sandbox-01, kv-shop-prod-01]
  kube_contexts:
    kv-sandbox-01: sandbox
`

func TestImportLegacySettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(legacyFile), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := ImportLegacy(path)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, len(c.Apps), 1, "apps without vaults are dropped")
	eq(t, c.Apps[0].Name, "shop", "app")
	eq(t, c.Apps[0].Envs, []EnvVault{{"test", "kv-shop-test-01"}, {"stage", "kv-shop-test-01"}, {"prod", "kv-shop-prod-01"}}, "env order")
	eq(t, c.ProdVaults, []string{"kv-legacy-prod", "kv-shop-prod-01"}, "prod vaults")
	eq(t, c.NonProdVaults, []string{"kv-sandbox-01"}, "a prod env's vault is never non-prod")
	// kv-shop-test-01 is read from two contexts: left to discovery.
	eq(t, c.KubeContexts, map[string]string{"kv-shop-prod-01": "shop-prod", "kv-sandbox-01": "sandbox"}, "contexts")
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportLegacy(filepath.Join(t.TempDir(), "missing.yaml")); server.StatusOf(err, 0) != 404 {
		t.Fatalf("missing file: %v", err)
	}
}

func TestValidateRejectsBadSettings(t *testing.T) {
	good := Config{Apps: Apps{{Name: "shop", Envs: []EnvVault{{"test", "kv-shop-test-01"}}}}}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string]Config{
		"app name":       {Apps: Apps{{Name: "Shop App", Envs: []EnvVault{{"test", "kv-a1"}}}}},
		"dash in app":    {Apps: Apps{{Name: "my-shop", Envs: []EnvVault{{"test", "kv-a1"}}}}},
		"dash in env":    {Apps: Apps{{Name: "shop", Envs: []EnvVault{{"pre-prod", "kv-a1"}}}}},
		"no envs":        {Apps: Apps{{Name: "shop"}}},
		"duplicate app":  {Apps: Apps{{Name: "shop", Envs: []EnvVault{{"t", "kv-a1"}}}, {Name: "shop", Envs: []EnvVault{{"t", "kv-a1"}}}}},
		"duplicate env":  {Apps: Apps{{Name: "shop", Envs: []EnvVault{{"t", "kv-a1"}, {"t", "kv-a2"}}}}},
		"vault name":     {Apps: Apps{{Name: "shop", Envs: []EnvVault{{"t", "kv_a!"}}}}},
		"both lists":     {ProdVaults: []string{"kv-a1"}, NonProdVaults: []string{"kv-a1"}},
		"context":        {KubeContexts: map[string]string{"kv-a1": "bad context"}},
		"context vault":  {KubeContexts: map[string]string{"x": "ctx"}},
		"prod list name": {ProdVaults: []string{"not a vault"}},
	} {
		if err := c.Validate(); err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
}

func TestSaveKeepsPortHostsAndOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "palamar", "kvm.yaml")
	live := NewLiveConfig(path)
	c := Config{ProdVaults: []string{"kv-b-prod", "kv-a-prod"},
		Apps: Apps{{Name: "zeta", Envs: []EnvVault{{"test", "kv-z-test"}, {"prod", "kv-a-prod"}}}, {Name: "alpha", Envs: []EnvVault{{"test", "kv-x-test"}}}}}
	if err := live.Save(c, ""); err != nil {
		t.Fatal(err)
	}
	got := live.Get()
	eq(t, got.Apps[0].Name, "zeta", "app order is kept")
	eq(t, got.Apps[0].Envs[1], EnvVault{"prod", "kv-a-prod"}, "env order is kept")
	eq(t, got.ProdVaults, []string{"kv-a-prod", "kv-b-prod"}, "prod vaults")

	// A hand-written port and hosts survive a save from the page.
	if err := os.WriteFile(path, []byte("port: 9100\nhosts: [kvm.box.internal]\napps:\n  old:\n    test: kv-old-test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, sha, _ := live.Raw()
	if err := live.Save(Config{NonProdVaults: []string{"kv-sandbox"}}, "stale"); err == nil {
		t.Fatal("a stale hash must not overwrite the file")
	}
	if err := live.Save(Config{NonProdVaults: []string{"kv-sandbox"}}, sha); err != nil {
		t.Fatal(err)
	}
	got = live.Get()
	eq(t, got.Port, 9100, "port")
	eq(t, got.Hosts, []string{"kvm.box.internal"}, "hosts")
	eq(t, len(got.Apps), 0, "apps replaced")
	bak, _ := os.ReadFile(path + ".bak")
	if !strings.Contains(string(bak), "kv-old-test") {
		t.Fatal("the previous file must be kept as .bak")
	}
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
	if err := live.Save(Config{ProdVaults: []string{"bad name"}}, ""); err == nil {
		t.Fatal("invalid settings must not be saved")
	}
}

func TestSettingsAPI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPS_CONFIG", filepath.Join(dir, "ops.yaml"))
	live := NewLiveConfig(filepath.Join(dir, "kvm.yaml"))
	h := NewServer(newFake(), nil, live.Get, server.AllowedHosts("KVM_TEST_HOSTS", nil), live)
	c := &client{t: t, h: h}

	var st struct {
		Writable bool   `json:"writable"`
		SHA      string `json:"sha"`
		Exists   bool   `json:"exists"`
		Legacy   struct {
			Found bool `json:"found"`
		} `json:"legacy"`
		Config settingsJSON `json:"config"`
	}
	c.req("GET", "/api/settings", nil, hd).json(t, &st)
	if !st.Writable || st.Exists || st.Legacy.Found || len(st.Config.Apps) != 0 {
		t.Fatalf("empty state: %+v", st)
	}
	if r := c.req("GET", "/api/settings/legacy", nil, hd); r.code != 404 {
		t.Fatalf("legacy without file: %d", r.code)
	}

	if err := os.WriteFile(filepath.Join(dir, "ops.yaml"), []byte(legacyFile), 0o600); err != nil {
		t.Fatal(err)
	}
	var imp struct {
		Config settingsJSON `json:"config"`
	}
	c.req("GET", "/api/settings/legacy", nil, hd).json(t, &imp)
	eq(t, imp.Config.Apps[0].App, "shop", "imported app")

	// Without the API header the write is refused.
	if r := c.req("PUT", "/api/settings", map[string]any{"sha": "", "config": imp.Config}, nil); r.code != 403 {
		t.Fatalf("no header: %d", r.code)
	}
	r := c.req("PUT", "/api/settings", map[string]any{"sha": st.SHA, "config": imp.Config}, hd)
	if r.code != 200 {
		t.Fatalf("save: %d %s", r.code, r.body)
	}
	r.json(t, &st)
	if !st.Exists || st.SHA == "" || !st.Legacy.Found {
		t.Fatalf("after save: %+v", st)
	}
	// The comparison picks the new apps up at once.
	var apps []map[string]any
	c.req("GET", "/api/compare/apps", nil, hd).json(t, &apps)
	if len(apps) != 1 || apps[0]["app"] != "shop" {
		t.Fatalf("compare apps: %v", apps)
	}
	if r := c.req("PUT", "/api/settings", map[string]any{"sha": "old", "config": imp.Config}, hd); r.code != 422 {
		t.Fatalf("stale save: %d", r.code)
	}

	ro := newClient(t, newFake(), nil, Config{})
	if r := ro.req("PUT", "/api/settings", map[string]any{"config": imp.Config}, hd); r.code != 501 {
		t.Fatalf("read-only: %d", r.code)
	}
}

func TestSettingsUseSharedFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPS_CONFIG", filepath.Join(dir, "ops.yaml"))
	if err := os.WriteFile(filepath.Join(dir, "kvm.yaml"), []byte("port: 9100\napps:\n  old:\n    test: kv-old-test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := NewSource(filepath.Join(dir, "kvm.yaml"), shared.NewStore(filepath.Join(dir, "palamar.yaml")))
	eq(t, src.Get().Apps[0].Name, "old", "without the shared file kvm.yaml is used")

	sharedFile := `products:
  shop:
    environments:
      test: {vault: kv-shop-test-01, kube_context: shop-test, namespace: shop-test}
      prod:
        vault: kv-shop-prod-01
        prod: true
        postgres: {admin_host: pg.example.internal, app_host: pg.example.internal, app_port: 6432}
`
	if err := os.WriteFile(filepath.Join(dir, "palamar.yaml"), []byte(sharedFile), 0o600); err != nil {
		t.Fatal(err)
	}
	got := src.Get()
	eq(t, got.Port, 9100, "port still comes from kvm.yaml")
	eq(t, got.Apps[0].Name, "shop", "apps come from the shared file")
	eq(t, got.ProdVaults, []string{"kv-shop-prod-01"}, "prod env vaults are production")
	eq(t, got.KubeContexts["kv-shop-test-01"], "shop-test", "env kube context")

	h := NewServer(newFake(), nil, src.Get, server.AllowedHosts("KVM_TEST_HOSTS", nil), src)
	c := &client{t: t, h: h}
	var st struct {
		SHA    string       `json:"sha"`
		Shared bool         `json:"shared"`
		File   string       `json:"file"`
		Config settingsJSON `json:"config"`
	}
	c.req("GET", "/api/settings", nil, hd).json(t, &st)
	eq(t, st.Shared, true, "shared flag")
	eq(t, st.File, filepath.Join(dir, "palamar.yaml"), "file in use")
	st.Config.Apps[0].Envs = append(st.Config.Apps[0].Envs, EnvVault{"stage", "kv-shop-test-01"})
	if r := c.req("PUT", "/api/settings", map[string]any{"sha": st.SHA, "config": st.Config}, hd); r.code != 200 {
		t.Fatalf("save: %d %s", r.code, r.body)
	}
	sc, _ := src.Shared.Get()
	prod, _ := sc.Products[0].Envs.Find("prod")
	if _, ok := sc.Products[0].Envs.Find("stage"); !ok || prod.Postgres == "" || len(sc.PGP.Servers) == 0 {
		t.Fatalf("shared file after save: %+v", sc.Products)
	}
	kvmFile, _ := os.ReadFile(filepath.Join(dir, "kvm.yaml"))
	if !strings.Contains(string(kvmFile), "kv-old-test") {
		t.Fatal("kvm.yaml must stay untouched")
	}
}
