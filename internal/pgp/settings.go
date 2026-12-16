package pgp

import (
	"errors"
	"fmt"
	"os"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// FileConfig is ~/.config/palamar/pgp.yaml. Without the shared palamar.yaml it holds everything; with
// it, only port, hosts and password_store are read from here.
type FileConfig struct {
	Port  int      `yaml:"port,omitempty"`
	Hosts []string `yaml:"hosts,omitempty"`
	// PasswordStore is where saved admin passwords go: auto (the OS keychain, else the encrypted
	// file), keychain or file. $PGP_PASSWORD_STORE overrides it.
	PasswordStore string `yaml:"password_store,omitempty"`
	shared.PGP    `yaml:",inline"`
	Environments  shared.Envs `yaml:"environments,omitempty"`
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
	c := s.OwnConfig()
	return shared.PGPView{PGP: c.PGP, Envs: c.Environments}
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
func ValidateView(v shared.PGPView) error {
	if v.Product == "" {
		return &shared.Invalid{Msg: "The product (app name) is required: it is the `<app>` of `<app>-<env>--` secret names."}
	}
	if err := shared.ValidatePGP(v.PGP); err != nil {
		return err
	}
	if err := shared.ValidateEnvs(v.Product, v.Envs); err != nil {
		return err
	}
	for _, e := range v.Envs {
		if e.Postgres == nil {
			return &shared.Invalid{Msg: fmt.Sprintf("%s: the PostgreSQL settings are missing.", e.Name)}
		}
		if v.KeyVault && e.Vault == "" {
			return &shared.Invalid{Msg: fmt.Sprintf("%s: Key Vault is on, so the environment needs a vault.", e.Name)}
		}
	}
	return nil
}

const settingsHeader = `# pgp config, written by the pgp Settings page (the previous file is kept as pgp.yaml.bak).
# Never put passwords here: admin_secret is a Key Vault secret NAME, admin_password_env an env var NAME.
`

// Save writes the page's settings to the file in use, unless it changed since base.
func (s *Source) Save(v shared.PGPView, base string) error {
	if err := ValidateView(v); err != nil {
		return err
	}
	if s.UsesShared() {
		return s.Shared.Update(base, func(c *shared.Config) error { return c.ApplyPGP(v) })
	}
	cur := s.OwnConfig()
	out := FileConfig{Port: cur.Port, Hosts: cur.Hosts, PasswordStore: cur.PasswordStore, PGP: v.PGP, Environments: v.Envs}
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
	return shared.PGPView{PGP: c.PGP, Envs: c.Environments}
}
