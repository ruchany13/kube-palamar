package kvm

import (
	"maps"
	"slices"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// Source is kvm's settings: the shared palamar.yaml when it exists, otherwise kvm.yaml. Port and hosts
// always come from kvm.yaml. The Settings page writes to whichever is in use.
type Source struct {
	Own    *LiveConfig
	Shared *shared.Store // nil: kvm.yaml only
}

// NewSource reads kvm.yaml at path and the shared file (shared.Path()).
func NewSource(path string, sh *shared.Store) *Source {
	return &Source{Own: NewLiveConfig(path), Shared: sh}
}

// UsesShared reports whether the shared file is in use.
func (s *Source) UsesShared() bool { return s.Shared.Active() }

func fromShared(v shared.KVMView) Config {
	c := Config{ProdVaults: v.ProdVaults, NonProdVaults: v.NonProdVaults, KubeContexts: v.KubeContexts, Naming: v.Naming, Features: v.Features, ProdEnvs: v.ProdEnvs, PGPEnvs: v.PGPEnvs}
	for _, a := range v.Apps {
		app := App{Name: a.Name}
		for _, e := range a.Envs {
			app.Envs = append(app.Envs, EnvVault{Env: e.Env, Vault: e.Vault})
		}
		c.Apps = append(c.Apps, app)
	}
	return c
}

func toShared(c Config) shared.KVMView {
	v := shared.KVMView{ProdVaults: c.ProdVaults, NonProdVaults: c.NonProdVaults, KubeContexts: c.KubeContexts, Naming: c.Naming, Features: c.Features}
	for _, a := range c.Apps {
		app := shared.KVMApp{Name: a.Name}
		for _, e := range a.Envs {
			app.Envs = append(app.Envs, shared.AppVault{Env: e.Env, Vault: e.Vault})
		}
		v.Apps = append(v.Apps, app)
	}
	return v
}

// Get returns the settings in use.
func (s *Source) Get() Config {
	own := s.Own.Get()
	if !s.UsesShared() {
		return own
	}
	sc, _ := s.Shared.Get()
	c := fromShared(sc.KVM())
	c.Port, c.Hosts = own.Port, own.Hosts
	return c
}

// Raw returns the file in use and its hash.
func (s *Source) Raw() ([]byte, string, error) {
	if s.UsesShared() {
		return s.Shared.Raw()
	}
	return s.Own.Raw()
}

// Save writes kvm's settings to the file in use.
func (s *Source) Save(c Config, base string) error {
	if !s.UsesShared() {
		return s.Own.Save(c, base)
	}
	if c.Naming == nil { // an import does not know it
		sc, _ := s.Shared.Get()
		c.Naming = sc.Naming
	}
	if err := c.Validate(); err != nil {
		return err
	}
	err := s.Shared.Update(base, func(sc *shared.Config) error {
		was := shared.Clone(*sc)
		sc.ApplyKVM(toShared(c))
		sc.ClearProd(c.NonProdVaults, was.Products)
		before := was.KVM().ProdVaults // only a vault that becomes production now, not every save, sets flags
		sc.SetProd(slices.DeleteFunc(slices.Clone(c.ProdVaults), func(v string) bool { return contains(before, v) }))
		return nil
	})
	if e, ok := err.(*shared.Invalid); ok {
		return invalid("%s", e.Msg)
	}
	return err
}

// File is the path of the file in use.
func (s *Source) File() string {
	if s.UsesShared() {
		return s.Shared.File()
	}
	return s.Own.Path
}

// OwnView is kvm.yaml in the shared file's terms (palamar seeds palamar.yaml from it); empty without the file.
func (s *Source) OwnView() (shared.KVMView, error) {
	var c Config
	found, err := config.LoadFile(s.Own.Path, &c)
	if !found || err != nil {
		return shared.KVMView{}, err
	}
	c.UseNaming = shared.Bool(c.NamingOn()) // a kvm.yaml from before the setting has it on
	return toShared(c), nil
}

// Problem is why the file in use cannot be read now.
func (s *Source) Problem() error {
	if s.UsesShared() {
		_, err := s.Shared.Load()
		return err
	}
	return s.Own.Problem()
}

// Patch changes single settings in the file in use, as the buttons outside the Settings page do.
func (s *Source) Patch(f func(*Config) error) error {
	if s.Problem() != nil {
		return server.Conflict("%s cannot be read, so nothing was saved. Fix the file first.", s.File())
	}
	_, sha, err := s.Raw()
	if err != nil {
		return err
	}
	if !s.UsesShared() {
		c := s.Own.Get()
		c.Features = c.Features.Clone()
		c.ProdVaults, c.NonProdVaults = append([]string{}, c.ProdVaults...), append([]string{}, c.NonProdVaults...)
		c.KubeContexts, c.Marked = maps.Clone(c.KubeContexts), map[string]string{}
		if err := f(&c); err != nil {
			return err
		}
		return s.Own.Save(c, sha)
	}
	err = s.Shared.Update(sha, func(sc *shared.Config) error {
		k := &sc.Keyvault
		v := sc.KVM()
		c := Config{ProdVaults: k.ProdVaults, NonProdVaults: k.NonProdVaults, KubeContexts: k.KubeContexts, Features: k.Features,
			PGPEnvs: v.PGPEnvs, Marked: map[string]string{}}
		if err := f(&c); err != nil {
			return err
		}
		k.ProdVaults, k.NonProdVaults, k.KubeContexts, k.Features = c.ProdVaults, c.NonProdVaults, c.KubeContexts, c.Features
		for vault, m := range c.Marked {
			if m == markTest {
				sc.ClearProd([]string{vault}, sc.Products)
			} else {
				sc.SetProd([]string{vault})
			}
		}
		return nil
	})
	if e, ok := err.(*shared.Invalid); ok {
		return invalid("%s", e.Msg)
	}
	return err
}
