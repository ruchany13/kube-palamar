// Package shared is the settings file every tool can read: ~/.config/palamar/palamar.yaml
// ($PALAMAR_CONFIG overrides the path). It describes products and their environments once — vault, kube
// context, namespace, production flag and PostgreSQL server — so a vault mapping entered in one tool is
// what the others use. No secret values live here: only names and addresses (and the *name* of the
// PostgreSQL admin password secret).
//
//	products:
//	  shop:
//	    environments:
//	      test:
//	        vault: kv-shop-test-01
//	        kube_context: shop-test
//	        namespace: shop-test
//	        postgres: shop-test        # a server under pgp.servers
//	      prod:
//	        vault: kv-shop-prod-01
//	        prod: true
//	    pgp: {services: [{role: orders}]}
//	naming:    {template: "{app}-{env}--{scope}--{key}", shared_scope: common, ...} (see eso.Naming)
//	keyvault:  {prod_vaults: [], non_prod_vaults: [], kube_contexts: {}, use_naming: true, external_secrets: true, filters: []}
//	helmfile:  {file: ~/src/infra/helmfile.yaml.gotmpl, environments: {test: {test: true, contexts: [shop-test]}}}
//	pgp:       {key_vault: true, servers: {...}, server_roles: {...}, layouts: {...}} (see pgp.go)
//
// When the file does not exist every tool uses its own file (kvm.yaml, pgp.yaml, hfm.yaml).
package shared

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/eso"
)

var (
	VaultRE     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{1,22}[A-Za-z0-9]$`)
	ContextRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/-]{0,252}$`)
	NamespaceRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	HostRE      = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	UserRE      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_@.-]{0,62}$`)
	EnvVarRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	LooseRE     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,63}$`)
	RoleRE      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	CellRE      = regexp.MustCompile(`^[a-z][a-z0-9-]{0,40}$`)
	ToolRE      = regexp.MustCompile(`^[a-z][a-z0-9]{0,31}$`)
	SSLModes    = []string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"}
)

// Env is one environment of a product.
type Env struct {
	Name        string `yaml:"-" json:"name"`
	Vault       string `yaml:"vault,omitempty" json:"vault"`
	KubeContext string `yaml:"kube_context,omitempty" json:"kube_context"`
	Namespace   string `yaml:"namespace,omitempty" json:"namespace"`
	Prod        bool   `yaml:"prod,omitempty" json:"prod"`
	// Postgres names the env's PostgreSQL server (pgp.servers); PostgresServers adds more under logical
	// names, for services that say `server: <logical>`.
	Postgres        string            `yaml:"postgres,omitempty" json:"postgres"`
	PostgresServers map[string]string `yaml:"postgres_servers,omitempty" json:"postgres_servers"`
}

func (e Env) empty() bool {
	return e.Vault == "" && e.KubeContext == "" && e.Namespace == "" && !e.Prod && e.Postgres == "" && len(e.PostgresServers) == 0
}

// Envs keeps the order of the YAML mapping (env -> settings).
type Envs []Env

func (es *Envs) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: environments must be a mapping of env -> settings", n.Line)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		e := Env{}
		if err := n.Content[i+1].Decode(&e); err != nil {
			return err
		}
		e.Name = n.Content[i].Value
		*es = append(*es, e)
	}
	return nil
}

func (es Envs) MarshalYAML() (any, error) {
	n := &yaml.Node{Kind: yaml.MappingNode}
	for _, e := range es {
		v := &yaml.Node{}
		if err := v.Encode(e); err != nil {
			return nil, err
		}
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: e.Name}, v)
	}
	return n, nil
}

// Find returns the env called name.
func (es Envs) Find(name string) (Env, bool) {
	for _, e := range es {
		if e.Name == name {
			return e, true
		}
	}
	return Env{}, false
}

// Product is an app (the `<app>` of `<app>-<env>--` secret names) with its environments in file order.
type Product struct {
	Name string      `json:"name"`
	Envs Envs        `json:"environments"`
	PGP  *ProductPGP `json:"pgp"`
}

