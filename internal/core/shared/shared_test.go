package shared

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

const sample = `port: 8760
products:
  shop:
    environments:
      test:
        vault: kv-shop-test-01
        kube_context: shop-test
        namespace: shop-test
        postgres: shop-test
      stage:
        vault: kv-shop-test-01
        kube_context: shop-test
      prod:
        vault: kv-shop-prod-01
        kube_context: shop-prod
        prod: true
    pgp:
      services:
        - role: orders
        - role: billing_api
          layout: cells
  web:
    environments:
      test:
        vault: kv-web-test-01
keyvault:
  non_prod_vaults: [kv-shop-test-01]
  kube_contexts:
    kv-web-test-01: web-test
pgp:
  key_vault: true
  servers:
    shop-test:
      admin_host: pg-test.example.internal
      app_host: shop-test-pooler.db.svc.cluster.local
      app_port: 5432
      roles: {monitoring: {}}
  server_roles:
    monitoring:
      role: otel_reader
      secret: platform--otel--postgres--{server}--password
      server_grants: [pg_monitor]
      databases: ["*"]
      db_privileges: [connect]
  layouts:
    cells:
      instances: [root, pool-01]
      db: "{role}_{instance:nodash}"
      secrets:
        - {key: "Cells--{instance}", primary: true, format: npgsql-pool}
        - {key: "CellMigrations--{instance}", host: migration, format: npgsql-pool}
`

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "palamar.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func load(t *testing.T, body string) (*Store, Config) {
	t.Helper()
	s := NewStore(write(t, body))
	c, ok := s.Get()
	if !ok {
		t.Fatal("file not found")
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return s, c
}

func TestOrderAndKVMView(t *testing.T) {
	_, c := load(t, sample)
	if c.Products[0].Name != "shop" || c.Products[0].Envs[2].Name != "prod" || c.Port != 8760 {
		t.Fatalf("order: %+v", c.Products)
	}
	v := c.KVM()
	if len(v.Apps) != 2 || v.Apps[0].Envs[1] != (AppVault{"stage", "kv-shop-test-01"}) {
		t.Fatalf("apps: %+v", v.Apps)
	}
	if !reflect.DeepEqual(v.ProdVaults, []string{"kv-shop-prod-01"}) || !reflect.DeepEqual(v.NonProdVaults, []string{"kv-shop-test-01"}) {
		t.Fatalf("guards: %+v %+v", v.ProdVaults, v.NonProdVaults)
	}
	want := map[string]string{"kv-shop-test-01": "shop-test", "kv-shop-prod-01": "shop-prod", "kv-web-test-01": "web-test"}
	if !reflect.DeepEqual(v.KubeContexts, want) {
		t.Fatalf("contexts: %+v", v.KubeContexts)
	}
	if c.Products[0].PGP == nil || len(c.Products[0].PGP.Services) != 2 {
		t.Fatalf("pgp: %+v", c.Products[0].PGP)
	}
}

func TestApplyKVMRoundTripKeepsEverything(t *testing.T) {
	_, c := load(t, sample)
	before := Clone(c)
	c.ApplyKVM(c.KVM())
	if !reflect.DeepEqual(c.Products, before.Products) {
		t.Fatalf("products changed:\n%+v\n%+v", c.Products, before.Products)
	}
	if len(c.Keyvault.ProdVaults) != 0 || !reflect.DeepEqual(c.Keyvault.KubeContexts, map[string]string{"kv-web-test-01": "web-test"}) {
		t.Fatalf("keyvault: %+v", c.Keyvault)
	}
}

