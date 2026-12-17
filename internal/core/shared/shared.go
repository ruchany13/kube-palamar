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
//	        postgres:
//	          admin_host: pg-shop-test.example.internal
//	          app_host: shop-test-pooler.database.svc.cluster.local
//	          app_port: 5432
//	      prod:
//	        vault: kv-shop-prod-01
//	        prod: true
//	keyvault:  {prod_vaults: [], non_prod_vaults: [], kube_contexts: {}}
//	helmfile:  {file: ~/src/infra/helmfile.yaml.gotmpl}
//	pgp:       {product: shop, key_vault: true, services: [...], cells: [...]}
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

// Postgres is how pgp reaches an environment's server. Only admin_host, app_host and app_port are required.
type Postgres struct {
	Server           string `yaml:"server,omitempty" json:"server"` // Azure resource name, informational
	AdminHost        string `yaml:"admin_host,omitempty" json:"admin_host"`
	AdminPort        int    `yaml:"admin_port,omitempty" json:"admin_port"`
	AdminUser        string `yaml:"admin_user,omitempty" json:"admin_user"`
	AdminSecret      string `yaml:"admin_secret,omitempty" json:"admin_secret"`             // Key Vault secret NAME
	AdminPasswordEnv string `yaml:"admin_password_env,omitempty" json:"admin_password_env"` // local env var NAME
	AppHost          string `yaml:"app_host,omitempty" json:"app_host"`
	AppPort          int    `yaml:"app_port,omitempty" json:"app_port"`
	MigrationHost    string `yaml:"migration_host,omitempty" json:"migration_host"`
	MigrationPort    int    `yaml:"migration_port,omitempty" json:"migration_port"`
	OtelName         string `yaml:"otel_name,omitempty" json:"otel_name"`
}

// Env is one environment of a product.
type Env struct {
	Name        string    `yaml:"-" json:"name"`
	Vault       string    `yaml:"vault,omitempty" json:"vault"`
	KubeContext string    `yaml:"kube_context,omitempty" json:"kube_context"`
	Namespace   string    `yaml:"namespace,omitempty" json:"namespace"`
	Prod        bool      `yaml:"prod,omitempty" json:"prod"`
	Postgres    *Postgres `yaml:"postgres,omitempty" json:"postgres"`
}

func (e Env) empty() bool {
	return e.Vault == "" && e.KubeContext == "" && e.Namespace == "" && !e.Prod && e.Postgres == nil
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
	Name string `json:"name"`
	Envs Envs   `json:"environments"`
}

// Products keeps the order of the YAML mapping.
type Products []Product

func (ps *Products) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: products must be a mapping of product -> {environments: ...}", n.Line)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		var p struct {
			Environments Envs `yaml:"environments"`
		}
		if err := n.Content[i+1].Decode(&p); err != nil {
			return err
		}
		*ps = append(*ps, Product{Name: n.Content[i].Value, Envs: p.Environments})
	}
	return nil
}

