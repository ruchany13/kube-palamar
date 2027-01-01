package shared

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
)

// pgp's part of the file:
//
//	pgp:
//	  key_vault: true
//	  servers:                 # PostgreSQL servers, each described once
//	    shop-test:
//	      vault: kv-shop-test-01   # where its admin password and server role passwords live (default: the env's vault)
//	      admin_host: pg-test.example.internal
//	      app_host: shop-test-pooler.db.svc.cluster.local
//	      app_port: 5432
//	      roles: {monitoring: {}}  # server roles created on it
//	  server_roles:            # roles of the server rather than of a product: monitoring, CDC, ...
//	    monitoring: {role: otel_reader, secret: "platform--otel--postgres--{server}--password", server_grants: [pg_monitor], ...}
//	  layouts:                 # how a service is split into databases and which secrets each one gets
//	    cells: {instances: [root, pool-01], db: "{role}_{instance:nodash}", secrets: [...]}
//	products:
//	  shop:
//	    environments: {test: {vault: kv-shop-test-01, postgres: shop-test}}
//	    pgp: {services: [{role: orders}, {role: billing_api, layout: cells}]}

var (
	// NameKeyRE is the name of a server, server role, layout or logical server.
	NameKeyRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,40}$`)
	// PrefixRE is a product's role_prefix.
	PrefixRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)
	// SecretKeyRE is the key part of a layout secret once its placeholders are filled in.
	SecretKeyRE = regexp.MustCompile(`^[A-Za-z0-9]+(?:--?[A-Za-z0-9]+)*$`)
	// SettingValueRE is a role setting's value: a number with an optional unit.
	SettingValueRE = regexp.MustCompile(`^[0-9]{1,9}(us|ms|s|min|h|d|kB|MB|GB)?$`)
	placeholderRE  = regexp.MustCompile(`\{([a-z]+)(:nodash)?\}`)
)

// The words server roles are built from. Each maps to fixed SQL in pgp; nothing in the file is SQL.
var (
	ServerGrants  = []string{"pg_monitor", "pg_read_all_stats", "pg_read_all_settings", "pg_read_all_data", "pg_stat_scan_tables"}
	RoleAttrs     = []string{"replication"}
	DBPrivileges  = []string{"connect", "usage_schema", "select_tables", "select_sequences"}
	RoleSettings  = []string{"statement_timeout", "idle_in_transaction_session_timeout", "idle_session_timeout", "lock_timeout", "work_mem"}
	SecretHosts   = []string{"app", "migration"}
	SecretFormats = []string{"npgsql", "npgsql-pool"}
)

// AllDatabases in a server role's databases means every service database on the server.
const AllDatabases = "*"

// DefaultServer is the logical name of an environment's `postgres` server.
const DefaultServer = "default"

// ---- servers -------------------------------------------------------------------

// Server is a PostgreSQL server. Only admin_host, app_host and app_port are required.
type Server struct {
	Name             string `yaml:"-" json:"name"`
	Vault            string `yaml:"vault,omitempty" json:"vault"` // admin and server role passwords; default: the env's vault
	AdminHost        string `yaml:"admin_host,omitempty" json:"admin_host"`
	AdminPort        int    `yaml:"admin_port,omitempty" json:"admin_port"`
	AdminUser        string `yaml:"admin_user,omitempty" json:"admin_user"`
	AdminSecret      string `yaml:"admin_secret,omitempty" json:"admin_secret"`             // Key Vault secret NAME
	AdminPasswordEnv string `yaml:"admin_password_env,omitempty" json:"admin_password_env"` // local env var NAME
	AppHost          string `yaml:"app_host,omitempty" json:"app_host"`
	AppPort          int    `yaml:"app_port,omitempty" json:"app_port"`
	MigrationHost    string `yaml:"migration_host,omitempty" json:"migration_host"`
	MigrationPort    int    `yaml:"migration_port,omitempty" json:"migration_port"`
	// Prod is the answer to "test or production?" on pgp's page. Not answered (nil) counts as production, and
	// so does a server that a `prod: true` environment uses.
	Prod  *bool    `yaml:"prod,omitempty" json:"prod,omitempty"`
	Roles RoleRefs `yaml:"roles,omitempty" json:"roles"`
}

func (s *Server) setName(n string) { s.Name = n }

// Servers keeps the order of the YAML mapping.
type Servers []Server

func (l *Servers) UnmarshalYAML(n *yaml.Node) (err error) {
	*l, err = decodeNamed[Server](n, "pgp.servers")
	return err
}
func (l Servers) MarshalYAML() (any, error) {
	return encodeNamed(l, func(s Server) string { return s.Name })
}

// Find returns the server called name.
func (l Servers) Find(name string) (Server, bool) {
	return findNamed(l, name, func(s Server) string { return s.Name })
}

// RoleRef puts a server role on a server; secret and databases override the role's.
type RoleRef struct {
	Name      string    `yaml:"-" json:"name"`
	Secret    string    `yaml:"secret,omitempty" json:"secret"`
	Databases *[]string `yaml:"databases,omitempty" json:"databases"`
}

func (r *RoleRef) setName(n string) { r.Name = n }

// RoleRefs keeps the order of the YAML mapping.
type RoleRefs []RoleRef

func (l *RoleRefs) UnmarshalYAML(n *yaml.Node) (err error) {
	*l, err = decodeNamed[RoleRef](n, "roles")
	return err
}
func (l RoleRefs) MarshalYAML() (any, error) {
	return encodeNamed(l, func(r RoleRef) string { return r.Name })
}

// ---- server roles --------------------------------------------------------------

// ServerRole is a role of the server rather than of a product (monitoring, CDC, backups…), made from fixed
// words: server_grants (predefined roles), attributes, settings, and privileges in service databases.
type ServerRole struct {
	Name         string            `yaml:"-" json:"name"`
	Role         string            `yaml:"role" json:"role"`
	Secret       string            `yaml:"secret" json:"secret"` // template: {server}, {role}
	ServerGrants []string          `yaml:"server_grants,omitempty" json:"server_grants"`
	Attributes   []string          `yaml:"attributes,omitempty" json:"attributes"`
	Settings     map[string]string `yaml:"settings,omitempty" json:"settings"`
	Databases    []string          `yaml:"databases,omitempty" json:"databases"` // "*" or service roles
	DBPrivileges []string          `yaml:"db_privileges,omitempty" json:"db_privileges"`
}

func (r *ServerRole) setName(n string) { r.Name = n }

// ServerRoles keeps the order of the YAML mapping (also the order they are created in).
type ServerRoles []ServerRole

func (l *ServerRoles) UnmarshalYAML(n *yaml.Node) (err error) {
	*l, err = decodeNamed[ServerRole](n, "pgp.server_roles")
	return err
}
func (l ServerRoles) MarshalYAML() (any, error) {
	return encodeNamed(l, func(r ServerRole) string { return r.Name })
}

// Find returns the server role called name.
func (l ServerRoles) Find(name string) (ServerRole, bool) {
	return findNamed(l, name, func(r ServerRole) string { return r.Name })
}

// On returns the role as it applies to a server: the server's overrides filled in.
func (r ServerRole) On(ref RoleRef) ServerRole {
	out := r
	out.ServerGrants = append([]string(nil), r.ServerGrants...)
	out.Attributes = append([]string(nil), r.Attributes...)
	out.DBPrivileges = append([]string(nil), r.DBPrivileges...)
	out.Databases = append([]string(nil), r.Databases...)
	out.Settings = map[string]string{}
	for k, v := range r.Settings {
		out.Settings[k] = v
	}
	if ref.Secret != "" {
		out.Secret = ref.Secret
	}
	if ref.Databases != nil {
		out.Databases = append([]string(nil), (*ref.Databases)...)
	}
	return out
}

// Covers reports whether the role has privileges in the databases of the service whose role is role.
func (r ServerRole) Covers(role string) bool {
	return len(r.DBPrivileges) > 0 && (contains(r.Databases, AllDatabases) || contains(r.Databases, role))
}

// SecretName is the role's password secret on server.
func (r ServerRole) SecretName(server string) string {
	return Expand(r.Secret, map[string]string{"server": server, "role": r.Role})
}

// ---- layouts -------------------------------------------------------------------

// LayoutSecret is one secret written for each database of a layout: the connection string, under
// `<app>-<env>--<scope>--ConnectionStrings--<key>`. The primary one is where an existing password is read
// back from, and the one copied to a service's extra_scopes.
type LayoutSecret struct {
	Key     string `yaml:"key" json:"key"`                 // template: {instance}
	Host    string `yaml:"host,omitempty" json:"host"`     // app (default) | migration
	Format  string `yaml:"format,omitempty" json:"format"` // npgsql (default) | npgsql-pool
	Primary bool   `yaml:"primary,omitempty" json:"primary"`
}

// HostOr is the host, app by default.
func (s LayoutSecret) HostOr() string { return or(s.Host, "app") }

// FormatOr is the format, npgsql by default.
func (s LayoutSecret) FormatOr() string { return or(s.Format, "npgsql") }

// Layout is how a service is split into databases: one per instance (none: a single database), named by
// db (the role has the same name), each getting secrets.
type Layout struct {
	Name      string         `yaml:"-" json:"name"`
	Instances []string       `yaml:"instances,omitempty" json:"instances"`
	DB        string         `yaml:"db" json:"db"` // template: {role}, {instance}, {instance:nodash}
	Secrets   []LayoutSecret `yaml:"secrets" json:"secrets"`
}

func (l *Layout) setName(n string) { l.Name = n }

// Layouts keeps the order of the YAML mapping.
type Layouts []Layout

func (l *Layouts) UnmarshalYAML(n *yaml.Node) (err error) {
	*l, err = decodeNamed[Layout](n, "pgp.layouts")
	return err
}
func (l Layouts) MarshalYAML() (any, error) {
	return encodeNamed(l, func(x Layout) string { return x.Name })
}

// SingleName is the built-in layout: one database named like the role, with a DefaultConnection.
const SingleName = "single"

// Single is the built-in layout services use unless they name another.
var Single = Layout{Name: SingleName, DB: "{role}",
	Secrets: []LayoutSecret{{Key: "DefaultConnection", Host: "app", Format: "npgsql", Primary: true}}}

// Find returns the layout called name; "" and "single" are the built-in one.
func (l Layouts) Find(name string) (Layout, bool) {
	if name == "" || name == SingleName {
		return Single, true
	}
	return findNamed(l, name, func(x Layout) string { return x.Name })
}

// DBName is the database (and role) of a service role in an instance ("" without instances).
func (l Layout) DBName(role, instance string) string {
	return Expand(l.DB, map[string]string{"role": role, "instance": instance})
}

// Key is a secret's key in an instance.
func (s LayoutSecret) KeyIn(instance string) string {
	return Expand(s.Key, map[string]string{"instance": instance})
}

// Each is the layout's instances, or one "" without them.
func (l Layout) Each() []string {
	if len(l.Instances) == 0 {
		return []string{""}
	}
	return l.Instances
}

// ---- products ------------------------------------------------------------------

// Service is a database-per-service entry: a role and its database(s), split as its layout says.
type Service struct {
	Role        string   `yaml:"role" json:"role"`
	KVScope     string   `yaml:"kv_scope,omitempty" json:"kv_scope"`
	Layout      string   `yaml:"layout,omitempty" json:"layout"`             // default: single
	Server      string   `yaml:"server,omitempty" json:"server"`             // logical server; default: the env's postgres
	ExtraScopes []string `yaml:"extra_scopes,omitempty" json:"extra_scopes"` // copies of the primary secret
}

// Scope is kv_scope, or the role with "_" as "-".
func (s Service) Scope() string {
	if s.KVScope != "" {
		return s.KVScope
	}
	return strings.ReplaceAll(s.Role, "_", "-")
}

// ProductPGP is a product's pgp part: its services and an optional prefix for their PostgreSQL roles.
type ProductPGP struct {
	RolePrefix string    `yaml:"role_prefix,omitempty" json:"role_prefix"`
	Services   []Service `yaml:"services,omitempty" json:"services"`
}

// PGP is pgp's section.
type PGP struct {
	KeyVault    bool        `yaml:"key_vault,omitempty" json:"key_vault"`
	SSLMode     string      `yaml:"sslmode,omitempty" json:"sslmode"`
	PoolSize    int         `yaml:"pool_size,omitempty" json:"pool_size"` // Maximum Pool Size of npgsql-pool
	Servers     Servers     `yaml:"servers,omitempty" json:"servers"`
	ServerRoles ServerRoles `yaml:"server_roles,omitempty" json:"server_roles"`
	Layouts     Layouts     `yaml:"layouts,omitempty" json:"layouts"`
	// ProdConfirmation false: a change on a production server is not confirmed by typing. Left out means true.
	ProdConfirmation *bool `yaml:"prod_confirmation,omitempty" json:"prod_confirmation,omitempty"`
	// ServiceList shows or hides the service list (products, environments, services) on pgp's page. Left out
	// means shown when the file has services.
	ServiceList *bool `yaml:"service_list,omitempty" json:"service_list,omitempty"`
}

// Empty reports whether nothing is set.
func (p PGP) Empty() bool {
	return !p.KeyVault && p.SSLMode == "" && p.PoolSize == 0 && len(p.Servers) == 0 && len(p.ServerRoles) == 0 && len(p.Layouts) == 0 &&
		p.ProdConfirmation == nil && p.ServiceList == nil
}

// ServerFor is the server an env gives a logical server name ("" is the env's postgres).
func (e Env) ServerFor(logical string) string {
	if logical == "" || logical == DefaultServer {
		return e.Postgres
	}
	return e.PostgresServers[logical]
}

// HasPostgres reports whether pgp provisions the env.
func (e Env) HasPostgres() bool { return e.Postgres != "" }

// ServicesOf returns a product's services ("" PGP: none).
func (p Product) Services() []Service {
	if p.PGP == nil {
		return nil
	}
	return p.PGP.Services
}

// RoleOf is the PostgreSQL role of a service of p (its role with the product's prefix).
func (p Product) RoleOf(s Service) string {
	if p.PGP == nil {
		return s.Role
	}
	return p.PGP.RolePrefix + s.Role
}

// ---- templates -----------------------------------------------------------------

// Expand fills {name} and {name:nodash} (dashes removed) placeholders from vars.
func Expand(tmpl string, vars map[string]string) string {
	return placeholderRE.ReplaceAllStringFunc(tmpl, func(m string) string {
		sub := placeholderRE.FindStringSubmatch(m)
		v, ok := vars[sub[1]]
		if !ok {
			return m
		}
		if sub[2] != "" {
			v = strings.ReplaceAll(v, "-", "")
		}
		return v
	})
}

// checkTemplate reports placeholders outside allowed and stray braces; it returns the names used.
func checkTemplate(where, tmpl string, allowed ...string) (map[string]bool, error) {
	used := map[string]bool{}
	for _, m := range placeholderRE.FindAllStringSubmatch(tmpl, -1) {
		if !contains(allowed, m[1]) {
			return nil, invalid("%s: {%s} is not a placeholder here; use %s.", where, m[1], braces(allowed))
		}
		used[m[1]] = true
	}
	if strings.ContainsAny(placeholderRE.ReplaceAllString(tmpl, ""), "{}") {
		return nil, invalid("%s: %q has a brace that is not a placeholder (%s).", where, tmpl, braces(allowed))
	}
	return used, nil
}

func braces(names []string) string {
	var out []string
	for _, n := range names {
		out = append(out, "{"+n+"}")
	}
	return strings.Join(out, ", ")
}

func or[T comparable](v, fallback T) T {
	var zero T
	if v == zero {
		return fallback
	}
	return v
}

func allIn(where, what string, list, allowed []string) error {
	seen := map[string]bool{}
	for _, x := range list {
		if !contains(allowed, x) {
			return invalid("%s: %s %q is not one of %s.", where, what, x, strings.Join(allowed, ", "))
		}
		if seen[x] {
			return invalid("%s: %s %q is listed twice.", where, what, x)
		}
		seen[x] = true
	}
	return nil
}

// ---- validation ----------------------------------------------------------------

func validateServer(s Server) error {
	w := "pgp.servers." + s.Name
	if !NameKeyRE.MatchString(s.Name) {
		return invalid("Server name %q: lowercase letters, digits and '-', starting with a letter.", s.Name)
	}
	if s.AdminHost == "" || s.AppHost == "" || s.AppPort == 0 {
		return invalid("%s: admin_host, app_host and app_port are required.", w)
	}
	if s.Vault != "" && !VaultRE.MatchString(s.Vault) {
		return invalid("%s: %q is not a Key Vault name.", w, s.Vault)
	}
	for k, h := range map[string]string{"admin_host": s.AdminHost, "app_host": s.AppHost, "migration_host": s.MigrationHost} {
		if h != "" && !HostRE.MatchString(h) {
			return invalid("%s: %s %q is not a host name.", w, k, h)
		}
	}
	for k, p := range map[string]int{"admin_port": s.AdminPort, "app_port": s.AppPort, "migration_port": s.MigrationPort} {
		if err := port(w+" "+k, p); err != nil {
			return err
		}
	}
	if s.AdminUser != "" && !UserRE.MatchString(s.AdminUser) {
		return invalid("%s: admin_user %q is not a PostgreSQL user name.", w, s.AdminUser)
	}
	if s.AdminSecret != "" && (!eso.NameRE.MatchString(s.AdminSecret) || !strings.Contains(s.AdminSecret, "--")) {
		return invalid("%s: admin_secret %q must be a Key Vault secret name like <scope>--<key>.", w, s.AdminSecret)
	}
	if s.AdminPasswordEnv != "" && !EnvVarRE.MatchString(s.AdminPasswordEnv) {
		return invalid("%s: admin_password_env %q is not an environment variable name.", w, s.AdminPasswordEnv)
	}
	return nil
}

func validateServerRole(r ServerRole) error {
	w := "pgp.server_roles." + r.Name
	if !NameKeyRE.MatchString(r.Name) {
		return invalid("Server role name %q: lowercase letters, digits and '-', starting with a letter.", r.Name)
	}
	if !RoleRE.MatchString(r.Role) {
		return invalid("%s: role %q: lowercase letters, digits and '_', starting with a letter, at most 63.", w, r.Role)
	}
	if r.Secret == "" {
		return invalid("%s: secret is required: the Key Vault name of its password, e.g. platform--%s--postgres--{server}--password.", w, r.Name)
	}
	if err := allIn(w, "server_grants", r.ServerGrants, ServerGrants); err != nil {
		return err
	}
	if err := allIn(w, "attributes", r.Attributes, RoleAttrs); err != nil {
		return err
	}
	if err := allIn(w, "db_privileges", r.DBPrivileges, DBPrivileges); err != nil {
		return err
	}
	keys := make([]string, 0, len(r.Settings))
	for k := range r.Settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if err := allIn(w, "setting", keys, RoleSettings); err != nil {
		return err
	}
	for _, k := range keys {
		if !SettingValueRE.MatchString(r.Settings[k]) {
			return invalid("%s: setting %s %q: a number with an optional unit (ms, s, min, h, kB, MB, GB).", w, k, r.Settings[k])
		}
	}
	return validateRoleDatabases(w, r.Databases, r.DBPrivileges)
}

func validateRoleDatabases(w string, dbs, privileges []string) error {
	seen := map[string]bool{}
	for _, d := range dbs {
		if d != AllDatabases && !RoleRE.MatchString(d) {
			return invalid("%s: databases %q: \"*\" or a service's PostgreSQL role.", w, d)
		}
		if seen[d] {
			return invalid("%s: databases %q is listed twice.", w, d)
		}
		seen[d] = true
	}
	if len(dbs) > 0 && len(privileges) == 0 {
		return invalid("%s: databases are listed but db_privileges is empty, so nothing would be granted in them.", w)
	}
	return nil
}

func validateLayout(l Layout) error {
	w := "pgp.layouts." + l.Name
	if l.Name == SingleName {
		return invalid("pgp.layouts: %q is the built-in layout (one database, DefaultConnection); give yours another name.", SingleName)
	}
	if !NameKeyRE.MatchString(l.Name) {
		return invalid("Layout name %q: lowercase letters, digits and '-', starting with a letter.", l.Name)
	}
	seen := map[string]bool{}
	for _, i := range l.Instances {
		if !CellRE.MatchString(i) {
			return invalid("%s: instance %q: lowercase letters, digits and '-', starting with a letter.", w, i)
		}
		if seen[i] {
			return invalid("%s: instance %q is listed twice.", w, i)
		}
		seen[i] = true
	}
	has := len(l.Instances) > 0
	used, err := checkTemplate(w+" db", l.DB, "role", "instance")
	if err != nil {
		return err
	}
	if !used["role"] {
		return invalid("%s: db %q must contain {role}.", w, l.DB)
	}
	if has != used["instance"] {
		if has {
			return invalid("%s: db %q must contain {instance} (or {instance:nodash}): every instance needs its own database.", w, l.DB)
		}
		return invalid("%s: db %q uses {instance} but the layout has no instances.", w, l.DB)
	}
	for _, i := range l.Each() {
		if db := l.DBName("x", i); !RoleRE.MatchString(db) {
			return invalid("%s: db %q gives %q: lowercase letters, digits and '_' only (use {instance:nodash}).", w, l.DB, db)
		}
	}
	if len(l.Secrets) == 0 {
		return invalid("%s: at least one secret is needed.", w)
	}
	primary := 0
	keys := map[string]bool{}
	for _, s := range l.Secrets {
		if s.Primary {
			primary++
		}
		used, err := checkTemplate(w+" secret key", s.Key, "instance")
		if err != nil {
			return err
		}
		if has != used["instance"] {
			if has {
				return invalid("%s: secret key %q must contain {instance}: every instance needs its own secret.", w, s.Key)
			}
			return invalid("%s: secret key %q uses {instance} but the layout has no instances.", w, s.Key)
		}
		for _, i := range l.Each() {
			k := s.KeyIn(i)
			if !SecretKeyRE.MatchString(k) {
				return invalid("%s: secret key %q gives %q: letters, digits and '-' only.", w, s.Key, k)
			}
			if keys[k] {
				return invalid("%s: secret key %q is used twice.", w, k)
			}
			keys[k] = true
		}
		if s.Host != "" && !contains(SecretHosts, s.Host) {
			return invalid("%s: secret %q: host must be app or migration.", w, s.Key)
		}
		if s.Format != "" && !contains(SecretFormats, s.Format) {
			return invalid("%s: secret %q: format must be one of %s.", w, s.Key, strings.Join(SecretFormats, ", "))
		}
	}
	if primary != 1 {
		return invalid("%s: exactly one secret must be primary (where an existing password is read back from); %d are.", w, primary)
	}
	return nil
}

func validateProductPGP(p Product, layouts Layouts) error {
	if p.PGP == nil {
		return nil
	}
	if p.PGP.RolePrefix != "" && !PrefixRE.MatchString(p.PGP.RolePrefix) {
		return invalid("%s: role_prefix %q: lowercase letters, digits and '_', starting with a letter.", p.Name, p.PGP.RolePrefix)
	}
	roles := map[string]bool{}
	for _, s := range p.PGP.Services {
		w := p.Name + " service " + s.Role
		if !RoleRE.MatchString(p.RoleOf(s)) {
			return invalid("%s service role %q: lowercase letters, digits and '_', starting with a letter, at most 63 (with the prefix).", p.Name, s.Role)
		}
		if roles[s.Role] {
			return invalid("%s: service %q is listed twice.", p.Name, s.Role)
		}
		roles[s.Role] = true
		if !eso.ScopeRE.MatchString(s.Scope()) {
			return invalid("%s: kv_scope %q: lowercase letters, digits and single dashes.", w, s.Scope())
		}
		for _, x := range s.ExtraScopes {
			if !eso.ScopeRE.MatchString(x) {
				return invalid("%s: extra_scopes %q: lowercase letters, digits and single dashes.", w, x)
			}
		}
		l, ok := layouts.Find(s.Layout)
		if !ok {
			return invalid("%s: layout %q is not defined under pgp.layouts.", w, s.Layout)
		}
		for _, i := range l.Each() {
			if db := l.DBName(p.RoleOf(s), i); !RoleRE.MatchString(db) {
				return invalid("%s: its database %q is longer than 63 characters or not a valid name.", w, db)
			}
		}
		if s.Server != "" && s.Server != DefaultServer && !NameKeyRE.MatchString(s.Server) {
			return invalid("%s: server %q is not a logical server name.", w, s.Server)
		}
	}
	return nil
}

// PGDatabase is a service database on a server.
type PGDatabase struct {
	Product  string
	Env      string
	Service  string // the service's role in the file
	Role     string // its PostgreSQL role (with the product's prefix)
	Instance string
	DB       string
}

// Databases lists the service databases pgp puts on server, across products and environments.
func (c Config) Databases(server string) []PGDatabase {
	var out []PGDatabase
	for _, p := range c.Products {
		for _, e := range p.Envs {
			for _, s := range p.Services() {
				if e.ServerFor(s.Server) != server || server == "" {
					continue
				}
				l, ok := c.PGP.Layouts.Find(s.Layout)
				if !ok {
					continue
				}
				for _, i := range l.Each() {
					out = append(out, PGDatabase{Product: p.Name, Env: e.Name, Service: s.Role, Role: p.RoleOf(s),
						Instance: i, DB: l.DBName(p.RoleOf(s), i)})
				}
			}
		}
	}
	return out
}

// validatePGPRefs checks what refers to what: environments to servers, services to logical servers,
// servers to server roles, and that names do not collide on a server.
func (c Config) validatePGPRefs() error {
	p := c.PGP
	for _, s := range p.Servers {
		for _, ref := range s.Roles {
			r, ok := p.ServerRoles.Find(ref.Name)
			w := "pgp.servers." + s.Name + ".roles." + ref.Name
			if !ok {
				return invalid("%s: there is no server role %q under pgp.server_roles.", w, ref.Name)
			}
			on := r.On(ref)
			if _, err := checkTemplate(w+" secret", on.Secret, "server", "role"); err != nil {
				return err
			}
			if n := on.SecretName(s.Name); !eso.NameRE.MatchString(n) || !strings.Contains(n, "--") {
				return invalid("%s: secret %q must be a Key Vault secret name like <scope>--<key>.", w, n)
			}
			if ref.Databases != nil {
				if err := validateRoleDatabases(w, on.Databases, on.DBPrivileges); err != nil {
					return err
				}
			}
		}
	}
	// Environments and the servers they use.
	vaults := map[string]map[string]bool{}
	for _, prod := range c.Products {
		for _, e := range prod.Envs {
			w := prod.Name + "/" + e.Name
			if e.Postgres == "" && len(e.PostgresServers) > 0 {
				return invalid("%s: postgres_servers needs postgres (the default server) too.", w)
			}
			logicals := map[string]string{DefaultServer: e.Postgres}
			for k, v := range e.PostgresServers {
				if !NameKeyRE.MatchString(k) || k == DefaultServer {
					return invalid("%s: postgres_servers %q is not a logical server name.", w, k)
				}
				logicals[k] = v
			}
			if e.Postgres == "" {
				continue
			}
			for k, name := range logicals {
				if _, ok := p.Servers.Find(name); !ok {
					return invalid("%s: postgres%s %q is not a server under pgp.servers.", w, map[bool]string{true: "", false: "_servers." + k}[k == DefaultServer], name)
				}
				if vaults[name] == nil {
					vaults[name] = map[string]bool{}
				}
				if e.Vault != "" {
					vaults[name][e.Vault] = true
				}
			}
			if p.KeyVault && e.Vault == "" {
				return invalid("%s: pgp uses Key Vault, so an environment with PostgreSQL needs a vault.", w)
			}
			for _, s := range prod.Services() {
				if e.ServerFor(s.Server) == "" {
					return invalid("%s: service %s is on server %q, which the environment does not name in postgres_servers.", w, s.Role, s.Server)
				}
			}
		}
	}
	for _, s := range p.Servers {
		if s.Vault == "" && len(vaults[s.Name]) > 1 {
			var list []string
			for v := range vaults[s.Name] {
				list = append(list, v)
			}
			sort.Strings(list)
			return invalid("pgp.servers.%s: environments with different vaults use it (%s), so give the server its own vault: its admin and server role passwords live there.", s.Name, strings.Join(list, ", "))
		}
	}
	// Names on each server.
	for _, s := range p.Servers {
		owner := map[string]string{}
		for _, ref := range s.Roles {
			r, _ := p.ServerRoles.Find(ref.Name)
			if prev, ok := owner[r.Role]; ok {
				return invalid("pgp.servers.%s: server roles %s and %s are both PostgreSQL role %s.", s.Name, prev, ref.Name, r.Role)
			}
			owner[r.Role] = "server role " + ref.Name
		}
		for _, d := range c.Databases(s.Name) {
			who := fmt.Sprintf("%s/%s service %s", d.Product, d.Env, d.Service)
			if prev, ok := owner[d.DB]; ok {
				return invalid("pgp.servers.%s: %s and %s both need the database (and role) %s; give a product a role_prefix or put them on different servers.", s.Name, prev, who, d.DB)
			}
			owner[d.DB] = who
		}
	}
	return nil
}

// ValidatePGP checks pgp's section and the pgp parts of the products.
func (c Config) ValidatePGP() error {
	p := c.PGP
	if p.SSLMode != "" && !contains(SSLModes, p.SSLMode) {
		return invalid("sslmode must be one of %s.", strings.Join(SSLModes, ", "))
	}
	if p.PoolSize < 0 || p.PoolSize > 10000 {
		return invalid("pool_size must be a positive number.")
	}
	seen := map[string]bool{}
	for _, s := range p.Servers {
		if seen[s.Name] {
			return invalid("Server %q is listed twice.", s.Name)
		}
		seen[s.Name] = true
		if err := validateServer(s); err != nil {
			return err
		}
	}
	seen = map[string]bool{}
	for _, r := range p.ServerRoles {
		if seen[r.Name] {
			return invalid("Server role %q is listed twice.", r.Name)
		}
		seen[r.Name] = true
		if err := validateServerRole(r); err != nil {
			return err
		}
	}
	seen = map[string]bool{}
	for _, l := range p.Layouts {
		if seen[l.Name] {
			return invalid("Layout %q is listed twice.", l.Name)
		}
		seen[l.Name] = true
		if err := validateLayout(l); err != nil {
			return err
		}
	}
	for _, prod := range c.Products {
		if err := validateProductPGP(prod, p.Layouts); err != nil {
			return err
		}
	}
	return c.validatePGPRefs()
}
