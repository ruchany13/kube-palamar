package pgp

import (
	"errors"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// FileConfig is ~/.config/palamar/pgp.yaml. Without the shared palamar.yaml it holds everything (pgp's
// section and the products); with it, only port, hosts and password_store are read from here.
type FileConfig struct {
	Port  int      `yaml:"port,omitempty"`
	Hosts []string `yaml:"hosts,omitempty"`
	// PasswordStore is where saved admin passwords go: auto (the OS keychain, else the encrypted
	// file), keychain or file. $PGP_PASSWORD_STORE overrides it.
	PasswordStore string `yaml:"password_store,omitempty"`
	shared.PGP    `yaml:",inline"`
	Products      shared.Products `yaml:"products,omitempty"`
}

// UnmarshalYAML reads pgp.yaml, upgrading the layout from before servers (one product at the top).
func (f *FileConfig) UnmarshalYAML(n *yaml.Node) error {
	type plain FileConfig
	c, legacy, err := shared.LegacyPGPFile(n)
	if err != nil {
		return err
	}
	if !legacy {
		return n.Decode((*plain)(f))
	}
	var own struct {
		Port          int      `yaml:"port"`
		Hosts         []string `yaml:"hosts"`
		PasswordStore string   `yaml:"password_store"`
	}
	if err := n.Decode(&own); err != nil {
		return err
	}
	*f = FileConfig{Port: own.Port, Hosts: own.Hosts, PasswordStore: own.PasswordStore, PGP: c.PGP, Products: c.Products}
	return nil
}

// Source is pgp's settings: the shared file when it exists, otherwise pgp.yaml.
type Source struct {
	Own    *config.Live[FileConfig]
	Shared *shared.Store // nil: pgp.yaml only
}

// NewSource reads pgp.yaml at path and the shared file sh.
func NewSource(path string, sh *shared.Store) *Source {
	return &Source{Own: &config.Live[FileConfig]{Path: path}, Shared: sh}
}

// UsesShared reports whether the shared file is in use.
func (s *Source) UsesShared() bool { return s.Shared.Active() }

// File is the path of the file in use.
func (s *Source) File() string {
	if s.UsesShared() {
		return s.Shared.File()
	}
	return s.Own.Path
}

// OwnConfig is pgp.yaml as it is (port, hosts and, without the shared file, everything else).
func (s *Source) OwnConfig() FileConfig {
	c, _, err := s.Own.Get()
	if err != nil {
		fmt.Fprintln(os.Stderr, "warning:", err)
	}
	return c
}

// View returns the settings in use.
func (s *Source) View() shared.PGPView {
	if s.UsesShared() {
		c, _ := s.Shared.Get()
		return c.PGPView()
	}
	return s.OwnView()
}

// Inventory resolves the settings in use.
func (s *Source) Inventory() (*Inventory, error) {
	return Resolve(s.View(), s.File(), s.UsesShared())
}

// Raw returns the file in use and its hash.
func (s *Source) Raw() ([]byte, string, error) {
	if s.UsesShared() {
		return s.Shared.Raw()
	}
	return config.Raw(s.Own.Path)
}

// ValidateView checks what the Settings page sends.
func ValidateView(v shared.PGPView) error { return v.Config().Validate() }

const settingsHeader = `# pgp config, written by the pgp Settings page (the previous file is kept as pgp.yaml.bak).
# Never put passwords here: admin_secret is a Key Vault secret NAME, admin_password_env an env var NAME.
`

// Save writes the page's settings to the file in use, unless it changed since base.
func (s *Source) Save(v shared.PGPView, base string) error {
	if err := ValidateView(v); err != nil {
		return err
	}
	// The protection is turned off on its own, with a warning, never as part of a form.
	cur, err := s.Load()
	v.ProdConfirmation = cur.ProdConfirmation
	if err != nil {
		v.ProdConfirmation = nil
	}
	if s.UsesShared() {
		return s.Shared.Update(base, func(c *shared.Config) error { return c.ApplyPGP(v) })
	}
	var c shared.Config
	if err := c.ApplyPGP(v); err != nil {
		return err
	}
	return s.saveOwn(c, base)
}

// Load is View that returns the error of a broken file instead of the last good settings.
func (s *Source) Load() (shared.PGPView, error) {
	if s.UsesShared() {
		c, err := s.Shared.Load()
		return c.PGPView(), err
	}
	c, _, err := s.Own.Get()
	return shared.Config{PGP: c.PGP, Products: c.Products}.PGPView(), err
}

// Change applies f to pgp's section of the file in use as it is now.
func (s *Source) Change(f func(*shared.PGP)) error {
	_, base, err := s.Raw()
	if err != nil {
		return err
	}
	if _, err := s.Load(); err != nil {
		return server.Conflict("%s cannot be read, so nothing was saved. Fix the file first.", s.File())
	}
	if s.UsesShared() {
		return s.Shared.Update(base, func(c *shared.Config) error { f(&c.PGP); return nil })
	}
	own := s.OwnConfig()
	c := shared.Clone(shared.Config{PGP: own.PGP, Products: own.Products})
	f(&c.PGP)
	if err := c.Validate(); err != nil {
		return err
	}
	return s.saveOwn(c, base)
}

// saveOwn writes c to pgp.yaml, keeping what is pgp's own.
func (s *Source) saveOwn(c shared.Config, base string) error {
	cur := s.OwnConfig()
	out := FileConfig{Port: cur.Port, Hosts: cur.Hosts, PasswordStore: cur.PasswordStore, PGP: c.PGP, Products: c.Products}
	err := config.SaveYAML(s.Own.Path, settingsHeader, out, base)
	if errors.Is(err, config.ErrChanged) {
		return &shared.Invalid{Msg: s.Own.Path + " changed since the page was loaded; reload the Settings page and try again."}
	}
	s.Own.Forget()
	return err
}

// ImportLegacy reads the earlier tools' settings (~/.config/ops/config.yaml) as pgp's part.
func ImportLegacy(path string) (shared.PGPView, error) {
	c, found, err := shared.ImportLegacy(path)
	if err != nil {
		return shared.PGPView{}, err
	}
	if !found {
		return shared.PGPView{}, os.ErrNotExist
	}
	return c.PGPView(), nil
}

// OwnView is pgp.yaml in the shared file's terms (palamar seeds palamar.yaml from it).
func (s *Source) OwnView() shared.PGPView {
	c := s.OwnConfig()
	return shared.Config{PGP: c.PGP, Products: c.Products}.PGPView()
}
