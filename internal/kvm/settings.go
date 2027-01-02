package kvm

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// The Settings page edits the parts of kvm.yaml that describe vaults: apps, production guards, kube contexts
// and the naming of secrets. port and hosts are kept as they are.

var (
	vaultRE   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{1,22}[A-Za-z0-9]$`)
	contextRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/-]{0,252}$`)
)

// MarshalYAML writes apps as an ordered mapping (the order is the comparison's column order).
func (a Apps) MarshalYAML() (any, error) {
	n := &yaml.Node{Kind: yaml.MappingNode}
	for _, app := range a {
		envs := &yaml.Node{Kind: yaml.MappingNode}
		for _, e := range app.Envs {
			envs.Content = append(envs.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: e.Env},
				&yaml.Node{Kind: yaml.ScalarNode, Value: e.Vault})
		}
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: app.Name}, envs)
	}
	return n, nil
}

// targets are the environments of the apps.
func (c Config) targets() []eso.AppEnv {
	var out []eso.AppEnv
	for _, a := range c.Apps {
		for _, e := range a.Envs {
			out = append(out, eso.AppEnv{App: a.Name, Env: e.Env, Vault: e.Vault})
		}
	}
	return out
}

// Validate checks what the Settings page can write.
func (c Config) Validate() error {
	conv, err := c.Naming.Resolve()
	if err != nil {
		return invalid("%v", err)
	}
	seenApp := map[string]bool{}
	for _, app := range c.Apps {
		if err := conv.CheckPart(app.Name, "app", app.Name); err != nil {
			if !conv.DefaultLayout(app.Name) {
				return invalid("%v", err)
			}
			return invalid("App name %q: use lowercase letters and digits only; it is the `<app>-<env>--` secret prefix.", app.Name)
		}
		if seenApp[app.Name] {
			return invalid("App %q is listed twice.", app.Name)
		}
		seenApp[app.Name] = true
		if len(app.Envs) == 0 {
			return invalid("App %q needs at least one environment.", app.Name)
		}
		seenEnv := map[string]bool{}
		for _, e := range app.Envs {
			if err := conv.CheckPart(app.Name, "env", e.Env); err != nil {
				if !conv.DefaultLayout(app.Name) {
					return invalid("%v", err)
				}
				return invalid("%s: environment name %q: use lowercase letters and digits only.", app.Name, e.Env)
			}
			if seenEnv[e.Env] {
				return invalid("%s: environment %q is listed twice.", app.Name, e.Env)
			}
			seenEnv[e.Env] = true
			if !vaultRE.MatchString(e.Vault) {
				return invalid("%s/%s: %q is not a Key Vault name.", app.Name, e.Env, e.Vault)
			}
		}
	}
	for _, list := range [][]string{c.ProdVaults, c.NonProdVaults} {
		for _, v := range list {
			if !vaultRE.MatchString(v) {
				return invalid("%q is not a Key Vault name.", v)
			}
		}
	}
	for _, v := range c.ProdVaults {
		if contains(c.NonProdVaults, v) {
			return invalid("%s is listed as both production and non-production.", v)
		}
	}
	for v, ctx := range c.KubeContexts {
		if !vaultRE.MatchString(v) {
			return invalid("Kube contexts: %q is not a Key Vault name.", v)
		}
		if !contextRE.MatchString(ctx) {
			return invalid("Kube contexts: %q is not a kube context name.", ctx)
		}
	}
	if err := c.Naming.Check(c.targets()); err != nil {
		return invalid("%v", err)
	}
	if err := shared.ValidateFilters(c.Filters); err != nil {
		return invalid("%v", err)
	}
	return nil
}

// Raw returns the config file and its hash ("" when the file does not exist).
func (l *LiveConfig) Raw() ([]byte, string, error) {
	data, err := os.ReadFile(l.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:8]), nil
}

const settingsHeader = `# kvm config, written by the kvm Settings page (the previous file is kept as kvm.yaml.bak).
# Every key is optional; see examples/kvm.yaml in the kube-palamar repo for what each one does.
`

// File is the config file path.
func (l *LiveConfig) File() string { return l.Path }

