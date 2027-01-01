// Package pgp provisions database-per-service PostgreSQL roles and databases for the products in the
// settings, and the server roles (monitoring, CDC, …) of their servers. It hands the generated
// credentials to Key Vault (ESO naming) or, without Key Vault, shows them once in the UI.
package pgp

import (
	"fmt"
	"sort"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

const (
	defaultAdminPort = 5432
	defaultAdminUser = "pgadmin"
	defaultSSLMode   = "require"
	defaultPoolSize  = 20
)

// Server is a PostgreSQL server with every default filled in.
type Server struct {
	Name             string       `json:"name"`
	Vault            string       `json:"vault"` // "": the vault of the environment a run is for
	AdminHost        string       `json:"admin_host"`
	AdminPort        int          `json:"admin_port"`
	AdminUser        string       `json:"admin_user"`
	AdminSecret      string       `json:"admin_secret"`
	AdminPasswordEnv string       `json:"admin_password_env"`
	AppHost          string       `json:"app_host"`
	AppPort          int          `json:"app_port"`
	MigrationHost    string       `json:"migration_host"`
	MigrationPort    int          `json:"migration_port"`
	Roles            []ServerRole `json:"roles"` // the server roles on it, overrides applied
}

// ServerRole is a server role on a server: its secret name worked out.
type ServerRole struct {
	shared.ServerRole
	SecretName string `json:"secret_name"`
}

// Env is an environment of a product.
type Env struct {
	Name    string            `json:"name"`
	Vault   string            `json:"vault"`
	Prod    bool              `json:"prod"`
	Servers map[string]string `json:"servers"` // logical name -> server; "default" is postgres
}

// Service is a service with its PostgreSQL role, scope and layout resolved.
type Service struct {
	Name        string   `json:"name"` // the role in the file
	Role        string   `json:"role"` // the PostgreSQL role (with the product's role_prefix)
	KVScope     string   `json:"kv_scope"`
	Layout      string   `json:"layout"`
	Server      string   `json:"server"` // logical server
	ExtraScopes []string `json:"extra_scopes"`
}

// Product is a product pgp provisions.
type Product struct {
	Name     string    `json:"name"`
	Envs     []Env     `json:"envs"`
	Services []Service `json:"services"`
}

// Inventory is everything a plan or a run needs, read fresh for every request.
type Inventory struct {
	Source   string          `json:"source"` // the settings file in use
	Shared   bool            `json:"shared"`
	KeyVault bool            `json:"key_vault"`
	SSLMode  string          `json:"sslmode"`
	PoolSize int             `json:"pool_size"`
	Products []Product       `json:"products"`
	Servers  []Server        `json:"servers"`
	Layouts  []shared.Layout `json:"layouts"` // the built-in single first
	cfg      shared.Config
}

// Product returns the product called name.
func (inv *Inventory) Product(name string) (Product, bool) {
	for _, p := range inv.Products {
		if p.Name == name {
			return p, true
		}
	}
	return Product{}, false
}

// Server returns the server called name.
func (inv *Inventory) Server(name string) (Server, bool) {
	for _, s := range inv.Servers {
		if s.Name == name {
			return s, true
		}
	}
	return Server{}, false
}

// Layout returns a layout ("" is single).
func (inv *Inventory) Layout(name string) shared.Layout {
	l, _ := inv.cfg.PGP.Layouts.Find(name)
	return l
}

// Env returns the environment called name.
func (p Product) Env(name string) (Env, bool) {
	for _, e := range p.Envs {
		if e.Name == name {
			return e, true
		}
	}
	return Env{}, false
}

// Service finds a service by its role in the file, its PostgreSQL role or kv_scope.
func (p Product) Service(name string) (Service, bool) {
	for _, s := range p.Services {
		if s.Name == name || s.Role == name || s.KVScope == name {
			return s, true
		}
	}
	return Service{}, false
}

// Logicals is the env's logical server names, default first.
func (e Env) Logicals() []string {
	out := []string{shared.DefaultServer}
	var rest []string
	for k := range e.Servers {
		if k != shared.DefaultServer {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// ServerFor is the server of a logical name ("" is default).
func (e Env) ServerFor(logical string) string {
	if logical == "" {
		logical = shared.DefaultServer
	}
	return e.Servers[logical]
}

// ServerVault is where a server's admin and server role passwords are for env.
func (s Server) ServerVault(e Env) string { return or(s.Vault, e.Vault) }

// Role returns the server role called name on s.
func (s Server) Role(name string) (ServerRole, bool) {
	for _, r := range s.Roles {
		if r.Name == name {
			return r, true
		}
	}
	return ServerRole{}, false
}

func or[T comparable](v, fallback T) T {
	var zero T
	if v == zero {
		return fallback
	}
	return v
}

func resolveServer(s shared.Server, roles shared.ServerRoles) Server {
	adminPort := or(s.AdminPort, defaultAdminPort)
	out := Server{Name: s.Name, Vault: s.Vault, AdminHost: s.AdminHost, AdminPort: adminPort,
		AdminUser:   or(s.AdminUser, defaultAdminUser),
		AdminSecret: or(s.AdminSecret, "platform--postgresql--"+s.Name+"--admin--Password"), AdminPasswordEnv: s.AdminPasswordEnv,
		AppHost: s.AppHost, AppPort: s.AppPort,
		MigrationHost: or(s.MigrationHost, s.AdminHost), MigrationPort: or(s.MigrationPort, adminPort),
		Roles: []ServerRole{}}
	for _, ref := range s.Roles {
		r, ok := roles.Find(ref.Name)
		if !ok {
			continue
		}
		on := r.On(ref)
		out.Roles = append(out.Roles, ServerRole{ServerRole: on, SecretName: on.SecretName(s.Name)})
	}
	return out
}

// Resolve turns pgp's settings into an inventory: defaults filled in and everything checked.
func Resolve(v shared.PGPView, source string, isShared bool) (*Inventory, error) {
	cfg := v.Config()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	// pgp builds names in the default layout only; in another one it would write them where nobody looks.
	if conv, err := v.Naming.Resolve(); err != nil || v.KeyVault {
		for _, p := range v.Products {
			if err != nil || len(p.Services()) > 0 && !conv.DefaultLayout(p.Name) {
				return nil, &shared.Invalid{Msg: fmt.Sprintf("pgp cannot write to Key Vault yet for %s: its secret names have a layout of their own.", p.Name)}
			}
		}
	}
	inv := &Inventory{Source: source, Shared: isShared, KeyVault: v.KeyVault, SSLMode: or(v.SSLMode, defaultSSLMode),
		PoolSize: or(v.PoolSize, defaultPoolSize), Products: []Product{}, Servers: []Server{},
		Layouts: append([]shared.Layout{shared.Single}, v.Layouts...), cfg: cfg}
	for _, s := range v.Servers {
		inv.Servers = append(inv.Servers, resolveServer(s, v.ServerRoles))
	}
	for _, p := range v.Products {
		np := Product{Name: p.Name, Envs: []Env{}, Services: []Service{}}
		for _, e := range p.Envs {
			if !e.HasPostgres() {
				continue
			}
			ne := Env{Name: e.Name, Vault: e.Vault, Prod: e.Prod || e.Name == "prod",
				Servers: map[string]string{shared.DefaultServer: e.Postgres}}
			for k, s := range e.PostgresServers {
				ne.Servers[k] = s
			}
			np.Envs = append(np.Envs, ne)
		}
		for _, s := range p.Services() {
			np.Services = append(np.Services, Service{Name: s.Role, Role: p.RoleOf(s), KVScope: s.Scope(),
				Layout: or(s.Layout, shared.SingleName), Server: or(s.Server, shared.DefaultServer),
				ExtraScopes: append([]string{}, s.ExtraScopes...)})
		}
		if len(np.Envs) > 0 || len(np.Services) > 0 {
			inv.Products = append(inv.Products, np)
		}
	}
	return inv, nil
}

// Database is one service database: the role and database of a service in an instance.
type Database struct {
	Service  Service
	Instance string
	DB       string
}

// Databases lists a service's databases, in instance order.
func (inv *Inventory) Databases(s Service) []Database {
	l := inv.Layout(s.Layout)
	var out []Database
	for _, i := range l.Each() {
		out = append(out, Database{Service: s, Instance: i, DB: l.DBName(s.Role, i)})
	}
	return out
}

// ServerDatabases lists every service database pgp puts on a server, across products and environments.
func (inv *Inventory) ServerDatabases(server string) []shared.PGDatabase {
	return inv.cfg.Databases(server)
}

// Secret is a Key Vault secret pgp writes.
type Secret struct {
	Service  string  `json:"service"`  // the service's PostgreSQL role, or the server role's name
	Instance *string `json:"instance"` // nil: no instance
	Kind     string  `json:"kind"`     // the layout secret's key without the instance, or "server role"
	Name     string  `json:"name"`
	DB       string  `json:"db"`     // the role (and database) the secret is for
	Vault    string  `json:"vault"`  // where it is written
	Server   string  `json:"server"` // the server it is on
	Role     bool    `json:"server_role"`
}

func connName(product, env, scope, key string) string {
	name, err := eso.AppSecret(product, env, scope, "ConnectionStrings--"+key)
	if err != nil {
		return product + "-" + env + "--" + scope + "--ConnectionStrings--" + key
	}
	return name
}

// kindOf is a layout secret's key with the instance left out: Cells--{instance} -> Cells.
func kindOf(s shared.LayoutSecret) string {
	return trimDashes(shared.Expand(s.Key, map[string]string{"instance": ""}))
}

func trimDashes(s string) string {
	for len(s) > 0 && s[len(s)-1] == '-' {
		s = s[:len(s)-1]
	}
	for len(s) > 0 && s[0] == '-' {
		s = s[1:]
	}
	return s
}

// ExpectedSecrets lists every secret a full run writes for a product's environment: the server roles of
// its servers, then the services' secrets grouped by service and instance.
func (inv *Inventory) ExpectedSecrets(p Product, e Env) []Secret {
	var rows []Secret
	seen := map[string]bool{}
	for _, logical := range e.Logicals() {
		srv, ok := inv.Server(e.ServerFor(logical))
		if !ok || seen[srv.Name] {
			continue
		}
		seen[srv.Name] = true
		for _, r := range srv.Roles {
			rows = append(rows, Secret{Service: r.Name, Kind: "server role", Name: r.SecretName, DB: r.Role,
				Vault: srv.ServerVault(e), Server: srv.Name, Role: true})
		}
	}
	for _, s := range p.Services {
		server := e.ServerFor(s.Server)
		for _, d := range inv.Databases(s) {
			rows = append(rows, inv.dbSecrets(p, e, server, d)...)
		}
	}
	return rows
}

func (inv *Inventory) dbSecrets(p Product, e Env, server string, d Database) []Secret {
	var inst *string
	if d.Instance != "" {
		i := d.Instance
		inst = &i
	}
	var rows []Secret
	for _, t := range layoutTargets(inv.Layout(d.Service.Layout), d.Service, d.Instance) {
		rows = append(rows, Secret{Service: d.Service.Role, Instance: inst, Kind: t.kind,
			Name: connName(p.Name, e.Name, t.scope, t.key), DB: d.DB, Vault: e.Vault, Server: server})
	}
	return rows
}

// layoutTarget is one secret of a database before its value is known.
type layoutTarget struct {
	scope, key, kind string
	secret           shared.LayoutSecret
}

// layoutTargets lists a database's secrets, the primary one first, then copies of it in extra scopes.
func layoutTargets(l shared.Layout, s Service, instance string) []layoutTarget {
	var primary, rest []layoutTarget
	for _, ls := range l.Secrets {
		t := layoutTarget{scope: s.KVScope, key: ls.KeyIn(instance), kind: kindOf(ls), secret: ls}
		if ls.Primary {
			primary = append(primary, t)
			for _, x := range s.ExtraScopes {
				rest = append(rest, layoutTarget{scope: x, key: t.key, kind: fmt.Sprintf("%s (%s)", t.kind, x), secret: ls})
			}
			continue
		}
		rest = append(rest, t)
	}
	// Extra-scope copies come after the layout's own secrets, as they always did.
	var own, copies []layoutTarget
	for _, t := range rest {
		if t.scope == s.KVScope {
			own = append(own, t)
		} else {
			copies = append(copies, t)
		}
	}
	return append(append(primary, own...), copies...)
}
