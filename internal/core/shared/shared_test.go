package shared

import (
	"os"
	"path/filepath"
	"reflect"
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
        postgres:
          admin_host: pg-test.example.internal
          app_host: shop-test-pooler.db.svc.cluster.local
          app_port: 5432
      stage:
        vault: kv-shop-test-01
        kube_context: shop-test
      prod:
        vault: kv-shop-prod-01
        kube_context: shop-prod
        prod: true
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
  services:
    - role: orders
    - role: billing_api
      cells: true
  cells: [root, pool-01]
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
	if c.PGPProduct() != "shop" {
		t.Fatalf("pgp product: %s", c.PGPProduct())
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
	// drop stage, add dev, prod vault no longer production, remove the prod context, new app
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
	if test.Postgres == nil || test.Namespace != "shop-test" {
		t.Fatal("other fields must be kept")
	}
	prod, _ := shop.Envs.Find("prod")
	if prod.Prod || prod.KubeContext != "" {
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
	if !reflect.DeepEqual(v2.ProdVaults, []string{"kv-other-prod"}) {
		t.Fatalf("re-derived: %+v", v2.ProdVaults)
	}
}

func TestPGPViewAndApply(t *testing.T) {
	_, c := load(t, sample)
	v := c.PGPView()
	if v.Product != "shop" || len(v.Envs) != 1 || v.Envs[0].Name != "test" || !v.KeyVault || len(v.Services) != 2 {
		t.Fatalf("view: %+v", v)
	}
	// add prod postgres, change the test vault (kvm sees it too)
	v.Envs[0].Vault = "kv-shop-test-02"
	v.Envs = append(v.Envs, Env{Name: "prod", Vault: "kv-shop-prod-01", Prod: true,
		Postgres: &Postgres{AdminHost: "pg-prod.example.internal", AppHost: "pg-prod.example.internal", AppPort: 6432}})
	if err := c.ApplyPGP(v); err != nil {
		t.Fatal(err)
	}
	shop, _ := c.Products.Find("shop")
	prod, _ := shop.Envs.Find("prod")
	if prod.Postgres == nil || prod.KubeContext != "shop-prod" {
		t.Fatalf("prod: %+v", prod)
	}
	if c.KVM().Apps[0].Envs[0].Vault != "kv-shop-test-02" {
		t.Fatal("kvm must see the vault pgp changed")
	}
	// drop test from pgp: its postgres goes, the env stays (it still has a vault)
	v = c.PGPView()
	v.Envs = v.Envs[1:]
	if err := c.ApplyPGP(v); err != nil {
		t.Fatal(err)
	}
	shop, _ = c.Products.Find("shop")
	if test, ok := shop.Envs.Find("test"); !ok || test.Postgres != nil {
		t.Fatalf("test: %+v", test)
	}
}

func TestValidate(t *testing.T) {
	bad := map[string]string{
		"dash product":   "products: {my-shop: {environments: {test: {vault: kv-a-test-01}}}}",
		"dash env":       "products: {shop: {environments: {my-test: {vault: kv-a-test-01}}}}",
		"bad vault":      "products: {shop: {environments: {test: {vault: x}}}}",
		"pg missing":     "products: {shop: {environments: {test: {postgres: {admin_host: a}}}}}",
		"kv needs vault": "pgp: {key_vault: true}\nproducts: {shop: {environments: {test: {postgres: {admin_host: a, app_host: b, app_port: 5432}}}}}",
		"both guards":    "keyvault: {prod_vaults: [kv-a-test-01], non_prod_vaults: [kv-a-test-01]}",
		"role":           "pgp: {services: [{role: Bad}]}",
		"twice":          "pgp: {services: [{role: a}, {role: a}]}",
		"files and list": "pgp: {services: [{role: a}], services_file: /x}",
		"sslmode":        "pgp: {sslmode: maybe}",
		"secret":         "products: {shop: {environments: {test: {postgres: {admin_host: a, app_host: b, app_port: 1, admin_secret: nodash}}}}}",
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
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
}

func TestImportLegacy(t *testing.T) {
	p := write(t, `products:
  shop:
    environments:
      test:
        vault: kv-shop-test-01
        postgres: {admin_host: a.example.internal, admin_port: 5432, app_host: b, app_port: 6432, otel_name: db_1}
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
	if e.Postgres.OtelName != "db_1" || c.Helmfile.File == "" || c.PGPProduct() != "shop" {
		t.Fatalf("import: %+v", c)
	}
	if _, found, _ := ImportLegacy(filepath.Join(t.TempDir(), "none.yaml")); found {
		t.Fatal("missing file must report found=false")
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
