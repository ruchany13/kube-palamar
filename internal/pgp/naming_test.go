package pgp

import (
	"os"
	"strings"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// pgp's Settings page does not show naming: saving keeps it, and its checks use it.
func TestNamingSurvivesASaveAndAnotherLayoutStopsVaultWrites(t *testing.T) {
	body := `products: {my-shop: {environments: {test: {vault: kv-shop-test-01, postgres: shop-test}}, pgp: {services: [{role: orders}]}}}
naming: {template: "{app}--{env}--{scope}--{key}"}
pgp: {servers: {shop-test: {admin_host: pg.example.internal, app_host: pg.example.internal, app_port: 5432}}}
`
	src, _ := source(t, "")
	if err := os.WriteFile(src.Shared.File(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := src.Inventory(); err != nil {
		t.Fatalf("without Key Vault the layout does not matter: %v", err)
	}
	v := src.View()
	v.Naming = nil // as the page sends it
	v.KeyVault = true
	_, sha, _ := src.Raw()
	if err := src.Save(v, sha); err != nil {
		t.Fatal(err)
	}
	if c, _ := src.Shared.Get(); c.Naming == nil || c.Naming.Template == "" || !c.PGP.KeyVault {
		t.Fatalf("%+v", c)
	}
	if _, err := src.Inventory(); err == nil || !strings.Contains(err.Error(), "layout of their own") {
		t.Fatalf("pgp would write names of the default layout: %v", err)
	}
	// Everything but the layout may be changed.
	if err := src.Shared.Update(shaOf(t, src), func(c *shared.Config) error {
		c.Products[0].Name = "shop"
		c.Naming.Template, c.Naming.SharedScope = "", "shared"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.Inventory(); err != nil {
		t.Fatal(err)
	}
}

func shaOf(t *testing.T, s *Source) string {
	t.Helper()
	_, sha, err := s.Raw()
	if err != nil {
		t.Fatal(err)
	}
	return sha
}

// Another app with names of its own is no reason to stop.
func TestOnlyProductsWithOtherNamesStopVaultWrites(t *testing.T) {
	body := `products:
  shop: {environments: {test: {vault: kv-shop-test-01, postgres: shop-test}}, pgp: {services: [{role: orders}]}}
  blog: {environments: {test: {vault: kv-shop-test-01}}}
naming: {apps: {blog: "{app}--{key}"}}
pgp: {key_vault: true, servers: {shop-test: {admin_host: pg.example.internal, app_host: pg.example.internal, app_port: 5432}}}
`
	src, _ := source(t, "")
	for app, ok := range map[string]bool{"blog": true, "shop": false} {
		if err := os.WriteFile(src.Shared.File(), []byte(strings.Replace(body, "{blog:", "{"+app+":", 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		src.Shared = shared.NewStore(src.Shared.File())
		if _, err := src.Inventory(); (err == nil) != ok {
			t.Errorf("%s: %v", app, err)
		}
	}
}
