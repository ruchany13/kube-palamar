package palamar

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/pgp"
)

// pgp is off on a new installation and stays on for whoever already has settings for it.
func TestPgpIsOnOnlyWhenInUse(t *testing.T) {
	const servers = "pgp:\n  servers:\n    pg: {admin_host: pg.example.internal, app_host: pg.example.internal, app_port: 5432}\n"
	const product = "products:\n  shop:\n    environments:\n      test: {vault: kv-shop-test-01}\n"
	for name, c := range map[string]struct {
		shared, own string
		want        bool
	}{
		"new installation":                 {"", "", false},
		"palamar.yaml without pgp":         {product, "", false},
		"servers in palamar.yaml":          {servers, "", true},
		"services in palamar.yaml":         {product + "    pgp:\n      services: [{role: orders}]\n", "", true},
		"only pgp.yaml":                    {"", servers[len("pgp:\n"):], true},
		"an unreadable palamar.yaml":       {"products: [", "", true},
		"listed in tools without settings": {"tools: [hfm, pgp]\n", "", true},
		"not listed, with settings":        {"tools: [hfm]\n" + servers, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for file, text := range map[string]string{"palamar.yaml": c.shared, "pgp.yaml": c.own} {
				if text != "" {
					if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			store := shared.NewStore(filepath.Join(dir, "palamar.yaml"))
			p := pgp.Tool{Source: pgp.NewSource(filepath.Join(dir, "pgp.yaml"), store)}
			build := func([]string) (http.Handler, error) { return http.NotFoundHandler(), nil }
			s := New([]Tool{{Name: "hfm", Build: build}, {Name: "pgp", Build: build, InUse: p.InUse}}, Settings{Store: store, Legacy: func() string { return filepath.Join(dir, "ops.yaml") }}, nil)
			on := func() bool {
				return slices.ContainsFunc(s.health(), func(h ToolHealth) bool { return h.Name == "pgp" })
			}
			if c.shared == "" { // the setup page ticks the same tools
				if s.toolList()[1].On != c.want || len(s.health()) != 0 {
					t.Fatalf("before setup: %+v", s.toolList())
				}
				if err := s.create(nil); err != nil {
					t.Fatal(err)
				}
			}
			if on() != c.want || s.toolList()[1].On != c.want || !s.toolList()[0].On {
				t.Fatalf("pgp on: %v, want %v", on(), c.want)
			}
			if name == "new installation" { // turned on later, in the settings
				_, sha, _ := store.Raw()
				if err := store.Update(sha, func(c *shared.Config) error { c.Tools = []string{"hfm", "pgp"}; return nil }); err != nil {
					t.Fatal(err)
				}
				if !on() {
					t.Fatal("pgp cannot be turned on")
				}
			}
		})
	}
}