type productBody struct {
	Environments Envs        `yaml:"environments,omitempty"`
	PGP          *ProductPGP `yaml:"pgp,omitempty"`
}

// Products keeps the order of the YAML mapping.
type Products []Product

func (ps *Products) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: products must be a mapping of product -> {environments: ...}", n.Line)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		var p productBody
		if err := n.Content[i+1].Decode(&p); err != nil {
			return err
		}
		*ps = append(*ps, Product{Name: n.Content[i].Value, Envs: p.Environments, PGP: p.PGP})
	}
	return nil
}

func (ps Products) MarshalYAML() (any, error) {
	n := &yaml.Node{Kind: yaml.MappingNode}
	for _, p := range ps {
		v := &yaml.Node{}
		if err := v.Encode(productBody{Environments: p.Envs, PGP: p.PGP}); err != nil {
			return nil, err
		}
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: p.Name}, v)
	}
	return n, nil
}

// Find returns the product called name.
func (ps Products) Find(name string) (Product, bool) {
	for _, p := range ps {
		if p.Name == name {
			return p, true
		}
	}
	return Product{}, false
}

// Keyvault holds kvm's production guards, vault -> kube context overrides, and what kvm shows.
type Keyvault struct {
	Features      `yaml:",inline"`
	ProdVaults    []string          `yaml:"prod_vaults,omitempty" json:"prod_vaults"`
	NonProdVaults []string          `yaml:"non_prod_vaults,omitempty" json:"non_prod_vaults"`
	KubeContexts  map[string]string `yaml:"kube_contexts,omitempty" json:"kube_contexts"`
}

// Helmfile is hfm's Helmfile and how hfm treats it. hfm.yaml has the same keys.
type Helmfile struct {
	File string `yaml:"file,omitempty" json:"file"`
	// Environments are the answers of hfm's Environments panel. An environment without one is production.
	Environments map[string]HelmfileEnv `yaml:"environments,omitempty" json:"environments,omitempty"`
	// ProdConfirmation false: an apply to production is not confirmed by typing PROD. Left out means true.
	ProdConfirmation *bool `yaml:"prod_confirmation,omitempty" json:"prod_confirmation,omitempty"`
	// TestEnvs is the list of earlier versions. hfm only suggests these in the panel.
	TestEnvs []string `yaml:"test_envs,omitempty,flow" json:"test_envs,omitempty"`
	// Concurrency is how many diffs run at once; 0 means hfm's default.
	Concurrency int `yaml:"concurrency,omitempty" json:"concurrency"`
}

// HelmfileEnv says whether a Helmfile environment is a test one. It holds only while the environment goes to
// these kube contexts.
type HelmfileEnv struct {
	Test     bool     `yaml:"test" json:"test"`
	Contexts []string `yaml:"contexts,flow" json:"contexts"`
}

// Validate checks hfm's settings.
func (h Helmfile) Validate() error {
	if strings.ContainsAny(h.File, "\n\r") {
		return invalid("helmfile.file must be one line.")
	}
	for name, e := range h.Environments {
		if !plainText(name) {
			return invalid("helmfile.environments: %q cannot be an environment name.", name)
		}
		for _, c := range e.Contexts {
			if !plainText(c) {
				return invalid("helmfile.environments: %q cannot be a kube context.", c)
			}
		}
	}
	if h.Concurrency < 0 || h.Concurrency > 100 {
		return invalid("helmfile.concurrency must be 1-100.")
	}
	return nil
}

// Clone deep-copies h.
func (h Helmfile) Clone() Helmfile {
	out := h
	out.Environments = nil
	for name, e := range h.Environments {
		if out.Environments == nil {
			out.Environments = map[string]HelmfileEnv{}
		}
		e.Contexts = append([]string(nil), e.Contexts...)
		out.Environments[name] = e
	}
	if h.ProdConfirmation != nil {
		on := *h.ProdConfirmation
		out.ProdConfirmation = &on
	}
	out.TestEnvs = append([]string(nil), h.TestEnvs...)
	return out
}