// Save validates c and writes it, unless the file changed since base (its hash when the page loaded).
func (l *LiveConfig) Save(c Config, base string) error {
	old, sha, err := l.Raw()
	if err != nil {
		return err
	}
	if sha != base {
		return invalid("%s changed since the page was loaded; reload the Settings page and try again.", l.Path)
	}
	// port and hosts are not on the page: keep them from the file. An import does not know naming either.
	var current Config
	if _, err := config.LoadFile(l.Path, &current); err == nil {
		c.Port, c.Hosts = current.Port, current.Hosts
		if c.Naming == nil {
			c.Naming = current.Naming
		}
		c.Features = c.Features.Or(current.Features)
	}
	if old == nil {
		c.Features = c.Features.Or(shared.Simple())
	}
	if err := c.Validate(); err != nil {
		return err
	}
	sort.Strings(c.ProdVaults)
	sort.Strings(c.NonProdVaults)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(fileConfig(c)); err != nil {
		return err
	}
	body := buf.Bytes()
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o700); err != nil {
		return err
	}
	if old != nil {
		if err := os.WriteFile(l.Path+".bak", old, 0o600); err != nil {
			return err
		}
	}
	tmp := l.Path + ".tmp"
	if err := os.WriteFile(tmp, append([]byte(settingsHeader), body...), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, l.Path); err != nil {
		return err
	}
	l.mu.Lock()
	l.mod = time.Time{} // re-read on the next Get
	l.mu.Unlock()
	return nil
}

// fileConfig leaves empty keys out of the written file.
func fileConfig(c Config) map[string]any {
	out := map[string]any{}
	if c.Port != 0 {
		out["port"] = c.Port
	}
	if len(c.Hosts) > 0 {
		out["hosts"] = c.Hosts
	}
	if len(c.ProdVaults) > 0 {
		out["prod_vaults"] = c.ProdVaults
	}
	if len(c.NonProdVaults) > 0 {
		out["non_prod_vaults"] = c.NonProdVaults
	}
	if len(c.KubeContexts) > 0 {
		out["kube_contexts"] = c.KubeContexts
	}
	if len(c.Apps) > 0 {
		out["apps"] = c.Apps
	}
	if c.UseNaming != nil {
		out["use_naming"] = *c.UseNaming
	}
	if c.ExternalSecrets != nil {
		out["external_secrets"] = *c.ExternalSecrets
	}
	if len(c.Filters) > 0 {
		out["filters"] = c.Filters
	}
	if c.ShowFilters != nil {
		out["show_filters"] = *c.ShowFilters
	}
	if c.ProdConfirmation != nil {
		out["prod_confirmation"] = *c.ProdConfirmation
	}
	if c.Naming != nil && !c.Naming.IsZero() {
		out["naming"] = c.Naming
	}
	return out
}

// LegacyPath is the shared settings file of the earlier Python tools (opskit / ops-portal).
func LegacyPath() string { return shared.LegacyPath() }

type legacyEnv struct {
	Vault       string `yaml:"vault"`
	KubeContext string `yaml:"kube_context"`
	Prod        bool   `yaml:"prod"`
}

// legacyEnvs keeps the file order of a product's environments.
type legacyEnvs struct {
	names []string
	envs  map[string]legacyEnv
}

func (l *legacyEnvs) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("environments must be a mapping")
	}
	l.envs = map[string]legacyEnv{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		var e legacyEnv
		if err := n.Content[i+1].Decode(&e); err != nil {
			return err
		}
		l.names = append(l.names, n.Content[i].Value)
		l.envs[n.Content[i].Value] = e
	}
	return nil
}

type legacyProducts struct {
	names    []string
	products map[string]legacyEnvs
}

func (l *legacyProducts) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("products must be a mapping")
	}
	l.products = map[string]legacyEnvs{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		var p struct {
			Environments legacyEnvs `yaml:"environments"`
		}
		if err := n.Content[i+1].Decode(&p); err != nil {
			return err
		}
		l.names = append(l.names, n.Content[i].Value)
		l.products[n.Content[i].Value] = p.Environments
	}
	return nil
}

