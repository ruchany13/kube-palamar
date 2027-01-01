package kvm

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/pgp"
)

// files is kvm on real settings files; body is the shared file, "" for none.
func files(t *testing.T, body string, b Backend, k Kube) (*client, *Source) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("OPS_CONFIG", filepath.Join(dir, "ops.yaml"))
	src := NewSource(filepath.Join(dir, "kvm.yaml"), shared.NewStore(filepath.Join(dir, "palamar.yaml")))
	if body != "" {
		if err := os.WriteFile(src.Shared.File(), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &client{t: t, h: NewServer(b, k, src.Get, server.AllowedHosts("KVM_TEST_HOSTS", nil), src)}, src
}

func (c *client) mark(vault string) (Mark, bool) {
	c.t.Helper()
	var r struct {
		Prod bool
		Mark Mark
	}
	c.req("GET", "/api/vaults/"+vault+"/secrets", nil, hd).json(c.t, &r)
	return r.Mark, r.Prod
}

func TestAVaultIsProductionUntilItIsMarkedAsTest(t *testing.T) {
	b := newFake("a")
	for _, body := range []string{"", "products: {}\n"} { // kvm.yaml and the shared file
		c, src := files(t, body, b, nil)
		m, prod := c.mark("kv-x-test-01")
		if m.State != markNew || m.Suggest != markTest || !prod {
			t.Fatalf("%+v %v", m, prod)
		}
		del := func(headers map[string]string) int {
			return c.req("DELETE", "/api/vaults/kv-x-test-01/secrets/a", nil, headers).code
		}
		eq(t, del(hd), 428, "a suggestion decides nothing")
		save := func(m string) {
			if r := c.req("PUT", "/api/vault-marks", map[string]any{"vaults": map[string]string{"kv-x-test-01": m}}, hd); r.code != 200 {
				t.Fatalf("%d %s", r.code, r.body)
			}
		}
		save("test")
		if m, prod := c.mark("kv-x-test-01"); m.State != markTest || prod || del(hd) != 200 {
			t.Fatalf("%+v %v", m, prod)
		}
		save("prod")
		if m, prod := c.mark("kv-x-test-01"); m.State != markProd || !prod || del(hd) != 428 {
			t.Fatalf("%+v %v", m, prod)
		}
		eq(t, src.Get().NamingOn(), body != "", "the first mark does not change the view")
		if r := c.req("PUT", "/api/vault-marks", map[string]any{"vaults": map[string]string{"kv-x-test-01": "maybe"}}, hd); r.code != 422 {
			t.Errorf("%d", r.code)
		}
	}
}

func TestEarlierSettingsAreAnswers(t *testing.T) {
	c, src := files(t, `products:
  shop:
    environments:
      test: {vault: kv-shop-01}
      live: {vault: kv-shop-02, prod: true}
      both: {vault: kv-shop-03, prod: true}
keyvault: {prod_vaults: [kv-listed-a], non_prod_vaults: [kv-listed-b, kv-shop-03]}
`, newFake(), nil)
	for vault, want := range map[string]Mark{
		"kv-shop-01":  {State: markNew, Suggest: markTest}, // the settings name it, but nobody said test
		"kv-shop-02":  {State: markProd, Env: "shop/live"},
		"kv-shop-03":  {State: markProd, Env: "shop/both"}, // production wins
		"kv-listed-a": {State: markProd},
		"kv-listed-b": {State: markTest},
		"kv-what-01":  {State: markNew, Suggest: markProd},
	} {
		got, prod := c.mark(vault)
		eq(t, got, want, vault)
		eq(t, prod, want.State != markTest, vault)
	}
	// Giving the environment another vault keeps it production, even a test one.
	for _, vault := range []string{"kv-shop-new", "kv-listed-b"} {
		cfg := src.Get()
		cfg.Apps[0].Envs[1].Vault = vault
		_, sha, _ := src.Raw()
		if err := src.Save(cfg, sha); err != nil {
			t.Fatal(err)
		}
		eq(t, src.Get().mark(vault), Mark{State: markProd, Env: "shop/live"}, "moved")
	}
	// One answer does not touch the others: kv-shop-03 is listed as both, and stays production.
	eq(t, c.req("PUT", "/api/vault-marks", map[string]any{"vaults": map[string]string{"kv-what-01": "test"}}, hd).code, 200, "another vault")
	eq(t, src.Get().mark("kv-shop-03").State, markProd, "still production")
}

// The production flag of an environment in palamar.yaml is taken off in kvm. When pgp goes by it too, the vault's
// name has to be typed, and the server checks that.
func TestProductionEnvironmentBecomesTest(t *testing.T) {
	const pg = "pgp: {servers: {s1: {admin_host: pg.example.internal, app_host: pg.example.internal, app_port: 5432}}}\n"
	const product = `products:
  shop:
    environments:
      live: {vault: kv-a-01, prod: true, namespace: shop, kube_context: c1%s}
      twin: {vault: kv-a-01, prod: true}
      other: {vault: kv-b-01, prod: true}%s
`
	const services = "\n    pgp: {services: [{role: orders}]}"
	for _, x := range []struct {
		name, body string
		asks       bool
	}{
		{"no pgp", fmt.Sprintf(product, "", ""), false},
		{"a server", fmt.Sprintf(product, ", postgres: s1", "") + pg, true},
		{"a service", fmt.Sprintf(product, "", services), true},
		{"pgp is off", "tools: [hfm, kvm]\n" + fmt.Sprintf(product, ", postgres: s1", services) + pg, false},
		{"pgp is on", "tools: [kvm, pgp]\n" + fmt.Sprintf(product, ", postgres: s1", "") + pg, true},
	} {
		for _, page := range []bool{false, true} { // the button next to the vault, and the Settings page
			c, src := files(t, x.body, newFake("a"), nil)
			send := func(headers map[string]string) int {
				if !page {
					return c.req("PUT", "/api/vault-marks", map[string]any{"vaults": map[string]string{"kv-a-01": "test"}}, headers).code
				}
				_, sha, _ := src.Raw()
				cfg := toSettingsJSON(src.Get())
				cfg.ProdVaults, cfg.NonProdVaults = []string{"kv-b-01"}, []string{"kv-a-01"}
				return c.req("PUT", "/api/settings", map[string]any{"sha": sha, "config": cfg}, headers).code
			}
			before, _, _ := src.Raw()
			if x.asks {
				for _, typed := range []string{"", "yes", "kv-b-01"} {
					eq(t, send(with(map[string]string{"X-KVM-Confirm": typed})), 428, x.name+": not confirmed")
				}
				after, _, _ := src.Raw()
				eq(t, string(after), string(before), x.name+": nothing written")
				eq(t, src.Get().mark("kv-a-01").State, markProd, x.name+": still production")
				eq(t, send(with(map[string]string{"X-KVM-Confirm": "kv-a-01"})), 200, x.name+": confirmed")
			} else {
				eq(t, send(hd), 200, x.name)
			}
			eq(t, src.Get().mark("kv-a-01"), Mark{State: markTest}, x.name)
			eq(t, src.Get().mark("kv-b-01").State, markProd, x.name+": the other vault")
			sc, _ := src.Shared.Get()
			live, _ := sc.Products[0].Envs.Find("live")
			if live.Prod || live.Namespace != "shop" || live.KubeContext != "c1" || (live.Postgres == "") == strings.Contains(x.body, "postgres: s1") {
				t.Errorf("%s: %+v", x.name, live)
			}
		}
	}
}

// Test and then Prod again is a complete undo: pgp counts the environments as production as before, also when it was off
// meanwhile. An environment that shares the vault becomes production too, one with another vault does not.
func TestProductionAgainUndoesTest(t *testing.T) {
	const body = `products:
  shop:
    environments:
      live: {vault: kv-a-01, prod: true, postgres: s1, namespace: shop}
      other: {vault: kv-b-01}
      later: {namespace: shop}
  crm:
    environments:
      demo: {vault: kv-a-01, postgres: s1}
keyvault: {prod_vaults: [kv-alone-01], non_prod_vaults: [kv-b-01]}
pgp: {servers: {s1: {admin_host: pg.example.internal, app_host: pg.example.internal, app_port: 5432}}}
`
	for _, tools := range []string{"tools: [kvm, pgp]\n", "tools: [hfm, kvm]\n"} {
		for _, page := range []bool{false, true} { // the button next to the vault, and the Settings page
			c, src := files(t, tools+body, newFake("a"), nil)
			name := fmt.Sprintf("%spage %v", tools, page)
			pgpProd := func() string { // what pgp asks about, once it is on
				t.Helper()
				sc, _ := src.Shared.Get()
				inv, err := pgp.Resolve(sc.PGPView(), "", true)
				if err != nil {
					t.Fatal(err)
				}
				var out []string
				for _, p := range inv.Products {
					for _, e := range p.Envs {
						if e.Prod {
							out = append(out, p.Name+"/"+e.Name)
						}
					}
				}
				return strings.Join(out, " ")
			}
			set := func(vault, m string) {
				t.Helper()
				headers := with(map[string]string{"X-KVM-Confirm": vault})
				if !page {
					r := c.req("PUT", "/api/vault-marks", map[string]any{"vaults": map[string]string{vault: m}}, headers)
					eq(t, r.code, 200, name+string(r.body))
					return
				}
				_, sha, _ := src.Raw()
				cfg := toSettingsJSON(src.Get())
				is := func(v string) bool { return v == vault }
				cfg.ProdVaults, cfg.NonProdVaults = slices.DeleteFunc(cfg.ProdVaults, is), slices.DeleteFunc(cfg.NonProdVaults, is)
				if m == markTest {
					cfg.NonProdVaults = append(cfg.NonProdVaults, vault)
				} else {
					cfg.ProdVaults = append(cfg.ProdVaults, vault)
				}
				eq(t, c.req("PUT", "/api/settings", map[string]any{"sha": sha, "config": cfg}, headers).code, 200, name)
			}

			set("kv-alone-01", "prod") // nothing changes, so no other flag does
			eq(t, pgpProd(), "shop/live", name+": before")
			set("kv-a-01", "test")
			eq(t, pgpProd(), "", name+": test")
			set("kv-a-01", "prod")
			eq(t, pgpProd(), "shop/live crm/demo", name+": production again")
			eq(t, src.Get().mark("kv-a-01").State, markProd, name)
			eq(t, src.Get().mark("kv-b-01").State, markTest, name+": the other vault")
			sc, _ := src.Shared.Get()
			eq(t, sc.Keyvault.ProdVaults, []string{"kv-alone-01"}, name+": only what no environment says")
			set("kv-alone-01", "test")
			set("kv-alone-01", "prod")
			sc, _ = src.Shared.Get()
			eq(t, sc.Keyvault.ProdVaults, []string{"kv-alone-01"}, name+": a vault of no environment")
		}
	}
}

func TestSuggestions(t *testing.T) {
	apps := Apps{{Name: "shop", Envs: []EnvVault{{"stage", "kv-a1"}, {"prod", "kv-a2"}}}}
	for _, x := range []struct {
		vault, name, want string
	}{
		{"kv-x-test-01", "a", markTest}, {"kv-x-tst-01", "a", markTest}, {"kv-x-01", "a", markProd}, {"kv-prod-test", "a", markProd},
		{"kv-x-test-01", "shop-prod--api--A", markProd}, {"kv-a1", "a", markTest}, {"kv-a2", "a", markProd}, {"kv-a1", "shop-prod--api--A", markProd},
	} {
		eq(t, Config{Apps: apps}.suggest(x.vault, []string{x.name}), x.want, x.vault+" "+x.name)
	}
	eq(t, Config{Naming: &envFirst}.suggest("kv-x-test-01", []string{"prod-shop--api--A"}), markProd, "own naming")
}

func TestProtectionCanBeTurnedOff(t *testing.T) {
	b := newFake("a")
	c, src := files(t, "products: {}\n", b, nil)
	put := func(on bool, headers map[string]string) int {
		return c.req("PUT", "/api/prod-confirmation", map[string]bool{"on": on}, headers).code
	}
	v := "/api/vaults/kv-prod-01"
	eq(t, put(false, hd), 428, "needs the typed word")
	eq(t, src.Get().ProdConfirmationOn(), true, "still on")
	eq(t, put(false, with(map[string]string{"X-KVM-Confirm": "OFF"})), 200, "off")
	eq(t, c.req("PATCH", v+"/secrets/a", map[string]bool{"enabled": false}, hd).code, 200, "no question")
	var st map[string]any
	c.req("GET", v+"/write-status", nil, hd).json(t, &st)
	eq(t, st, map[string]any{"vault": "kv-prod-01", "prod": true, "confirm": false}, "still production")
	eq(t, c.req("DELETE", v+"/deleted/a", nil, hd).code, 428, "purge always asks")
	eq(t, c.req("DELETE", v+"/deleted/a", nil, with(map[string]string{"X-KVM-Confirm": "kv-prod-01"})).code, 200, "purge")

	// The Settings page's save does not carry it.
	_, sha, _ := src.Raw()
	cfg := toSettingsJSON(src.Get())
	cfg.ProdConfirmation = shared.Bool(true)
	eq(t, c.req("PUT", "/api/settings", map[string]any{"sha": sha, "config": cfg}, hd).code, 200, "save")
	eq(t, src.Get().ProdConfirmationOn(), false, "kept")

	eq(t, put(true, hd), 200, "on again with one click")
	eq(t, c.req("PATCH", v+"/secrets/a", map[string]bool{"enabled": false}, hd).code, 428, "asks again")
	_, sha, _ = src.Raw()
	cfg = toSettingsJSON(src.Get())
	cfg.ProdConfirmation = shared.Bool(false)
	c.req("PUT", "/api/settings", map[string]any{"sha": sha, "config": cfg}, hd)
	eq(t, src.Get().ProdConfirmationOn(), true, "a save cannot turn it off")
}

func TestUnreadableSettingsProtectEverything(t *testing.T) {
	for _, useShared := range []bool{true, false} {
		c, src := files(t, map[bool]string{true: "products: {}\n"}[useShared], newFake("a"), nil)
		c.req("PUT", "/api/vault-marks", map[string]any{"vaults": map[string]string{"kv-t": "test", "kv-x-test": "test"}}, hd)
		c.req("PUT", "/api/prod-confirmation", map[string]bool{"on": false}, with(map[string]string{"X-KVM-Confirm": "OFF"}))
		eq(t, c.req("DELETE", "/api/vaults/kv-x-test/secrets/a", nil, hd).code, 200, "before")
		if err := os.WriteFile(src.File(), []byte("keyvault: [broken\nprod_vaults: {"), 0o600); err != nil {
			t.Fatal(err)
		}
		eq(t, c.req("DELETE", "/api/vaults/kv-x-test/secrets/a", nil, hd).code, 428, "broken file")
		var st struct {
			ProdConfirmation bool `json:"prod_confirmation"`
			Error            string
		}
		c.req("GET", "/api/state", nil, hd).json(t, &st)
		if !st.ProdConfirmation || st.Error == "" {
			t.Errorf("%+v", st)
		}
		if r := c.req("PUT", "/api/vault-marks", map[string]any{"vaults": map[string]string{"kv-x-test": "test"}}, hd); r.code != 409 {
			t.Errorf("must not overwrite a file it cannot read: %d", r.code)
		}
	}
}

func TestAskingForTheClusterOnce(t *testing.T) {
	kube := &fakeKube{readers: []string{"one", "two"}}
	c, src := files(t, "products: {}\n", newFake("a"), kube)
	var r struct {
		Choose   bool
		Contexts []string
	}
	c.req("GET", "/api/vaults/kv-t/externalsecrets?name=a", nil, hd).json(t, &r)
	if !r.Choose || len(r.Contexts) != 2 {
		t.Fatalf("%+v", r)
	}
	eq(t, c.req("PUT", "/api/vault-context", map[string]string{"vault": "kv-t", "context": "three"}, hd).code, 400, "not a reader")
	eq(t, c.req("PUT", "/api/vault-context", map[string]string{"vault": "kv-t", "context": "two"}, hd).code, 200, "chosen")
	eq(t, src.Get().KubeContexts, map[string]string{"kv-t": "two"}, "remembered")
}