func (ps Products) MarshalYAML() (any, error) {
	n := &yaml.Node{Kind: yaml.MappingNode}
	for _, p := range ps {
		v := &yaml.Node{}
		if err := v.Encode(map[string]Envs{"environments": p.Envs}); err != nil {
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

// Keyvault holds kvm's production guards and vault -> kube context overrides.
type Keyvault struct {
	ProdVaults    []string          `yaml:"prod_vaults,omitempty" json:"prod_vaults"`
	NonProdVaults []string          `yaml:"non_prod_vaults,omitempty" json:"non_prod_vaults"`
	KubeContexts  map[string]string `yaml:"kube_contexts,omitempty" json:"kube_contexts"`
}

// Helmfile is hfm's Helmfile.
type Helmfile struct {
	File string `yaml:"file,omitempty" json:"file"`
}

// Service is a database-per-service entry of pgp: a role and a database of the same name.
type Service struct {
	Role            string   `yaml:"role" json:"role"`
	KVScope         string   `yaml:"kv_scope,omitempty" json:"kv_scope"`
	CellExtraScopes []string `yaml:"cell_extra_scopes,omitempty" json:"cell_extra_scopes"`
	Cells           bool     `yaml:"cells,omitempty" json:"cells"` // one role + database per cell
}

// Scope is kv_scope, or the role with "_" as "-".
func (s Service) Scope() string {
	if s.KVScope != "" {
		return s.KVScope
	}
	return strings.ReplaceAll(s.Role, "_", "-")
}

// PGP is pgp's part: which product it provisions, whether it uses Key Vault, and the service inventory.
type PGP struct {
	Product      string    `yaml:"product,omitempty" json:"product"`
	KeyVault     bool      `yaml:"key_vault,omitempty" json:"key_vault"`
	SSLMode      string    `yaml:"sslmode,omitempty" json:"sslmode"`
	CellPoolSize int       `yaml:"cell_pool_size,omitempty" json:"cell_pool_size"`
	Services     []Service `yaml:"services,omitempty" json:"services"`
	Cells        []string  `yaml:"cells,omitempty" json:"cells"`
	// ServicesFile / CellsFile read the inventory from a services.yaml and a migration-overrides JSON
	// ({"cells": [kv_scope, ...]}) kept elsewhere, e.g. in an infrastructure repo.
	ServicesFile string `yaml:"services_file,omitempty" json:"services_file"`
	CellsFile    string `yaml:"cells_file,omitempty" json:"cells_file"`
}

// Config is palamar.yaml. Port and hosts are the palamar binary's own.
type Config struct {
	Port  int      `yaml:"port,omitempty" json:"-"`
	Hosts []string `yaml:"hosts,omitempty" json:"-"`
	// Tools are the tools palamar shows (hfm, kvm, pgp); none listed means all of them.
	Tools    []string `yaml:"tools,omitempty" json:"tools"`
	Products Products `yaml:"products,omitempty" json:"products"`
	Keyvault Keyvault `yaml:"keyvault,omitempty" json:"keyvault"`
	Helmfile Helmfile `yaml:"helmfile,omitempty" json:"helmfile"`
	PGP      PGP      `yaml:"pgp,omitempty" json:"pgp"`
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

// ValidatePostgres checks one environment's PostgreSQL settings.
func ValidatePostgres(where string, pg Postgres) error {
	if pg.AdminHost == "" || pg.AppHost == "" || pg.AppPort == 0 {
		return invalid("%s: admin_host, app_host and app_port are required.", where)
	}
	for k, h := range map[string]string{"admin_host": pg.AdminHost, "app_host": pg.AppHost, "migration_host": pg.MigrationHost, "server": pg.Server} {
		if h != "" && !HostRE.MatchString(h) {
			return invalid("%s: %s %q is not a host name.", where, k, h)
		}
	}
	for k, p := range map[string]int{"admin_port": pg.AdminPort, "app_port": pg.AppPort, "migration_port": pg.MigrationPort} {
		if err := port(where+" "+k, p); err != nil {
			return err
		}
	}
	if pg.AdminUser != "" && !UserRE.MatchString(pg.AdminUser) {
		return invalid("%s: admin_user %q is not a PostgreSQL user name.", where, pg.AdminUser)
	}
	if pg.AdminSecret != "" && (!eso.NameRE.MatchString(pg.AdminSecret) || !strings.Contains(pg.AdminSecret, "--")) {
		return invalid("%s: admin_secret %q must be a Key Vault secret name like <scope>--<key>.", where, pg.AdminSecret)
	}
	if pg.AdminPasswordEnv != "" && !EnvVarRE.MatchString(pg.AdminPasswordEnv) {
		return invalid("%s: admin_password_env %q is not an environment variable name.", where, pg.AdminPasswordEnv)
	}
	if pg.OtelName != "" && !LooseRE.MatchString(pg.OtelName) {
		return invalid("%s: otel_name %q: letters, digits, '_' and '-' only.", where, pg.OtelName)
	}
	return nil
}

// ValidateEnvs checks a product's environments.
func ValidateEnvs(product string, envs Envs) error {
	seen := map[string]bool{}
	for _, e := range envs {
		w := product + "/" + e.Name
		if !eso.PartRE.MatchString(e.Name) {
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
		if e.Postgres != nil {
			if err := ValidatePostgres(w+" postgres", *e.Postgres); err != nil {
				return err
			}
		}
	}
	return nil
}

// ValidatePGP checks pgp's section (the inventory files are read by pgp, not here).
func ValidatePGP(p PGP) error {
	if p.Product != "" && !eso.PartRE.MatchString(p.Product) {
		return invalid("pgp product %q: use lowercase letters and digits only.", p.Product)
	}
	if p.SSLMode != "" && !contains(SSLModes, p.SSLMode) {
		return invalid("sslmode must be one of %s.", strings.Join(SSLModes, ", "))
	}
	if p.CellPoolSize < 0 || p.CellPoolSize > 10000 {
		return invalid("cell_pool_size must be a positive number.")
	}
	if p.ServicesFile != "" && len(p.Services) > 0 {
		return invalid("Give the services either inline or as services_file, not both.")
	}
	roles := map[string]bool{}
	for _, s := range p.Services {
		if !RoleRE.MatchString(s.Role) {
			return invalid("Service role %q: lowercase letters, digits and '_', starting with a letter, at most 63.", s.Role)
		}
		if roles[s.Role] {
			return invalid("Service %q is listed twice.", s.Role)
		}
		roles[s.Role] = true
		if !eso.ScopeRE.MatchString(s.Scope()) {
			return invalid("%s: kv_scope %q: lowercase letters, digits and single dashes.", s.Role, s.Scope())
		}
		for _, x := range s.CellExtraScopes {
			if !eso.ScopeRE.MatchString(x) {
				return invalid("%s: cell_extra_scopes %q: lowercase letters, digits and single dashes.", s.Role, x)
			}
		}
	}
	cells := map[string]bool{}
	for _, c := range p.Cells {
		if !CellRE.MatchString(c) {
			return invalid("Cell %q: lowercase letters, digits and '-', starting with a letter.", c)
		}
		if cells[c] {
			return invalid("Cell %q is listed twice.", c)
		}
		cells[c] = true
	}
	for _, f := range []string{p.ServicesFile, p.CellsFile} {
		if strings.ContainsAny(f, "\n\r") {
			return invalid("File paths must be one line.")
		}
	}
	return nil
}

// Validate checks the whole file.
func (c Config) Validate() error {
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
		if !eso.PartRE.MatchString(p.Name) {
			return invalid("Product name %q: use lowercase letters and digits only; it is the `<app>-<env>--` secret prefix.", p.Name)
		}
		if seen[p.Name] {
			return invalid("Product %q is listed twice.", p.Name)
		}
		seen[p.Name] = true
		if err := ValidateEnvs(p.Name, p.Envs); err != nil {
			return err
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
	if strings.ContainsAny(c.Helmfile.File, "\n\r") {
		return invalid("helmfile.file must be one line.")
	}
	if err := ValidatePGP(c.PGP); err != nil {
		return err
	}
	if c.PGP.KeyVault {
		if p, ok := c.Products.Find(c.PGPProduct()); ok {
			for _, e := range p.Envs {
				if e.Postgres != nil && e.Vault == "" {
					return invalid("%s/%s: pgp uses Key Vault, so an environment with PostgreSQL needs a vault.", p.Name, e.Name)
				}
			}
		}
	}
	return nil
}

// ToolOn reports whether palamar shows the tool called name: tools lists it, or tools is empty.
func (c Config) ToolOn(name string) bool { return len(c.Tools) == 0 || contains(c.Tools, name) }

// PGPProduct is pgp.product, else the first product with a PostgreSQL environment.
func (c Config) PGPProduct() string {
	if c.PGP.Product != "" {
		return c.PGP.Product
	}
	for _, p := range c.Products {
		for _, e := range p.Envs {
			if e.Postgres != nil {
				return p.Name
			}
		}
	}
	return ""
}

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

// Raw returns the file and its hash ("" when missing).
func (s *Store) Raw() ([]byte, string, error) { return config.Raw(s.live.Path) }

const header = `# palamar shared settings: products, environments, vaults, kube contexts and PostgreSQL servers.
# Written by the Settings pages of palamar, kvm and pgp (the previous file is kept as palamar.yaml.bak).
# Never put secret values here: only names and addresses.
`

// Save validates c and writes it, unless the file changed since base. Port and hosts are kept from the file.
func (s *Store) Save(c Config, base string) error {
	if err := c.Validate(); err != nil {
		return err
	}
	var cur Config
	if _, err := config.LoadFile(s.live.Path, &cur); err == nil {
		c.Port, c.Hosts = cur.Port, cur.Hosts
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
	out.Products = nil
	for _, p := range c.Products {
		np := Product{Name: p.Name}
		for _, e := range p.Envs {
			if e.Postgres != nil {
				pg := *e.Postgres
				e.Postgres = &pg
			}
			np.Envs = append(np.Envs, e)
		}
		out.Products = append(out.Products, np)
	}
	out.Keyvault.ProdVaults = append([]string(nil), c.Keyvault.ProdVaults...)
	out.Keyvault.NonProdVaults = append([]string(nil), c.Keyvault.NonProdVaults...)
	out.Keyvault.KubeContexts = map[string]string{}
	for k, v := range c.Keyvault.KubeContexts {
		out.Keyvault.KubeContexts[k] = v
	}
	out.PGP.Services = nil
	for _, sv := range c.PGP.Services {
		sv.CellExtraScopes = append([]string(nil), sv.CellExtraScopes...)
		out.PGP.Services = append(out.PGP.Services, sv)
	}
	out.PGP.Cells = append([]string(nil), c.PGP.Cells...)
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

// prune drops environments with nothing left and products without environments.
func (c *Config) prune() {
	var ps Products
	for _, p := range c.Products {
		var es Envs
		for _, e := range p.Envs {
			if !e.empty() {
				es = append(es, e)
			}
		}
		if len(es) > 0 {
			p.Envs = es
			ps = append(ps, p)
		}
	}
	c.Products = ps
}
