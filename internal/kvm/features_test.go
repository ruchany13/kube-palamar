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
	names := []string{"shop-prod--api--A", "platform--x--y", "mail-host", "Mail-Port"}
	c := newClient(t, newFake(names...), nil, Config{Apps: Apps{{Name: "shop", Envs: []EnvVault{{"test", "kv-t"}}}},
		Features: shared.Features{UseNaming: shared.Bool(false), Filters: []shared.Filter{{Match: "mail-*", Label: "Mail"}, {Match: "*--*"}, {Match: "nothing*"}}}})
	var r struct {
		Prod    bool
		Naming  *eso.Convention
		Presets []Preset
		Secrets []struct{ ESO *ESOName }
	}
	c.req("GET", "/api/vaults/kv-x-test-01/secrets", nil, hd).json(t, &r)
	if r.Naming != nil || len(r.Secrets) != 4 || r.Secrets[0].ESO != nil {
		t.Fatalf("names must not be read: %+v", r)
	}
	if !r.Prod {
		t.Error("the production guess must not depend on the mode")
	}
	m, d := "^mail-.*$", "^.*--.*$"
	eq(t, r.Presets, []Preset{{Kind: "filter", ID: "mail-*", Label: "Mail", Regex: &m, Count: 2}, {Kind: "filter", ID: "*--*", Label: "*--*", Regex: &d, Count: 2}}, "filters")

	var det map[string]any
	c.req("GET", "/api/vaults/kv-x-test-01/secrets/shop-prod--api--A", nil, hd).json(t, &det)
	if det["eso"] != nil || det["related"] != nil || det["props"] == nil {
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

// Whatever a vault counts as with the name layout, it counts as without it.
func TestProdGuardIsTheSameInBothModes(t *testing.T) {
	for _, names := range [][]string{nil, {"shop-prod--api--A"}, {"prod-shop--api--A"}, {"shop-test--api--A"}, {"mail-host"}} {
		for _, n := range []*eso.Naming{nil, &envFirst, {Template: "broken"}} {
			for _, vault := range []string{"kv-unknown-01", "kv-prod-01", "kv-x-test-01", "kv-listed-prod", "kv-listed-not"} {
				var got [2]bool
				for i, on := range []bool{true, false} {
					c := newClient(t, newFake(names...), nil, Config{Naming: n, ProdVaults: []string{"kv-listed-prod"}, NonProdVaults: []string{"kv-listed-not"},
						Features: shared.Features{UseNaming: &on}})
					var st struct{ Prod bool }
					c.req("GET", "/api/vaults/"+vault+"/write-status", nil, hd).json(t, &st)
					got[i] = st.Prod
					if r := c.req("DELETE", "/api/vaults/"+vault+"/secrets/x", nil, hd); (r.code == 428) != st.Prod {
						t.Errorf("%s: prod %v but delete answers %d", vault, st.Prod, r.code)
					}
				}
				if got[0] != got[1] {
					t.Errorf("%s %v: %v with the layout, %v without", vault, names, got[0], got[1])
				}
			}
		}
	}
}

func TestExternalSecretsCanBeTurnedOff(t *testing.T) {
	c := newClient(t, newFake("a"), &fakeKube{}, Config{Features: shared.Features{ExternalSecrets: shared.Bool(false)}})
	for _, r := range []resp{c.req("GET", "/api/vaults/kv-t-test/externalsecrets?name=a", nil, hd),
		c.req("POST", "/api/vaults/kv-t-test/force-sync", map[string]string{"secret": "a"}, hd)} {
		if r.code != 409 {
			t.Errorf("%d %s", r.code, r.body)
		}
	}
	for _, x := range []struct {
		kube Kube
		f    shared.Features
		want map[string]bool
	}{
		{&fakeKube{}, shared.Features{}, map[string]bool{"naming": true, "external_secrets": true}},
		{&fakeKube{}, simple, map[string]bool{"naming": false, "external_secrets": true}},
		{&fakeKube{}, shared.Features{ExternalSecrets: shared.Bool(false)}, map[string]bool{"naming": true, "external_secrets": false}},
		{nil, shared.Features{}, map[string]bool{"naming": true, "external_secrets": false}},
	} {
		var got map[string]bool
		newClient(t, newFake(), x.kube, Config{Features: x.f}).req("GET", "/api/features", nil, hd).json(t, &got)
		eq(t, got, x.want, "features")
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
		if x.shared == "" {
			v := src.OwnView()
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
