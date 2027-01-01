package kvm

import (
	"os"
	"strings"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
)

func (c *client) layout(method string, body map[string]any) (layoutPreview, resp) {
	c.t.Helper()
	r := c.req(method, "/api/layout", body, hd)
	var p layoutPreview
	if r.code == 200 {
		r.json(c.t, &p)
	}
	return p, r
}

func TestExplainingTheNames(t *testing.T) {
	for template, names := range map[string][]string{
		"":                            {"shop-test--api--A", "shop-test--web--B", "mail-host"},
		"{env}-{app}--{scope}--{key}": {"test-shop--api--A", "test-shop--web--B", "mail-host"},
		"{app}-{env}-{key}":           {"shop-test-DbPassword", "shop-test-Other", "mail-smtp-host"},
		"{app}--{scope}--{key}":       {"shop--api--A", "shop--web--B", "mail-host"},
		"{app}--{key}":                {"shop--A", "shop--B", "mail-host"},
	} {
		c, src := files(t, "", newFake(names...), nil)
		p, _ := c.layout("POST", map[string]any{"vault": "kv-x-test-01"})
		if p.Name != names[0] || p.Error != "" || len(p.Samples) != 3 {
			t.Errorf("%s: %+v", template, p)
			continue
		}
		for _, s := range p.Samples {
			if (s.ESO.Kind == eso.KindApp) != strings.Contains(s.Name, "shop") {
				t.Errorf("%s: %s is %+v", template, s.Name, s.ESO)
			}
		}
		if _, r := c.layout("PUT", map[string]any{"vault": "kv-x-test-01", "pieces": p.Pieces}); r.code != 200 {
			t.Fatalf("%s: %s", template, r.body)
		}
		got := src.Get()
		eq(t, got.Naming != nil && got.Naming.Template != "", template != "", template)
		if template != "" {
			eq(t, got.Naming.Template, template, "saved")
		}
		eq(t, got.NamingOn(), true, "view")
		if strings.Contains(template, "{env}") || template == "" {
			eq(t, got.Apps, Apps{{Name: "shop", Envs: []EnvVault{{"test", "kv-x-test-01"}}}}, "the example's app is known")
		}
		var list struct{ Presets []Preset }
		c.req("GET", "/api/vaults/kv-x-test-01/secrets", nil, hd).json(t, &list)
		eq(t, [2]any{list.Presets[0].App, list.Presets[0].Count}, [2]any{"shop", 2}, template+": button")
	}
}

