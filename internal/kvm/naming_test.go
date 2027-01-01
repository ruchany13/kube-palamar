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

func conv(t *testing.T, n eso.Naming) eso.Convention {
	t.Helper()
	c, err := n.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

var (
	envFirst  = eso.Naming{Template: "{env}-{app}--{scope}--{key}", SharedScope: "shared", Groups: []eso.Group{{Prefix: "infra", Label: "Infra"}, {Prefix: "data"}}}
	withRegex = eso.Naming{Template: "{app}-{env}-{scope}--{key}", Regex: `(?P<app>shop|my-blog)-(?P<env>test|production)-(?P<scope>.+?)--(?P<key>.+)`, SharedScope: "all"}
)

func TestPresetsOfOtherLayouts(t *testing.T) {
	get := func(n eso.Naming, names ...string) []Preset { return DiscoverPresets(conv(t, n), names) }
	regex := "^data--"
	eq(t, get(envFirst, "test-shop--api--A", "data--x--y", "data--odd", "test-shop--shared--A", "platform--a--b"), []Preset{
		{Kind: "platform", ID: "data", Label: "data", Regex: &regex, Count: 2},
		{Kind: "app", ID: "test-shop", Label: "test-shop", App: "shop", Env: "test", Count: 2},
		{Kind: "other", ID: "other", Label: "Non-standard", Count: 1}}, "env first")
	eq(t, get(withRegex, "my-blog-test-web-ui--A", "shop-stage-api--A"), []Preset{
		{Kind: "app", ID: "my-blog-test", Label: "my-blog-test", App: "my-blog", Env: "test", Count: 1},
		{Kind: "other", ID: "other", Label: "Non-standard", Count: 1}}, "regex")
}

func TestProdIsFoundInEveryLayout(t *testing.T) {
	for _, n := range []eso.Naming{{}, envFirst, withRegex} {
		c := conv(t, n)
		for _, vault := range []string{"kv-unknown-01", "kv-prod-01"} {
			if !IsProdVault(c, vault, nil) {
				t.Errorf("%s must be production in %s", vault, c.Template)
			}
		}
		if !IsProdVault(c, "kv-x-test-01", []string{"shop-prod--common--A"}) {
			t.Errorf("the default layout's prod names count in %s too", c.Template)
		}
		if IsProdVault(c, "kv-x-test-01", []string{"shop-test--api--A", "test-shop--api--A", "shop-test-api--A"}) {
			t.Errorf("a test vault in %s", c.Template)
		}
	}
	if !IsProdVault(conv(t, envFirst), "kv-x-test-01", []string{"prod-shop--api--A"}) {
		t.Error("prod env first")
	}
	if !IsProdVault(conv(t, withRegex), "kv-x-test-01", []string{"shop-production-api--A"}) {
		t.Error("production by regex")
	}
}

func TestRelatedAndCompareInOtherLayouts(t *testing.T) {
	all := map[string]bool{"test-shop--shared--Db--Pwd": true, "test-shop--web--Db--Pwd": true, "prod-shop--web--Db--Pwd": true, "test-shop--common--Db--Pwd": true}
	c := conv(t, envFirst)
	eq(t, Related(c, "test-shop--web--Db--Pwd", all)["overrides"], any("test-shop--shared--Db--Pwd"), "overrides")
	eq(t, Related(c, "test-shop--shared--Db--Pwd", all)["overridden_by"], any([]string{"test-shop--common--Db--Pwd", "test-shop--web--Db--Pwd"}), "overridden by")

	out := CompareEnvs(conv(t, withRegex), "shop", []CompareEnv{
		{Env: "test", Items: []SecretProps{{Name: "shop-test-web-ui--A--B"}, {Name: "my-blog-test-api--A"}}},
		{Env: "production", Items: []SecretProps{{Name: "shop-production-all--C"}}}}, "test", "")
	eq(t, out["scopes"], any([]string{"all", "web-ui"}), "scopes")
	eq(t, out["rows"], any([]map[string]any{{"key": "web-ui--A--B", "scope": "web-ui", "path": "A--B", "cells": map[string]string{"test": "ok", "production": "missing"}}}), "rows")
	eq(t, out["extra"], any([]map[string]any{{"key": "all--C", "scope": "all", "path": "C", "cells": map[string]string{"test": "missing", "production": "ok"}}}), "extra")
}

func TestNamesAreBuiltFromTheSettings(t *testing.T) {
	c := newClient(t, newFake(), nil, Config{Naming: &withRegex})
	var got struct{ Names []builtName }
	c.req("POST", "/api/build-name", map[string]any{"scope": "web-ui", "key": "A:B",
		"targets": []map[string]string{{"app": "my-blog", "env": "test"}, {"app": "shop", "env": "stage"}}}, hd).json(t, &got)
	if got.Names[0].Name != "my-blog-test-web-ui--A--B" || got.Names[1].Name != "" || got.Names[1].Error == "" {
		t.Fatalf("%+v", got.Names)
	}
}

func TestNamingPreview(t *testing.T) {
	c := newClient(t, newFake(), nil, Config{})
	var got struct {
		Error string
		Names []builtName
		Read  *ESOName
	}
	apps := []map[string]string{{"app": "shop", "env": "test"}, {"app": "shop", "env": "prod"}}
	c.req("POST", "/api/naming/preview", map[string]any{"naming": envFirst, "apps": apps, "name": "prod-shop--api--A--B"}, hd).json(t, &got)
	if got.Error != "" || got.Names[0].Name != "test-shop--shared--ConnectionStrings--Default" || len(got.Names) != 5 || got.Read.Env != "prod" || *got.Read.Path != "A--B" {
		t.Fatalf("%+v", got)
	}
	c.req("POST", "/api/naming/preview", map[string]any{"naming": map[string]any{"template": "{app}"}, "apps": apps}, hd).json(t, &got)
	if !strings.Contains(got.Error, "{env}") || len(got.Names) != 0 {
		t.Fatalf("%+v", got)
	}
	// The template and the regex do not agree on the configured apps.
	c.req("POST", "/api/naming/preview", map[string]any{"naming": map[string]any{"regex": withRegex.Regex}, "apps": apps}, hd).json(t, &got)
	if got.Error == "" || got.Names[0].Error == "" {
		t.Fatalf("%+v", got)
	}
}

// A hand-written mistake must not make kvm read names in another way, nor open a production vault.
func TestWrongNamingInTheFile(t *testing.T) {
	c := newClient(t, newFake("shop-test--api--A"), nil, Config{NonProdVaults: []string{"kv-known-test"}, Naming: &eso.Naming{Groups: []eso.Group{{Prefix: "shop-test"}}}})
	for _, p := range []string{"/api/vaults/kv-t/secrets", "/api/vaults/kv-t/secrets/shop-test--api--A"} {
		if r := c.req("GET", p, nil, hd); r.code != 422 || !strings.Contains(string(r.body), "could not be told apart") {
			t.Errorf("%s: %d %s", p, r.code, r.body)
		}
	}
	for vault, prod := range map[string]bool{"kv-x-test-01": true, "kv-known-test": false} {
		var got struct{ Prod bool }
		c.req("GET", "/api/vaults/"+vault+"/write-status", nil, hd).json(t, &got)
		eq(t, got.Prod, prod, vault)
	}
	if r := c.req("GET", "/api/settings", nil, hd); r.code != 200 {
		t.Errorf("the settings must stay open: %d", r.code)
	}
}

func TestValidateUsesTheLayout(t *testing.T) {
	app := func(name, env string) Apps { return Apps{{Name: name, Envs: []EnvVault{{env, "kv-a1"}}}} }
	wide := &eso.Naming{Template: "{app}--{env}--{scope}--{key}"}
	for what, c := range map[string]Config{
		"dashes between --": {Apps: app("my-shop", "pre-prod"), Naming: wide},
		"regex":             {Apps: app("my-blog", "test"), Naming: &withRegex},
	} {
		if err := c.Validate(); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	for what, c := range map[string]Config{
		"dash before -":       {Apps: app("my-shop", "test"), Naming: &envFirst},
		"app like a group":    {Apps: app("platform", "test"), Naming: wide},
		"regex without app":   {Apps: app("web", "test"), Naming: &withRegex},
		"default, dash":       {Apps: app("my-shop", "test"), Naming: &eso.Naming{SharedScope: "shared"}},
		"group like app-env":  {Naming: &eso.Naming{Groups: []eso.Group{{Prefix: "shop-test"}}}},
		"shared not in regex": {Apps: app("shop", "test"), Naming: &eso.Naming{Regex: `(?P<app>\w+)-(?P<env>\w+)--(?P<scope>api)--(?P<key>.+)`}},
	} {
		if err := c.Validate(); err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
}

// kvm's Settings page writes naming to kvm.yaml or to the shared file, and keeps it when it is not sent.
func TestSaveNaming(t *testing.T) {
	for _, useShared := range []bool{false, true} {
		dir := t.TempDir()
		t.Setenv("OPS_CONFIG", filepath.Join(dir, "ops.yaml"))
		src := NewSource(filepath.Join(dir, "kvm.yaml"), shared.NewStore(filepath.Join(dir, "palamar.yaml")))
		if useShared {
			if err := os.WriteFile(src.Shared.File(), []byte("products: {shop: {environments: {test: {vault: kv-shop-test-01}}}}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		c := &client{t: t, h: NewServer(newFake("test-shop--api--A"), nil, src.Get, server.AllowedHosts("KVM_TEST_HOSTS", nil), src)}
		save := func(config map[string]any) int {
			_, sha, _ := src.Raw()
			return c.req("PUT", "/api/settings", map[string]any{"sha": sha, "config": config}, hd).code
		}
		apps := []map[string]any{{"app": "shop", "envs": []map[string]string{{"env": "test", "vault": "kv-shop-test-01"}}}}
		eq(t, save(map[string]any{"apps": apps, "naming": envFirst, "use_naming": true}), 200, "save")
		if got := src.Get().Naming; !reflect.DeepEqual(got, &envFirst) {
			t.Fatalf("saved: %+v", got)
		}
		var list struct{ Secrets []struct{ ESO ESOName } }
		c.req("GET", "/api/vaults/kv-shop-test-01/secrets", nil, hd).json(t, &list)
		eq(t, list.Secrets[0].ESO.Env, "test", "used at once")

		eq(t, save(map[string]any{"apps": apps}), 200, "a page that does not know naming")
		eq(t, src.Get().Naming, &envFirst, "kept")
		eq(t, save(map[string]any{"apps": apps, "naming": map[string]any{"template": "{app}"}}), 422, "invalid")
		eq(t, src.Get().Naming, &envFirst, "an invalid one is not written")
		if useShared {
			sc, _ := src.Shared.Get()
			eq(t, sc.Naming, &envFirst, "in the shared file")
		}
		eq(t, save(map[string]any{"apps": apps, "naming": map[string]any{}}), 200, "cleared")
		raw, _, _ := src.Raw()
		if src.Get().Naming != nil || strings.Contains(string(raw), "\nnaming:") {
			t.Fatalf("an empty section is left out: %s", raw)
		}
	}
}