func plainText(s string) bool {
	return s != "" && len(s) <= 300 && s == strings.TrimSpace(s) && !strings.ContainsAny(s, "\n\r")
}

// Config is palamar.yaml. Port and hosts are the palamar binary's own.
type Config struct {
	Port  int      `yaml:"port,omitempty" json:"-"`
	Hosts []string `yaml:"hosts,omitempty" json:"-"`
	// Tools are the tools palamar shows (hfm, kvm, pgp, bgm); none listed means all of them.
	Tools    []string `yaml:"tools,omitempty" json:"tools"`
	Products Products `yaml:"products,omitempty" json:"products"`
	// Naming is how secret names are read and built; nil when the file has no such section. Get what it
	// means with Naming.Resolve.
	Naming   *eso.Naming `yaml:"naming,omitempty" json:"naming"`
	Keyvault Keyvault    `yaml:"keyvault,omitempty" json:"keyvault"`
	Helmfile Helmfile    `yaml:"helmfile,omitempty" json:"helmfile"`
	PGP      PGP         `yaml:"pgp,omitempty" json:"pgp"`
}

// Path is $PALAMAR_CONFIG, else ~/.config/palamar/palamar.yaml.
func Path() string {
	if p := os.Getenv("PALAMAR_CONFIG"); p != "" {
		return config.ExpandHome(p)
	}
	return config.Path("palamar")
}

// Invalid is a validation error (shown on the Settings pages as is).
type Invalid struct{ Msg string }

func (e *Invalid) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &Invalid{Msg: fmt.Sprintf(format, a...)} }

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func port(where string, p int) error {
	if p < 0 || p > 65535 {
		return invalid("%s: port must be 1-65535.", where)
	}
	return nil
}

// validateEnvs checks a product's environments.
func validateEnvs(product string, envs Envs, conv eso.Convention) error {
	seen := map[string]bool{}
	for _, e := range envs {
		w := product + "/" + e.Name
		if err := conv.CheckPart(product, "env", e.Name); err != nil {
			if !conv.DefaultLayout(product) {
				return invalid("%v", err)
			}
			return invalid("%s: environment name %q: use lowercase letters and digits only; it is part of the `<app>-<env>--` secret prefix.", product, e.Name)
		}
		if seen[e.Name] {
			return invalid("%s: environment %q is listed twice.", product, e.Name)
		}
		seen[e.Name] = true
		if e.Vault != "" && !VaultRE.MatchString(e.Vault) {
			return invalid("%s: %q is not a Key Vault name.", w, e.Vault)
		}
		if e.KubeContext != "" && !ContextRE.MatchString(e.KubeContext) {
			return invalid("%s: %q is not a kube context name.", w, e.KubeContext)
		}
		if e.Namespace != "" && !NamespaceRE.MatchString(e.Namespace) {
			return invalid("%s: %q is not a namespace name.", w, e.Namespace)
		}
	}
	return nil
}

// Validate checks the whole file.
func (c Config) Validate() error {
	conv, err := c.Naming.Resolve()
	if err != nil {
		return invalid("%v", err)
	}
	var targets []eso.AppEnv
	tools := map[string]bool{}
	for _, t := range c.Tools {
		if !ToolRE.MatchString(t) {
			return invalid("Tool %q: lowercase letters and digits only.", t)
		}
		if tools[t] {
			return invalid("Tool %q is listed twice.", t)
		}
		tools[t] = true
	}
	seen := map[string]bool{}
	for _, p := range c.Products {
		if err := conv.CheckPart(p.Name, "app", p.Name); err != nil {
			if !conv.DefaultLayout(p.Name) {
				return invalid("%v", err)
			}
			return invalid("Product name %q: use lowercase letters and digits only; it is the `<app>-<env>--` secret prefix.", p.Name)
		}
		if seen[p.Name] {
			return invalid("Product %q is listed twice.", p.Name)
		}
		seen[p.Name] = true
		if err := validateEnvs(p.Name, p.Envs, conv); err != nil {
			return err
		}
		for _, e := range p.Envs {
			targets = append(targets, eso.AppEnv{App: p.Name, Env: e.Name, Vault: e.Vault})
		}
	}
	for _, list := range [][]string{c.Keyvault.ProdVaults, c.Keyvault.NonProdVaults} {
		for _, v := range list {
			if !VaultRE.MatchString(v) {
				return invalid("%q is not a Key Vault name.", v)
			}
		}
	}
	for _, v := range c.Keyvault.ProdVaults {
		if contains(c.Keyvault.NonProdVaults, v) {
			return invalid("%s is listed as both production and non-production.", v)
		}
	}
	for v, ctx := range c.Keyvault.KubeContexts {
		if !VaultRE.MatchString(v) || !ContextRE.MatchString(ctx) {
			return invalid("Kube contexts: %q -> %q is not a vault -> kube context pair.", v, ctx)
		}
	}
	if err := ValidateFilters(c.Keyvault.Filters); err != nil {
		return err
	}
	if err := c.Helmfile.Validate(); err != nil {
		return err
	}
	if err := c.Naming.Check(targets); err != nil {
		return invalid("%v", err)
	}
	return c.ValidatePGP()
}

