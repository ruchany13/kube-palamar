package kvm

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

var simple = shared.Simple()

func TestPlainKVM(t *testing.T) {
	names := []string{"shop-prod--api--A", "platform--x--y", "mail-host", "Mail-Port", "mail-a", "mail-b", "mail-c"}
	c := newClient(t, newFake(names...), nil, Config{Apps: Apps{{Name: "shop", Envs: []EnvVault{{"test", "kv-t"}}}},
		Features: shared.Features{UseNaming: shared.Bool(false), Filters: []shared.Filter{{Match: "mail-*", Label: "Mail"}, {Match: "*--*", Label: "Two"}, {Match: "nothing*"}, {Match: "shop-prod--api--*", Hidden: true}}}})
	var r struct {
		Prod    bool
		Naming  *eso.Convention
		Presets []Preset
		Secrets []struct{ ESO *ESOName }
	}
	c.req("GET", "/api/vaults/kv-x-test-01/secrets", nil, hd).json(t, &r)
	if r.Naming != nil || len(r.Secrets) != 7 || r.Secrets[0].ESO != nil {
		t.Fatalf("names must not be read: %+v", r)
	}
	if !r.Prod {
		t.Error("a vault nobody marked is production")
	}
	eq(t, r.Presets, []Preset{{Kind: "filter", ID: "*--*", Label: "Two", Names: []string{"platform--x--y", "shop-prod--api--A"}, Match: "*--*", Named: true}, {Kind: "filter", ID: "Mail-*", Label: "Mail", Names: []string{"Mail-Port", "mail-a", "mail-b", "mail-c", "mail-host"}, Match: "Mail-*", Found: true, Named: true}}, "filters")

	var det map[string]any
	c.req("GET", "/api/vaults/kv-x-test-01/secrets/shop-prod--api--A", nil, hd).json(t, &det)
	if det["eso"] != nil || det["props"] == nil {
		t.Fatalf("%v", det)
	}
	for _, r := range []resp{c.req("GET", "/api/compare?app=shop&base=test", nil, hd),
		c.req("POST", "/api/build-name", map[string]any{"scope": "a", "key": "b"}, hd)} {
		if r.code != 409 || !strings.Contains(string(r.body), "turned off in kvm's settings") {
			t.Errorf("%d %s", r.code, r.body)
		}
	}
	// The vaults of the apps stay known: the MCP server lists them.
	if r := c.req("GET", "/api/compare/apps", nil, hd); r.code != 200 || !strings.Contains(string(r.body), "kv-t") {
		t.Errorf("apps: %d %s", r.code, r.body)
	}
}

func TestExternalSecretsCanBeTurnedOff(t *testing.T) {
	c := newClient(t, newFake("a"), &fakeKube{}, Config{NonProdVaults: []string{"kv-t-test"}, Features: shared.Features{ExternalSecrets: shared.Bool(false)}})
	for _, r := range []resp{c.req("GET", "/api/vaults/kv-t-test/externalsecrets?name=a", nil, hd),
		c.req("POST", "/api/vaults/kv-t-test/force-sync", map[string]string{"secret": "a"}, hd)} {
		if r.code != 409 {
			t.Errorf("%d %s", r.code, r.body)
		}
	}
	for _, x := range []struct {
		kube       Kube
		f          shared.Features
		naming, es bool
	}{
		{&fakeKube{}, shared.Features{}, true, true},
		{&fakeKube{}, simple, false, true},
		{&fakeKube{}, shared.Features{ExternalSecrets: shared.Bool(false)}, true, false},
		{nil, shared.Features{}, true, false},
	} {
		var got map[string]any
		newClient(t, newFake(), x.kube, Config{Features: x.f}).req("GET", "/api/state", nil, hd).json(t, &got)
		if got["naming"] != x.naming || got["external_secrets"] != x.es || got["prod_confirmation"] != true || got["show_filters"] != true {
			t.Errorf("%+v", got)
		}
	}
}