func TestApplyKVMEdits(t *testing.T) {
	_, c := load(t, sample)
	v := c.KVM()
	// drop stage, add dev, another production vault, remove the prod context, new app
	v.Apps[0].Envs = []AppVault{{"dev", "kv-shop-dev-01"}, {"test", "kv-shop-test-01"}, {"prod", "kv-shop-prod-01"}}
	v.Apps = append(v.Apps[:1], KVMApp{Name: "blog", Envs: []AppVault{{"test", "kv-blog-test-01"}}})
	v.ProdVaults = []string{"kv-other-prod"}
	delete(v.KubeContexts, "kv-shop-prod-01")
	c.ApplyKVM(v)
	shop, _ := c.Products.Find("shop")
	var names []string
	for _, e := range shop.Envs {
		names = append(names, e.Name)
	}
	// stage keeps its kube context, so it stays (without a vault)
	if strings.Join(names, ",") != "dev,test,prod,stage" {
		t.Fatalf("envs: %v", names)
	}
	test, _ := shop.Envs.Find("test")
	if test.Postgres != "shop-test" || test.Namespace != "shop-test" || shop.PGP == nil {
		t.Fatal("other fields must be kept")
	}
	prod, _ := shop.Envs.Find("prod")
	if !prod.Prod || prod.KubeContext != "" { // pgp uses the flag as well: kvm does not remove it
		t.Fatalf("prod env: %+v", prod)
	}
	// web's env only had a vault; removed from kvm's page it has nothing left
	if _, ok := c.Products.Find("web"); ok {
		t.Fatal("web should be pruned")
	}
	if !reflect.DeepEqual(c.Keyvault.ProdVaults, []string{"kv-other-prod"}) {
		t.Fatalf("prod vaults: %v", c.Keyvault.ProdVaults)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	v2 := c.KVM()
	if !reflect.DeepEqual(v2.ProdVaults, []string{"kv-other-prod", "kv-shop-prod-01"}) || v2.ProdEnvs["kv-shop-prod-01"] != "shop/prod" {
		t.Fatalf("re-derived: %+v", v2.ProdVaults)
	}
}

func TestPGPViewAndApply(t *testing.T) {
	_, c := load(t, sample)
	v := c.PGPView()
	if len(v.Products) != 2 || len(v.Servers) != 1 || !v.KeyVault || v.Products[0].PGP == nil {
		t.Fatalf("view: %+v", v)
	}
	if e := v.Products[0].Envs[0]; e.KubeContext != "" || e.Postgres != "shop-test" {
		t.Fatalf("the view holds only pgp's fields: %+v", e)
	}
	// a prod server, the test vault changed (kvm sees it too)
	v.Servers = append(v.Servers, Server{Name: "shop-prod", AdminHost: "pg-prod.example.internal", AppHost: "pg-prod.example.internal", AppPort: 6432})
	v.Products[0].Envs[0].Vault = "kv-shop-test-02"
	v.Products[0].Envs[2].Postgres = "shop-prod"
	if err := c.ApplyPGP(v); err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	shop, _ := c.Products.Find("shop")
	prod, _ := shop.Envs.Find("prod")
	if prod.Postgres != "shop-prod" || prod.KubeContext != "shop-prod" {
		t.Fatalf("prod: %+v", prod)
	}
	if c.KVM().Apps[0].Envs[0].Vault != "kv-shop-test-02" {
		t.Fatal("kvm must see the vault pgp changed")
	}
	// drop shop from pgp's page: services and servers go, the envs stay (they still have vaults)
	v = c.PGPView()
	v.Products = v.Products[1:]
	if err := c.ApplyPGP(v); err != nil {
		t.Fatal(err)
	}
	shop, _ = c.Products.Find("shop")
	if test, ok := shop.Envs.Find("test"); !ok || test.Postgres != "" || shop.PGP != nil || test.KubeContext != "shop-test" {
		t.Fatalf("shop: %+v", shop)
	}
	// kvm's page keeps pgp's parts
	_, c = load(t, sample)
	c.ApplyKVM(c.KVM())
	if shop, _ := c.Products.Find("shop"); shop.PGP == nil || len(shop.PGP.Services) != 2 {
		t.Fatal("ApplyKVM dropped the services")
	}
}

func TestDatabasesAndCollisions(t *testing.T) {
	_, c := load(t, sample)
	var dbs []string
	for _, d := range c.Databases("shop-test") {
		dbs = append(dbs, d.DB)
	}
	if strings.Join(dbs, " ") != "orders billing_api_root billing_api_pool01" {
		t.Fatalf("dbs: %v", dbs)
	}
	// web on the same server with an orders service collides, unless it has a role_prefix
	web := c.product("web")
	web.Envs[0].Postgres = "shop-test"
	web.PGP = &ProductPGP{Services: []Service{{Role: "orders"}}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "different vaults") {
		t.Fatalf("two vaults on one server need the server's vault: %v", err)
	}
	c.PGP.Servers[0].Vault = "kv-platform-01"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "database (and role) orders") {
		t.Fatalf("expected a collision: %v", err)
	}
	web.PGP.RolePrefix = "web_"
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidate(t *testing.T) {
	srv := "pgp: {servers: {s1: {admin_host: a, app_host: b, app_port: 5432}}}\n"
	bad := map[string]string{
		"dash product":     "products: {my-shop: {environments: {test: {vault: kv-a-test-01}}}}",
		"dash env":         "products: {shop: {environments: {my-test: {vault: kv-a-test-01}}}}",
		"bad vault":        "products: {shop: {environments: {test: {vault: x}}}}",
		"server missing":   "products: {shop: {environments: {test: {postgres: nope}}}}",
		"server fields":    "pgp: {servers: {s1: {admin_host: a}}}",
		"kv needs vault":   "pgp: {key_vault: true, servers: {s1: {admin_host: a, app_host: b, app_port: 5432}}}\nproducts: {shop: {environments: {test: {postgres: s1}}}}",
		"both guards":      "keyvault: {prod_vaults: [kv-a-test-01], non_prod_vaults: [kv-a-test-01]}",
		"role":             "products: {shop: {pgp: {services: [{role: Bad}]}}}",
		"twice":            "products: {shop: {pgp: {services: [{role: a}, {role: a}]}}}",
		"no layout":        "products: {shop: {pgp: {services: [{role: a, layout: x}]}}}",
		"logical server":   srv + "products: {shop: {environments: {test: {postgres: s1}}, pgp: {services: [{role: a, server: big}]}}}",
		"sslmode":          "pgp: {sslmode: maybe}",
		"secret":           "pgp: {servers: {s1: {admin_host: a, app_host: b, app_port: 1, admin_secret: nodash}}}",
		"unknown role ref": "pgp: {servers: {s1: {admin_host: a, app_host: b, app_port: 1, roles: {nope: {}}}}}",
		"grant":            "pgp: {server_roles: {m: {role: m, secret: a--b, server_grants: [superuser]}}}",
		"setting":          "pgp: {server_roles: {m: {role: m, secret: a--b, settings: {search_path: x}}}}",
		"setting value":    "pgp: {server_roles: {m: {role: m, secret: a--b, settings: {work_mem: \"1; drop\"}}}}",
		"dbs no privilege": "pgp: {server_roles: {m: {role: m, secret: a--b, databases: [\"*\"]}}}",
		"no secret":        "pgp: {server_roles: {m: {role: m}}}",
		"single reserved":  "pgp: {layouts: {single: {db: \"{role}\", secrets: [{key: A, primary: true}]}}}",
		"db no instance":   "pgp: {layouts: {c: {instances: [a, b], db: \"{role}\", secrets: [{key: \"A--{instance}\", primary: true}]}}}",
		"key no instance":  "pgp: {layouts: {c: {instances: [a, b], db: \"{role}_{instance:nodash}\", secrets: [{key: A, primary: true}]}}}",
		"two primaries":    "pgp: {layouts: {c: {db: \"x_{role}\", secrets: [{key: A, primary: true}, {key: B, primary: true}]}}}",
		"placeholder":      "pgp: {layouts: {c: {db: \"{role}_{env}\", secrets: [{key: A, primary: true}]}}}",
		"dash db":          "pgp: {layouts: {c: {instances: [pool-01], db: \"{role}_{instance}\", secrets: [{key: \"A--{instance}\", primary: true}]}}}",
	}
	for name, body := range bad {
		s := NewStore(write(t, body))
		c, _ := s.Get()
		if err := c.Validate(); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestSaveConflictBackupAndKeepsPort(t *testing.T) {
	s, c := load(t, sample)
	_, sha, _ := s.Raw()
	c.Port = 1 // not on any page: the file's value is kept
	c.Helmfile.File = "~/infra/helmfile.yaml"
	if err := s.Save(c, "stale"); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("expected a conflict: %v", err)
	}
	if err := s.Save(c, sha); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get()
	if got.Port != 8760 || got.Helmfile.File != "~/infra/helmfile.yaml" || len(got.Products) != 2 {
		t.Fatalf("saved: %+v", got)
	}
	if bak, _ := os.ReadFile(s.File() + ".bak"); string(bak) != sample {
		t.Fatal("backup must hold the previous file")
	}
	info, _ := os.Stat(s.File())
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
}

func TestImportLegacy(t *testing.T) {
	p := write(t, `products:
  shop:
    environments:
      test:
        vault: kv-shop-test-01
        postgres: {admin_host: a.example.internal, admin_port: 5432, app_host: b, app_port: 6432, otel_name: db-1}
helmfile: {file: ~/infra/helmfile.yaml.gotmpl}
keyvault: {prod_vaults: [kv-shop-prod-01]}
pgp: {product: shop}
`)
	c, found, err := ImportLegacy(p)
	if err != nil || !found {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	e, _ := c.Products[0].Envs.Find("test")
	srv, _ := c.PGP.Servers.Find(e.Postgres)
	if e.Postgres != "shop-test" || srv.AppPort != 6432 || srv.Roles[0].Secret != "platform--otel--postgres--db-1--password" || c.Helmfile.File == "" {
		t.Fatalf("import: %+v", c)
	}
	if _, found, _ := ImportLegacy(filepath.Join(t.TempDir(), "none.yaml")); found {
		t.Fatal("missing file must report found=false")
	}
}

func TestUpgradeKeepsNamesAndReadsFiles(t *testing.T) {
	dir := t.TempDir()
	services := filepath.Join(dir, "services.yaml")
	cells := filepath.Join(dir, "cells.json")
	os.WriteFile(services, []byte("cells: [root, pool-01]\nservices:\n  - role: orders\n  - role: billing_api\n    kv_scope: billing\n    cell_extra_scopes: [billing-socket]\n"), 0o600)
	os.WriteFile(cells, []byte(`{"cells": ["billing"]}`), 0o600)
	s := NewStore(write(t, `products:
  shop:
    environments:
      test:
        vault: kv-shop-test-01
        kube_context: shop-test
        postgres: {admin_host: pg-test, admin_user: postgres, app_host: pooler, app_port: 5432, migration_host: rw}
      prod:
        vault: kv-shop-prod-01
        postgres: {admin_host: pg-prod, admin_secret: platform--pg--prod--Password, app_host: pg-prod, app_port: 6432}
  web:
    environments:
      test: {vault: kv-web-test-01}
pgp:
  product: shop
  key_vault: true
  cell_pool_size: 30
  services_file: `+services+`
  cells_file: `+cells+`
`))
	c, ok := s.Get()
	if !ok {
		t.Fatal("not read")
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	shop, _ := c.Products.Find("shop")
	test, _ := shop.Envs.Find("test")
	prod, _ := shop.Envs.Find("prod")
	if test.Postgres != "shop-test" || test.KubeContext != "shop-test" || !prod.Prod || prod.Postgres != "shop-prod" {
		t.Fatalf("envs: %+v", shop.Envs)
	}
	ts, _ := c.PGP.Servers.Find("shop-test")
	ps, _ := c.PGP.Servers.Find("shop-prod")
	if ts.AdminSecret != "platform--postgresql--test--admin--Password" || ps.AdminSecret != "platform--pg--prod--Password" || ts.MigrationHost != "rw" {
		t.Fatalf("servers: %+v %+v", ts, ps)
	}
	if ts.Roles[0].Secret != "platform--otel--postgres--test--password" || c.PGP.PoolSize != 30 {
		t.Fatalf("otel: %+v", ts.Roles)
	}
	svcs := shop.PGP.Services
	if len(svcs) != 2 || svcs[0].Layout != "" || svcs[1].Layout != "cells" || svcs[1].ExtraScopes[0] != "billing-socket" {
		t.Fatalf("services: %+v", svcs)
	}
	l, _ := c.PGP.Layouts.Find("cells")
	if strings.Join(l.Instances, ",") != "root,pool-01" || l.DBName("billing_api", "pool-01") != "billing_api_pool01" {
		t.Fatalf("layout: %+v", l)
	}
	// Saving writes the new layout, which reads back the same.
	_, sha, _ := s.Raw()
	if err := s.Save(c, sha); err != nil {
		t.Fatal(err)
	}
	raw, _, _ := s.Raw()
	if strings.Contains(string(raw), "services_file") || !strings.Contains(string(raw), "postgres: shop-test") {
		t.Fatalf("saved:\n%s", raw)
	}
	again, _ := s.Get()
	if !reflect.DeepEqual(again.PGP, c.PGP) || !reflect.DeepEqual(again.Products, c.Products) {
		t.Fatalf("round trip:\n%+v\n%+v", again.PGP, c.PGP)
	}
}

func TestMissingFileInactive(t *testing.T) {
	s := NewStore(filepath.Join(t.TempDir(), "palamar.yaml"))
	if s.Active() {
		t.Fatal("inactive without a file")
	}
	if _, ok := s.Get(); ok {
		t.Fatal("not found")
	}
}

func TestTools(t *testing.T) {
	if !(Config{}).ToolOn("hfm") {
		t.Fatal("no tools listed means all are on")
	}
	c := Config{Tools: []string{"pgp"}}
	if c.ToolOn("hfm") || !c.ToolOn("pgp") {
		t.Fatal("ToolOn")
	}
	for _, tools := range [][]string{{"pgp", "pgp"}, {"Hfm"}, {""}} {
		if err := (Config{Tools: tools}).Validate(); err == nil {
			t.Fatalf("%v passed", tools)
		}
	}
	if got := Clone(c); &got.Tools[0] == &c.Tools[0] {
		t.Fatal("Clone shares tools")
	}
}

const helmfileSettings = "helmfile: {file: ~/infra/helmfile.yaml, test_key: stage, test_values: [x], environments: {dev: {test: true, contexts: [c1, c2]}}, prod_confirmation: false, test_envs: [sandbox], concurrency: 4}\n"

var wantHelmfile = Helmfile{File: "~/infra/helmfile.yaml", Environments: map[string]HelmfileEnv{"dev": {Test: true, Contexts: []string{"c1", "c2"}}}, ProdConfirmation: new(bool), TestEnvs: []string{"sandbox"}, Concurrency: 4}

// Every page saves the whole file, so each has to carry hfm's settings along.
func TestEverySaveKeepsHelmfileSettings(t *testing.T) {
	legacy := "products: {shop: {environments: {test: {vault: kv-shop-test-01, postgres: {admin_host: a.example.internal, app_host: b.example.internal, app_port: 5432}}}}}\n"
	for what, c := range map[string]struct {
		file string
		edit func(*Config) error
	}{
		"nothing": {sample, func(*Config) error { return nil }},
		"kvm": {sample, func(c *Config) error {
			v := c.KVM()
			v.ProdVaults = append(v.ProdVaults, "kv-other-prod-01")
			c.ApplyKVM(v)
			return nil
		}},
		"pgp": {sample, func(c *Config) error {
			v := Clone(*c).PGPView()
			v.Servers[0].AppPort = 6432
			return c.ApplyPGP(v)
		}},
		"an old palamar.yaml": {legacy, func(*Config) error { return nil }},
	} {
		s, _ := load(t, c.file+helmfileSettings)
		_, sha, _ := s.Raw()
		if err := s.Update(sha, c.edit); err != nil {
			t.Fatal(what, err)
		}
		got, _ := NewStore(s.File()).Get()
		if !reflect.DeepEqual(got.Helmfile, wantHelmfile) {
			t.Errorf("%s: %+v", what, got.Helmfile)
		}
	}
}

func TestCloneCopiesHelmfile(t *testing.T) {
	c := Config{Helmfile: wantHelmfile.Clone()}
	got := Clone(c)
	got.Helmfile.Environments["dev"].Contexts[0], got.Helmfile.TestEnvs[0] = "x", "x"
	got.Helmfile.Environments["more"], *got.Helmfile.ProdConfirmation = HelmfileEnv{}, true
	if !reflect.DeepEqual(c.Helmfile, wantHelmfile) {
		t.Fatalf("Clone shares something: %+v", c.Helmfile)
	}
}

func TestHelmfileSettingsLeftOutAreNotWritten(t *testing.T) {
	s, _ := load(t, "helmfile: {file: ~/infra/helmfile.yaml}\n")
	_, sha, _ := s.Raw()
	if err := s.Update(sha, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	raw, _, _ := s.Raw()
	if !strings.HasSuffix(string(raw), "helmfile:\n  file: ~/infra/helmfile.yaml\n") {
		t.Fatalf("file: %s", raw)
	}
}

func TestValidateHelmfile(t *testing.T) {
	if err := wantHelmfile.Validate(); err != nil {
		t.Fatal(err)
	}
	for what, h := range map[string]Helmfile{
		"no name":      {Environments: map[string]HelmfileEnv{"": {}}},
		"two lines":    {Environments: map[string]HelmfileEnv{"a\nb": {}}},
		"no context":   {Environments: map[string]HelmfileEnv{"a": {Contexts: []string{""}}}},
		"negative":     {Concurrency: -1},
		"far too many": {Concurrency: 101},
	} {
		if h.Validate() == nil {
			t.Errorf("%s passed", what)
		}
	}
}