// ToolOn reports whether palamar shows the tool called name: tools lists it, or tools is empty (then an optional
// tool must also be in use, see palamar.Tool).
func (c Config) ToolOn(name string) bool { return len(c.Tools) == 0 || contains(c.Tools, name) }

// ---- store ---------------------------------------------------------------------

// Store reads and writes palamar.yaml.
type Store struct{ live config.Live[Config] }

// NewStore watches path (Path() when empty).
func NewStore(path string) *Store {
	if path == "" {
		path = Path()
	}
	return &Store{live: config.Live[Config]{Path: path}}
}

// File is the file's path.
func (s *Store) File() string { return s.live.Path }

// Active: the shared file exists, so the tools use it instead of their own files.
func (s *Store) Active() bool { return s != nil && s.live.Exists() }

// Get returns the current settings and whether the file exists. A broken file is reported on stderr and
// the last good settings are kept.
func (s *Store) Get() (Config, bool) {
	c, ok, err := s.live.Get()
	if err != nil {
		fmt.Fprintln(os.Stderr, "warning:", err)
	}
	return c, ok
}

// Load is Get that returns the error of a broken file, for settings where the last good value is not safe.
func (s *Store) Load() (Config, error) {
	c, _, err := s.live.Get()
	return c, err
}

// Raw returns the file and its hash ("" when missing).
func (s *Store) Raw() ([]byte, string, error) { return config.Raw(s.live.Path) }

const header = `# palamar shared settings: products, environments, vaults, kube contexts and PostgreSQL servers.
# Written by the pages of palamar, hfm, kvm and pgp (the previous file is kept as palamar.yaml.bak).
# Never put secret values here: only names and addresses.
`

// Save validates c and writes it, unless the file changed since base. Port and hosts are kept from the file,
// and so are naming and kvm's features when c has none: a page that does not edit them cannot remove them (an
// empty one does). A new file says whether kvm reads names by the naming settings.
func (s *Store) Save(c Config, base string) error {
	var cur Config
	if _, err := config.LoadFile(s.live.Path, &cur); err == nil {
		c.Port, c.Hosts = cur.Port, cur.Hosts
		if c.Naming == nil {
			c.Naming = cur.Naming
		}
		c.Keyvault.Features = c.Keyvault.Features.Or(cur.Keyvault.Features)
	}
	if !s.live.Exists() {
		c.Keyvault.Features = c.Keyvault.Features.Or(Simple())
	}
	if err := c.Validate(); err != nil {
		return err
	}
	sort.Strings(c.Keyvault.ProdVaults)
	sort.Strings(c.Keyvault.NonProdVaults)
	err := config.SaveYAML(s.live.Path, header, c, base)
	if errors.Is(err, config.ErrChanged) {
		return invalid("%s changed since the page was loaded; reload the page and try again.", s.live.Path)
	}
	s.live.Forget()
	return err
}