// ImportLegacy converts the earlier tools' settings the way they fed kvm: products become apps, vaults
// of prod environments become production vaults, and a vault read from exactly one kube context gets it.
func ImportLegacy(path string) (Config, error) {
	var f struct {
		Products legacyProducts `yaml:"products"`
		Keyvault struct {
			ProdVaults    []string          `yaml:"prod_vaults"`
			NonProdVaults []string          `yaml:"non_prod_vaults"`
			KubeContexts  map[string]string `yaml:"kube_contexts"`
		} `yaml:"keyvault"`
	}
	found, err := config.LoadFile(path, &f)
	if err != nil {
		return Config{}, invalid("%v", err)
	}
	if !found {
		return Config{}, server.NotFound("No earlier settings file at %s.", path)
	}
	c := Config{ProdVaults: append([]string{}, f.Keyvault.ProdVaults...), KubeContexts: map[string]string{},
		Features: shared.Features{UseNaming: shared.Bool(true)}, Naming: &eso.Naming{Groups: eso.EarlierGroups()}}
	contexts := map[string]map[string]bool{}
	for _, name := range f.Products.names {
		p := f.Products.products[name]
		app := App{Name: name}
		for _, envName := range p.names {
			e := p.envs[envName]
			if e.Vault == "" {
				continue
			}
			app.Envs = append(app.Envs, EnvVault{Env: envName, Vault: e.Vault})
			if e.Prod && !contains(c.ProdVaults, e.Vault) {
				c.ProdVaults = append(c.ProdVaults, e.Vault)
			}
			if e.KubeContext != "" {
				if contexts[e.Vault] == nil {
					contexts[e.Vault] = map[string]bool{}
				}
				contexts[e.Vault][e.KubeContext] = true
			}
		}
		if len(app.Envs) > 0 {
			c.Apps = append(c.Apps, app)
		}
	}
	// A vault read from several contexts is left to ClusterSecretStore discovery.
	for v, set := range contexts {
		if len(set) == 1 {
			for ctx := range set {
				c.KubeContexts[v] = ctx
			}
		}
	}
	for v, ctx := range f.Keyvault.KubeContexts {
		c.KubeContexts[v] = ctx
	}
	for _, v := range f.Keyvault.NonProdVaults {
		if !contains(c.ProdVaults, v) {
			c.NonProdVaults = append(c.NonProdVaults, v)
		}
	}
	return c, nil
}

// settingsJSON is the Settings page's view of a config.
type settingsJSON struct {
	ProdVaults    []string          `json:"prod_vaults"`
	NonProdVaults []string          `json:"non_prod_vaults"`
	KubeContexts  map[string]string `json:"kube_contexts"`
	Apps          []appJSON         `json:"apps"`
	Naming        *eso.Naming       `json:"naming"` // as written; null: no section, or keep the file's
	shared.Features
}

type appJSON struct {
	App  string     `json:"app"`
	Envs []EnvVault `json:"envs"`
}

func toSettingsJSON(c Config) settingsJSON {
	out := settingsJSON{ProdVaults: append([]string{}, c.ProdVaults...), NonProdVaults: append([]string{}, c.NonProdVaults...),
		KubeContexts: map[string]string{}, Apps: []appJSON{}, Naming: c.Naming, Features: c.Features}
	for k, v := range c.KubeContexts {
		out.KubeContexts[k] = v
	}
	for _, a := range c.Apps {
		out.Apps = append(out.Apps, appJSON{App: a.Name, Envs: append([]EnvVault{}, a.Envs...)})
	}
	return out
}

func (s settingsJSON) config() Config {
	c := Config{ProdVaults: s.ProdVaults, NonProdVaults: s.NonProdVaults, KubeContexts: s.KubeContexts, Naming: s.Naming, Features: s.Features}
	for _, a := range s.Apps {
		c.Apps = append(c.Apps, App{Name: a.App, Envs: a.Envs})
	}
	return c
}

// SettingsStore is where the Settings page reads and writes; *LiveConfig is one.
type SettingsStore interface {
	Get() Config
	Raw() ([]byte, string, error)
	Save(c Config, base string) error
	// Patch changes single settings; Problem is why the file cannot be read.
	Patch(f func(*Config) error) error
	Problem() error
}

func fileOf(store SettingsStore) string {
	if f, ok := store.(interface{ File() string }); ok {
		return f.File()
	}
	return ""
}

func usesShared(store SettingsStore) bool {
	s, ok := store.(*Source)
	return ok && s.UsesShared()
}

func settingsState(store SettingsStore, legacy string) (any, error) {
	_, sha, err := store.Raw()
	if err != nil {
		return nil, err
	}
	_, legacyErr := os.Stat(legacy)
	return map[string]any{"file": fileOf(store), "sha": sha, "exists": sha != "", "config": toSettingsJSON(store.Get()),
		"shared": usesShared(store), "prod_envs": store.Get().ProdEnvs, "pgp_envs": store.Get().PGPEnvs,
		"legacy": map[string]any{"path": legacy, "found": legacyErr == nil}}, nil
}

// Patch is Source.Patch for kvm.yaml alone.
func (l *LiveConfig) Patch(f func(*Config) error) error { return (&Source{Own: l}).Patch(f) }
