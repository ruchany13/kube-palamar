package shared

import (
	"reflect"
	"strings"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
)

const namingYAML = `naming:
  template: "{env}-{app}--{scope}--{key}"
  shared_scope: shared
  groups: [{prefix: infra, label: Infra}, {prefix: data}]
`

var wantNaming = &eso.Naming{Template: "{env}-{app}--{scope}--{key}", SharedScope: "shared",
	Groups: []eso.Group{{Prefix: "infra", Label: "Infra"}, {Prefix: "data"}}}

func TestEveryWayOfSavingKeepsNaming(t *testing.T) {
	for what, save := range map[string]func(*Store, string) error{
		"palamar": func(s *Store, sha string) error { c, _ := s.Get(); return s.Save(Clone(c), sha) },
		"a page that does not know naming": func(s *Store, sha string) error {
			c, _ := s.Get()
			c = Clone(c)
			c.Naming = nil
			return s.Save(c, sha)
		},
		"pgp": func(s *Store, sha string) error {
			c, _ := s.Get()
			v := c.PGPView()
			v.PoolSize = 7
			return s.Update(sha, func(c *Config) error { return c.ApplyPGP(v) })
		},
		"pgp without naming in the view": func(s *Store, sha string) error {
			c, _ := s.Get()
			v := c.PGPView()
			v.Naming = nil
			return s.Update(sha, func(c *Config) error { return c.ApplyPGP(v) })
		},
		"kvm": func(s *Store, sha string) error {
			c, _ := s.Get()
			v := c.KVM()
			return s.Update(sha, func(c *Config) error { c.ApplyKVM(v); return nil })
		},
		"kvm without naming in the view": func(s *Store, sha string) error {
			c, _ := s.Get()
			v := c.KVM()
			v.Naming = nil
			return s.Update(sha, func(c *Config) error { c.ApplyKVM(v); return nil })
		},
	} {
		// The second file is in the layout from before pgp had servers.
		for _, body := range []string{sample + namingYAML, "pgp: {product: shop, services: [{role: orders}]}\n" + namingYAML} {
			s, c := load(t, body)
			if !reflect.DeepEqual(c.Naming, wantNaming) {
				t.Fatalf("read: %+v", c.Naming)
			}
			_, sha, _ := s.Raw()
			if err := save(s, sha); err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			if c, _ = s.Get(); !reflect.DeepEqual(c.Naming, wantNaming) {
				t.Errorf("%s: %+v", what, c.Naming)
			}
		}
	}
}

func TestNamingIsRemovedOnlyOnPurpose(t *testing.T) {
	s, c := load(t, sample+namingYAML)
	_, sha, _ := s.Raw()
	c = Clone(c)
	c.Naming = &eso.Naming{}
	if err := s.Save(c, sha); err != nil {
		t.Fatal(err)
	}
	if raw, _, _ := s.Raw(); strings.Contains(string(raw), "naming") {
		t.Errorf("%s", raw)
	}
	// Groups can be turned off.
	_, sha, _ = s.Raw()
	c.Naming = &eso.Naming{Groups: []eso.Group{}}
	if err := s.Save(c, sha); err != nil {
		t.Fatal(err)
	}
	if c, _ = s.Get(); c.Naming == nil || c.Naming.Groups == nil || len(c.Naming.Groups) != 0 {
		t.Errorf("%+v", c.Naming)
	}
}

func TestCloneCopiesNaming(t *testing.T) {
	_, c := load(t, namingYAML)
	Clone(c).Naming.Groups[0].Prefix = "x"
	if c.Naming.Groups[0].Prefix != "infra" {
		t.Error("Clone shares the groups")
	}
}

func TestValidateNaming(t *testing.T) {
	product := func(name, env string) Products { return Products{{Name: name, Envs: Envs{{Name: env}}}} }
	wide := &eso.Naming{Template: "{app}--{env}--{scope}--{key}", Groups: eso.EarlierGroups()}
	if err := (Config{Products: product("my-shop", "pre-prod"), Naming: wide}).Validate(); err != nil {
		t.Error(err)
	}
	for _, c := range []Config{
		{Products: product("my-shop", "test")},
		{Products: product("my-shop", "test"), Naming: wantNaming},
		{Products: product("platform", "test"), Naming: wide},
		{Naming: &eso.Naming{Template: "{app}-{env}"}},
	} {
		if err := c.Validate(); err == nil {
			t.Errorf("accepted: %+v %+v", c.Products, c.Naming)
		} else if _, ok := err.(*Invalid); !ok {
			t.Errorf("%T: %v", err, err)
		}
	}
}

// What pgp asks for the names of a file from before the naming settings is what it was, also after a save.
func TestEarlierFilesKeepTheirGroup(t *testing.T) {
	for _, body := range []string{sample, "pgp: {product: shop, services: [{role: orders}]}\n"} {
		s, c := load(t, body)
		for range 2 {
			conv, err := c.PGPView().Naming.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			if got, err := conv.GroupSecret("platform", "otel", "Key"); err != nil || got != "platform--otel--Key" {
				t.Errorf("%q %v", got, err)
			}
			_, sha, _ := s.Raw()
			if err := s.Update(sha, func(c *Config) error { c.Keyvault.UseNaming = Bool(false); return nil }); err != nil {
				t.Fatal(err)
			}
			c, _ = s.Get()
		}
	}
	if _, c := load(t, "keyvault: {use_naming: true}\n"); c.Naming != nil {
		t.Errorf("a new file has no group: %+v", c.Naming)
	}
}
