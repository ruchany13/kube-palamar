package kvm

import (
	"fmt"
	"os"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// EnvVault maps one env of an app to its vault.
type EnvVault struct {
	Env   string `json:"env"`
	Vault string `json:"vault"`
}

// App is an app with its envs in file order (env order = column order of the comparison).
type App struct {
	Name string
	Envs []EnvVault
}

// Apps keeps the order of the YAML mapping.
type Apps []App

func (a *Apps) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("apps: must be a mapping of app -> {env: vault}")
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		app := App{Name: n.Content[i].Value}
		envs := n.Content[i+1]
		if envs.Kind != yaml.MappingNode {
			return fmt.Errorf("apps.%s: must be a mapping of env -> vault", app.Name)
		}
		for j := 0; j+1 < len(envs.Content); j += 2 {
			app.Envs = append(app.Envs, EnvVault{Env: envs.Content[j].Value, Vault: envs.Content[j+1].Value})
		}
		*a = append(*a, app)
	}
	return nil
}

// Find returns the app's envs.
func (a Apps) Find(name string) ([]EnvVault, bool) {
	for _, app := range a {
		if app.Name == name {
			return app.Envs, true
		}
	}
	return nil, false
}

// Config is ~/.config/palamar/kvm.yaml. Everything is optional: subscriptions, vaults and the kube
// contexts reading a vault are discovered.
type Config struct {
	Port            int               `yaml:"port"`
	Hosts           []string          `yaml:"hosts"`
	ProdVaults      []string          `yaml:"prod_vaults"`     // always require prod confirmation
	NonProdVaults   []string          `yaml:"non_prod_vaults"` // only confirmed non-production vaults
	KubeContexts    map[string]string `yaml:"kube_contexts"`   // vault -> context; skips ClusterSecretStore discovery
	Apps            Apps              `yaml:"apps"`            // env comparison: app -> env -> vault
	shared.Features `yaml:",inline"`  // what kvm shows
	// ProdEnvs names the production environment of a vault, from the shared file.
	ProdEnvs map[string]string `yaml:"-"`
	// PGPEnvs are those in which pgp goes by the same mark.
	PGPEnvs map[string]string `yaml:"-"`
	// Marked are the answers that a Patch gives now (vault -> test or prod), for the flags in palamar.yaml.
	Marked map[string]string `yaml:"-"`
	Naming *eso.Naming       `yaml:"naming"` // how secret names are read; nil: the defaults
}

// UnmarshalYAML reads kvm.yaml.
func (c *Config) UnmarshalYAML(n *yaml.Node) error {
	type plain Config
	err := n.Decode((*plain)(c))
	c.Naming = shared.EarlierNaming(c.Naming, c.Features)
	return err
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// LiveConfig re-reads the config file when it changes, so edits apply without a restart.
type LiveConfig struct {
	Path string
	mu   sync.Mutex
	mod  time.Time
	size int64
	cfg  Config
	err  error
}

func NewLiveConfig(path string) *LiveConfig { return &LiveConfig{Path: path} }

// Get returns the current config; on a read error the last good config is kept. Without a file kvm is simple.
func (l *LiveConfig) Get() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	info, err := os.Stat(l.Path)
	if err != nil {
		l.cfg, l.mod, l.size, l.err = Config{Features: shared.Simple()}, time.Time{}, 0, nil
		return l.cfg
	}
	if info.ModTime().Equal(l.mod) && info.Size() == l.size {
		return l.cfg
	}
	var c Config
	if _, err := config.LoadFile(l.Path, &c); err != nil {
		fmt.Fprintln(os.Stderr, "warning:", err)
		l.err = err
		return l.cfg
	}
	l.cfg, l.mod, l.size, l.err = c, info.ModTime(), info.Size(), nil
	return c
}

// Problem is why the file cannot be read now; Get then returns what it said before.
func (l *LiveConfig) Problem() error {
	l.Get()
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}