func TestExplainingDoesNotOverwriteSilently(t *testing.T) {
	c, src := files(t, "", newFake("shop-test--api--A"), nil)
	yaml := "use_naming: true\nnaming: {regex: '(?P<app>shop)-(?P<env>test)--(?P<scope>.+?)--(?P<key>.+)'}\n"
	if err := os.WriteFile(src.Own.Path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	p, _ := c.layout("POST", map[string]any{"vault": "kv-t"})
	if !p.Regex {
		t.Fatal("the page must know about the regex")
	}
	body := map[string]any{"vault": "kv-t", "pieces": p.Pieces}
	if _, r := c.layout("PUT", body); r.code != 409 || src.Get().Naming.Regex == "" {
		t.Fatalf("%d", r.code)
	}
	body["replace"] = true
	if _, r := c.layout("PUT", body); r.code != 200 || (src.Get().Naming != nil && src.Get().Naming.Regex != "") {
		t.Fatalf("%d %s", r.code, r.body)
	}
}

func TestUnclearLayoutsSayWhy(t *testing.T) {
	shop := "products: {shop: {environments: {test: {vault: kv-a}, stage: {vault: kv-a}, prod: {vault: kv-b}}}}\n"
	c, src := files(t, shop, newFake("shop--A", "shop--B", "shop--C"), nil)
	p, _ := c.layout("POST", map[string]any{"vault": "kv-a"})
	if !strings.Contains(p.Error, "cannot share the vault kv-a") {
		t.Fatalf("%+v", p)
	}
	if _, r := c.layout("PUT", map[string]any{"vault": "kv-a", "pieces": p.Pieces}); r.code != 422 || src.Get().Naming.Template != "" {
		t.Errorf("%d %s", r.code, r.body)
	}
	// A name kvm cannot guess has no roles, and is not an error to show in red: the user chooses.
	p, _ = c.layout("POST", map[string]any{"vault": "kv-a", "name": "mail-smtp-host"})
	if len(p.Pieces) != 3 || p.Pieces[0].Role != "" || !strings.Contains(p.Error, "Choose what") {
		t.Errorf("%+v", p)
	}
}

// Names without an environment: the vault says it.
func TestNamesWithoutEnvOrService(t *testing.T) {
	b := vaultsFake(map[string][]string{"kv-a": {"shop--Db--Pwd", "shop--Only"}, "kv-b": {"shop--Db--Pwd"}})
	b.items = newFake("shop--Db--Pwd").items
	cfg := Config{Naming: &eso.Naming{Template: "{app}--{key}"}, Apps: Apps{{Name: "shop", Envs: []EnvVault{{"test", "kv-a"}, {"live", "kv-b"}}}}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	c := newClient(t, b, nil, cfg)
	var cmp cmpReport
	c.req("GET", "/api/compare?app=shop&base=test", nil, hd).json(t, &cmp)
	if len(cmp.Scopes) != 0 || len(cmp.Rows) != 2 || cmp.Rows[0].Key != "Db--Pwd" || cmp.Rows[0].Cells["live"] != "ok" || cmp.Rows[1].Cells["live"] != "missing" {
		t.Errorf("%+v", cmp)
	}
	var built struct{ Names []builtName }
	c.req("POST", "/api/build-name", map[string]any{"key": "New:Key", "targets": []map[string]string{{"app": "shop", "env": "test"}, {"app": "shop", "env": "live"}}}, hd).json(t, &built)
	if built.Names[0].Name != "shop--New--Key" || built.Names[1].Name != "shop--New--Key" || built.Names[1].ESO.Env != "live" {
		t.Errorf("%+v", built)
	}
	var det struct {
		ESO     ESOName
		Related map[string]any
	}
	c.req("GET", "/api/vaults/kv-b/secrets/shop--Db--Pwd", nil, hd).json(t, &det)
	if det.ESO.Env != "live" || det.Related["overrides"] != nil {
		t.Errorf("%+v", det)
	}
	if _, prod := c.mark("kv-b"); !prod {
		t.Error("production until marked")
	}
	apps := append(Apps{}, cfg.Apps...)
	apps[0].Envs = []EnvVault{{"prod", "kv-plain-test"}}
	eq(t, Config{Naming: cfg.Naming, Apps: apps}.suggest("kv-plain-test", []string{"shop--A"}), markProd, "the settings say prod")
}

// Explaining one app must not change how the others are read.
func TestAnAppWithNamesOfItsOwn(t *testing.T) {
	names := []string{"shop-test--api--A", "shop-test--common--B", "platform--loki--bucket", "platform--grafana--admin", "crm-web-URL", "crm-web-THEME", "crm-api-PORT"}
	c, src := files(t, "products: {shop: {environments: {test: {vault: kv-t}}}, platform: {environments: {test: {vault: kv-t}}}}\nkeyvault: {use_naming: true}\n", newFake(names...), nil)
	buttons := func() map[string]int {
		var r struct{ Presets []Preset }
		c.req("GET", "/api/vaults/kv-t/secrets", nil, hd).json(t, &r)
		out := map[string]int{}
		for _, p := range r.Presets {
			out[p.Kind+" "+p.Label] = p.Count
		}
		return out
	}
	// An app that was only added has its button already.
	eq(t, buttons(), map[string]int{"app shop-test": 2, "filter platform": 2, "other Other names": 5}, "added")
	for _, app := range []string{"platform", "crm"} { // crm is not in the settings yet
		p, _ := c.layout("POST", map[string]any{"vault": "kv-t", "app": app})
		if p.App != app || !p.Own || p.Error != "" || p.Known || len(p.Samples) < 2 {
			t.Fatalf("%+v", p)
		}
		if _, r := c.layout("PUT", map[string]any{"vault": "kv-t", "pieces": p.Pieces, "own": true}); r.code != 200 {
			t.Fatalf("%s", r.body)
		}
	}
	eq(t, buttons(), map[string]int{"app shop-test": 2, "app platform": 2, "app crm": 3}, "explained")
	got := src.Get()
	eq(t, got.Naming.Template, "", "the others stay")
	eq(t, got.Naming.Apps, map[string]string{"platform": "{app}--{scope}--{key}", "crm": "{app}-{scope}-{key}"}, "saved")
	eq(t, got.Apps[2], App{Name: "crm", Envs: []EnvVault{{"test", "kv-t"}}}, "the environment as the other apps call it")

	// Back to the usual way.
	usual := eso.Pieces("platform-test--api--Key")
	for i, r := range []string{"app", "env", "scope", "key"} {
		usual[i].Role = r
	}
	c.layout("PUT", map[string]any{"vault": "kv-t", "pieces": usual, "own": true})
	eq(t, src.Get().Naming.Apps, map[string]string{"crm": "{app}-{scope}-{key}"}, "no rule of its own")
}