// A file from before the setting keeps the name layout on; without any file kvm starts plain.
func TestDefaultModes(t *testing.T) {
	for what, x := range map[string]struct {
		own, shared string
		on          bool
	}{
		"no file":         {"", "", false},
		"old kvm.yaml":    {"port: 9100\n", "", true},
		"old shared file": {"", "products: {}\n", true},
		"plain kvm.yaml":  {"use_naming: false\n", "", false},
		"plain shared":    {"use_naming: true\n", "keyvault: {use_naming: false}\n", false},
	} {
		dir := t.TempDir()
		for name, body := range map[string]string{"kvm.yaml": x.own, "palamar.yaml": x.shared} {
			if body != "" {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		src := NewSource(filepath.Join(dir, "kvm.yaml"), shared.NewStore(filepath.Join(dir, "palamar.yaml")))
		eq(t, src.Get().NamingOn(), x.on, what)
		if x.own != "" && x.shared == "" {
			v, _ := src.OwnView()
			if v.Features.UseNaming == nil || *v.Features.UseNaming != x.on {
				t.Errorf("%s: a palamar.yaml made from it must say so", what)
			}
		}
		// A save that does not mention the mode keeps it, and a new file says it.
		_, sha, _ := src.Raw()
		if err := src.Save(Config{NonProdVaults: []string{"kv-sandbox"}}, sha); err != nil {
			t.Fatal(err)
		}
		eq(t, src.Get().NamingOn(), x.on, what+" after a save")
	}
}

func TestSwitchingModesKeepsTheSettings(t *testing.T) {
	for _, useShared := range []bool{false, true} {
		dir := t.TempDir()
		t.Setenv("OPS_CONFIG", filepath.Join(dir, "ops.yaml"))
		src := NewSource(filepath.Join(dir, "kvm.yaml"), shared.NewStore(filepath.Join(dir, "palamar.yaml")))
		if useShared {
			if err := os.WriteFile(src.Shared.File(), []byte("products: {}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		c := &client{t: t, h: NewServer(newFake(), nil, src.Get, server.AllowedHosts("KVM_TEST_HOSTS", nil), src)}
		cfg := settingsJSON{Apps: []appJSON{{App: "shop", Envs: []EnvVault{{"test", "kv-shop-test-01"}}}}, Naming: &envFirst,
			Features: shared.Features{UseNaming: shared.Bool(true), Filters: []shared.Filter{{Match: "mail-*", Label: "Mail"}}}}
		for _, on := range []bool{true, false, true} {
			cfg.UseNaming = &on
			_, sha, _ := src.Raw()
			var st struct{ Config settingsJSON }
			r := c.req("PUT", "/api/settings", map[string]any{"sha": sha, "config": cfg}, hd)
			if r.code != 200 {
				t.Fatalf("%d %s", r.code, r.body)
			}
			r.json(t, &st)
			cfg = st.Config // as the page does
			got := src.Get()
			eq(t, got.NamingOn(), on, "mode")
			if !reflect.DeepEqual(got.Naming, &envFirst) || len(got.Apps) != 1 || len(got.Filters) != 1 {
				t.Fatalf("lost: %+v", got)
			}
		}
		cfg.Filters = []shared.Filter{}
		_, sha, _ := src.Raw()
		if r := c.req("PUT", "/api/settings", map[string]any{"sha": sha, "config": cfg}, hd); r.code != 200 || len(src.Get().Filters) != 0 {
			t.Fatalf("filters must go when the page sends none: %s", r.body)
		}
		cfg.Filters = []shared.Filter{{Match: "a b"}}
		_, sha, _ = src.Raw()
		if r := c.req("PUT", "/api/settings", map[string]any{"sha": sha, "config": cfg}, hd); r.code != 422 {
			t.Fatalf("a bad filter: %d", r.code)
		}
	}
}

// The platform group: files from before the naming settings keep it whatever is saved, new ones never had it.
func TestThePlatformGroupOfEarlierFiles(t *testing.T) {
	names := join(many(5, "platform--x--", "platform--z--"), many(11, "shop-test--api--"))
	buttons := func(c *client) (out []string) {
		var r struct{ Presets []Preset }
		c.req("GET", "/api/vaults/kv-x/secrets", nil, hd).json(t, &r)
		for _, p := range r.Presets {
			out = append(out, p.Kind+" "+p.Label)
		}
		return out
	}
	infra := []string{"platform Infra", "app shop-test"}
	plain := []string{"app shop-test", "filter platform"}
	for what, x := range map[string]struct {
		own, shared string
		want        []string
	}{
		"earlier shared file":    {"", "products: {}\n", infra},
		"with other naming keys": {"", "products: {}\nnaming: {shared_scope: shared}\n", infra},
		"earlier kvm.yaml":       {"port: 9100\n", "", infra},
		"no file":                {"", "", plain},
		"new shared file":        {"", "keyvault: {use_naming: false}\n", plain},
		"new kvm.yaml":           {"use_naming: false\n", "", plain},
		"earlier, without any":   {"", "products: {}\nnaming: {groups: []}\n", plain},
	} {
		c, src := files(t, x.shared, newFake(names...), nil)
		if x.own != "" {
			if err := os.WriteFile(src.Own.Path, []byte(x.own), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		save := func(use bool) {
			t.Helper()
			_, sha, _ := src.Raw()
			cfg := toSettingsJSON(src.Get())
			cfg.UseNaming = &use
			if r := c.req("PUT", "/api/settings", map[string]any{"sha": sha, "config": cfg}, hd); r.code != 200 {
				t.Fatalf("%s: %d %s", what, r.code, r.body)
			}
		}
		if src.Get().NamingOn() {
			eq(t, buttons(c), x.want, what+", untouched")
		}
		c.req("PUT", "/api/vault-marks", map[string]any{"vaults": map[string]string{"kv-x": "test"}}, hd)
		save(false)
		c.req("PUT", "/api/filters", map[string]any{"show": true}, hd)
		save(true)
		eq(t, buttons(c), x.want, what+", after saves")
	}
}