// Update applies f to the current file and saves it (base: the hash the page loaded).
func (s *Store) Update(base string, f func(*Config) error) error {
	c, _ := s.Get()
	c = Clone(c)
	if err := f(&c); err != nil {
		return err
	}
	return s.Save(c, base)
}

// Clone deep-copies c (Settings pages edit copies).
func Clone(c Config) Config {
	out := c
	out.Hosts = append([]string(nil), c.Hosts...)
	out.Tools = append([]string(nil), c.Tools...)
	out.Naming = c.Naming.Clone()
	out.Products = nil
	for _, p := range c.Products {
		np := Product{Name: p.Name}
		for _, e := range p.Envs {
			e.PostgresServers = cloneMap(e.PostgresServers)
			np.Envs = append(np.Envs, e)
		}
		if p.PGP != nil {
			pp := ProductPGP{RolePrefix: p.PGP.RolePrefix}
			for _, sv := range p.PGP.Services {
				sv.ExtraScopes = append([]string(nil), sv.ExtraScopes...)
				pp.Services = append(pp.Services, sv)
			}
			np.PGP = &pp
		}
		out.Products = append(out.Products, np)
	}
	out.Keyvault.Features = c.Keyvault.Features.Clone()
	out.Keyvault.ProdVaults = append([]string(nil), c.Keyvault.ProdVaults...)
	out.Keyvault.NonProdVaults = append([]string(nil), c.Keyvault.NonProdVaults...)
	out.Keyvault.KubeContexts = map[string]string{}
	for k, v := range c.Keyvault.KubeContexts {
		out.Keyvault.KubeContexts[k] = v
	}
	out.Helmfile = c.Helmfile.Clone()
	out.PGP = clonePGP(c.PGP)
	return out
}

func cloneMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func clonePGP(p PGP) PGP {
	out := p
	out.Servers = nil
	for _, s := range p.Servers {
		var refs RoleRefs
		for _, r := range s.Roles {
			if r.Databases != nil {
				d := append([]string{}, (*r.Databases)...)
				r.Databases = &d
			}
			refs = append(refs, r)
		}
		s.Roles = refs
		out.Servers = append(out.Servers, s)
	}
	out.ServerRoles = nil
	for _, r := range p.ServerRoles {
		r.ServerGrants = append([]string(nil), r.ServerGrants...)
		r.Attributes = append([]string(nil), r.Attributes...)
		r.Databases = append([]string(nil), r.Databases...)
		r.DBPrivileges = append([]string(nil), r.DBPrivileges...)
		r.Settings = cloneMap(r.Settings)
		out.ServerRoles = append(out.ServerRoles, r)
	}
	out.Layouts = nil
	for _, l := range p.Layouts {
		l.Instances = append([]string(nil), l.Instances...)
		l.Secrets = append([]LayoutSecret(nil), l.Secrets...)
		out.Layouts = append(out.Layouts, l)
	}
	return out
}

// product returns a pointer to the product called name, adding it when missing.
func (c *Config) product(name string) *Product {
	for i := range c.Products {
		if c.Products[i].Name == name {
			return &c.Products[i]
		}
	}
	c.Products = append(c.Products, Product{Name: name})
	return &c.Products[len(c.Products)-1]
}

// env returns a pointer to the env called name, adding it when missing.
func (p *Product) env(name string) *Env {
	for i := range p.Envs {
		if p.Envs[i].Name == name {
			return &p.Envs[i]
		}
	}
	p.Envs = append(p.Envs, Env{Name: name})
	return &p.Envs[len(p.Envs)-1]
}

// prune drops environments with nothing left and products with neither environments nor services.
func (c *Config) prune() {
	var ps Products
	for _, p := range c.Products {
		var es Envs
		for _, e := range p.Envs {
			if !e.empty() {
				es = append(es, e)
			}
		}
		if p.PGP != nil && p.PGP.RolePrefix == "" && len(p.PGP.Services) == 0 {
			p.PGP = nil
		}
		if len(es) > 0 || p.PGP != nil {
			p.Envs = es
			ps = append(ps, p)
		}
	}
	c.Products = ps
}
