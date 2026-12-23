package pgp

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/pgp/saved"
)

// Admin password sources.
const (
	ModeVault  = "vault"  // read from Key Vault (admin_secret)
	ModeManual = "manual" // typed in; lives only in memory for the run
	ModeLocal  = "local"  // the env var named by admin_password_env, else PGPASSWORD or ~/.pgpass
	ModeSaved  = "saved"  // saved on this computer (OS keychain or the encrypted file), see package saved
)

// Step kinds.
const (
	KindServerRole = "server_role"
	KindService    = "service"
)

var scopes = []string{"all", "infra", "service"}

// Params is what the Provision form sends: one product's environment on one of its servers. It never
// holds a password.
type Params struct {
	Product     string   `json:"product"`
	Env         string   `json:"env"`
	Server      string   `json:"server"` // logical server; "" is the environment's postgres
	Scope       string   `json:"scope"`
	Services    []string `json:"services"`
	Instances   []string `json:"instances"`
	ServerRoles []string `json:"server_roles"` // infra and all: which server roles; none picked is all
	Rotate      []string `json:"rotate"`
	AdminUser   string   `json:"admin_user"`
	AdminMode   string   `json:"admin_mode"`
	AdminSecret string   `json:"admin_secret"`
	// Remember saves a typed (manual) admin password on this computer once it has logged in.
	Remember bool `json:"remember"`
}

// Step is one unit of work: a server role, a service's database, or one instance of it (<role>@<instance>).
type Step struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Role       string `json:"role"` // the PostgreSQL role (and, for services, database) the step makes
	Base       string `json:"base"` // the service's role (instance steps) or Role
	Instance   string `json:"instance,omitempty"`
	ServerRole string `json:"server_role,omitempty"`
}

// Plan is a validated selection.
type Plan struct {
	Params   Params
	Product  Product
	Env      Env
	Server   Server
	Steps    []Step
	Services []Service
	Roles    []ServerRole // the server roles the run makes
}

func errf(format string, a ...any) error { return fmt.Errorf(format, a...) }

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var roleRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

func onlyOne(inv *Inventory, p Params) (Product, Env, error) {
	if p.Product == "" && len(inv.Products) == 1 {
		p.Product = inv.Products[0].Name
	}
	prod, ok := inv.Product(p.Product)
	if !ok {
		return Product{}, Env{}, errf("Unknown product: %s.", p.Product)
	}
	env, ok := prod.Env(p.Env)
	if !ok {
		return Product{}, Env{}, errf("Unknown environment of %s: %s.", prod.Name, p.Env)
	}
	return prod, env, nil
}

// Validate checks p against the inventory, fills in defaults and works out the steps.
func (p Params) Validate(inv *Inventory) (*Plan, error) {
	prod, env, err := onlyOne(inv, p)
	if err != nil {
		return nil, err
	}
	p.Product = prod.Name
	p.Server = or(p.Server, shared.DefaultServer)
	srv, ok := inv.Server(env.ServerFor(p.Server))
	if !ok {
		return nil, errf("%s/%s has no server %q.", prod.Name, env.Name, p.Server)
	}
	if !has(scopes, p.Scope) {
		return nil, errf("Scope must be all, infra or service.")
	}
	if p.Scope == "service" && len(p.Services) == 0 {
		return nil, errf("Pick at least one service for the service scope.")
	}
	if p.Scope != "service" && len(p.Services) > 0 {
		return nil, errf("Services are picked only in the service scope.")
	}
	if p.Scope == "infra" && len(p.Instances) > 0 {
		return nil, errf("Instances are not used in the infra scope.")
	}
	if p.Scope == "service" && len(p.ServerRoles) > 0 {
		return nil, errf("Server roles are picked only in the infra and all scopes.")
	}
	if p.AdminUser != "" && !shared.UserRE.MatchString(p.AdminUser) {
		return nil, errf("Invalid admin user name.")
	}
	if p.AdminUser == "" {
		p.AdminUser = srv.AdminUser
	}
	switch p.AdminMode {
	case "":
		p.AdminMode = ModeManual
		if inv.KeyVault {
			p.AdminMode = ModeVault
		}
	case ModeVault, ModeManual, ModeLocal, ModeSaved:
	default:
		return nil, errf("Admin password source must be vault, manual, local or saved.")
	}
	if p.AdminMode != ModeManual {
		p.Remember = false
	}
	if p.AdminMode == ModeVault {
		if !inv.KeyVault {
			return nil, errf("Key Vault is off: type the admin password or use a local one.")
		}
		p.AdminSecret = strings.TrimSpace(p.AdminSecret)
		if p.AdminSecret == "" {
			p.AdminSecret = srv.AdminSecret
		}
		if !eso.NameRE.MatchString(p.AdminSecret) || !strings.Contains(p.AdminSecret, "--") {
			return nil, errf("The admin password secret must be a Key Vault secret name like <scope>--<key>.")
		}
	} else {
		p.AdminSecret = ""
	}

	plan := &Plan{Product: prod, Env: env, Server: srv}
	switch p.Scope {
	case "all":
		for _, s := range prod.Services {
			if s.Server == p.Server {
				plan.Services = append(plan.Services, s)
			}
		}
	case "service":
		seen := map[string]bool{}
		for _, name := range p.Services {
			s, ok := prod.Service(name)
			if !ok {
				return nil, errf("Not a service of %s: %s.", prod.Name, name)
			}
			if s.Server != p.Server {
				return nil, errf("%s is on server %q; pick that server to provision it.", s.Name, s.Server)
			}
			if !seen[s.Role] {
				seen[s.Role] = true
				plan.Services = append(plan.Services, s)
			}
		}
	}
	if p.Scope != "service" {
		for _, name := range p.ServerRoles {
			if _, ok := srv.Role(name); !ok {
				return nil, errf("Server %s has no server role %s.", srv.Name, name)
			}
		}
		for _, r := range srv.Roles {
			if len(p.ServerRoles) == 0 || has(p.ServerRoles, r.Name) {
				plan.Roles = append(plan.Roles, r)
				plan.Steps = append(plan.Steps, Step{Name: r.Role, Kind: KindServerRole, Role: r.Role, Base: r.Role, ServerRole: r.Name})
			}
		}
	}
	// Picked instances narrow each layout to the ones it has; a layout with none of them keeps all.
	instanced := map[string]bool{}
	for _, s := range plan.Services {
		for _, i := range inv.Layout(s.Layout).Instances {
			instanced[i] = true
		}
	}
	for _, i := range p.Instances {
		if !instanced[i] {
			return nil, errf("Unknown instance for the picked services: %s.", i)
		}
	}
	for _, s := range plan.Services {
		l := inv.Layout(s.Layout)
		var picked []string
		for _, i := range l.Instances {
			if has(p.Instances, i) {
				picked = append(picked, i)
			}
		}
		for _, d := range inv.Databases(s) {
			if len(picked) > 0 && !has(picked, d.Instance) {
				continue
			}
			if !roleRE.MatchString(d.DB) {
				return nil, errf("Role name is invalid or longer than 63 characters: %s.", d.DB)
			}
			name := s.Role
			if d.Instance != "" {
				name += "@" + d.Instance
			}
			plan.Steps = append(plan.Steps, Step{Name: name, Kind: KindService, Role: d.DB, Base: s.Role, Instance: d.Instance})
		}
	}
	if len(plan.Steps) == 0 {
		return nil, errf("Nothing to do.")
	}
	rotatable := map[string]bool{}
	for _, st := range plan.Steps {
		rotatable[st.Role], rotatable[st.Base] = true, true
	}
	var rotate []string
	for _, r := range p.Rotate {
		if r = strings.TrimSpace(r); r == "" {
			continue
		}
		if !roleRE.MatchString(r) {
			return nil, errf("Invalid role name: %s.", r)
		}
		if !rotatable[r] {
			return nil, errf("Rotate %s: it must be one of the roles in the selection.", r)
		}
		if !has(rotate, r) {
			rotate = append(rotate, r)
		}
	}
	p.Rotate = rotate
	for _, l := range []*[]string{&p.Services, &p.Instances, &p.ServerRoles, &p.Rotate} {
		if *l == nil {
			*l = []string{}
		}
	}
	plan.Params = p
	return plan, nil
}

// ServerVault is where the admin password and the server roles' passwords are.
func (pl *Plan) ServerVault() string { return pl.Server.ServerVault(pl.Env) }

// SavedKey is the name the admin password is saved under on this computer.
func (pl *Plan) SavedKey() string {
	return saved.Key(pl.Env.Name, pl.Params.AdminUser, pl.Server.AdminHost, pl.Server.AdminPort)
}

// SavedEntry describes the admin password to save (no password in it).
func (pl *Plan) SavedEntry() saved.Entry {
	return saved.Entry{Env: pl.Env.Name, User: pl.Params.AdminUser, Host: pl.Server.AdminHost, Port: pl.Server.AdminPort}
}

// Rotates reports whether st gets a new password: its own role or, for an instance, its service role.
func (pl *Plan) Rotates(st Step) bool {
	return has(pl.Params.Rotate, st.Role) || has(pl.Params.Rotate, st.Base)
}

func (pl *Plan) service(role string) Service {
	for _, s := range pl.Services {
		if s.Role == role {
			return s
		}
	}
	return Service{Role: role, Name: role, KVScope: role, Layout: shared.SingleName}
}

func (pl *Plan) role(name string) ServerRole {
	r, _ := pl.Server.Role(name)
	return r
}

// covering lists the server roles on the run's server with privileges in a service's databases.
func (pl *Plan) covering(serviceRole string) []ServerRole {
	var out []ServerRole
	for _, r := range pl.Server.Roles {
		if r.Covers(serviceRole) {
			out = append(out, r)
		}
	}
	return out
}

// Summary is a one-line description of the selection, like a command line (no secrets).
func (pl *Plan) Summary() string {
	p := pl.Params
	parts := []string{"pgp", "--product", p.Product, "--env", p.Env}
	if p.Server != shared.DefaultServer {
		parts = append(parts, "--server", p.Server)
	}
	parts = append(parts, "--scope", p.Scope)
	if len(p.Services) > 0 {
		parts = append(parts, "--service", strings.Join(p.Services, ","))
	}
	if len(p.Instances) > 0 {
		parts = append(parts, "--instance", strings.Join(p.Instances, ","))
	}
	if len(p.ServerRoles) > 0 {
		parts = append(parts, "--server-role", strings.Join(p.ServerRoles, ","))
	}
	if len(p.Rotate) > 0 {
		parts = append(parts, "--rotate-role", strings.Join(p.Rotate, ","))
	}
	parts = append(parts, "--admin-user", p.AdminUser, "--admin-password", p.AdminMode)
	if p.Remember {
		parts = append(parts, "--remember")
	}
	if p.AdminSecret != "" {
		parts = append(parts, "--admin-secret", p.AdminSecret)
	}
	return strings.Join(parts, " ")
}

// Text is the plan shown before a run; it touches neither the database nor Key Vault.
func (pl *Plan) Text(inv *Inventory) string {
	e, s, p := pl.Env, pl.Server, pl.Params
	var b strings.Builder
	line := func(label, format string, a ...any) {
		fmt.Fprintf(&b, "%-22s %s\n", label+":", fmt.Sprintf(format, a...))
	}
	line("Product", "%s", pl.Product.Name)
	line("Environment", "%s%s", e.Name, map[bool]string{true: "  (PRODUCTION)"}[e.Prod])
	line("Server", "%s%s", s.Name, map[bool]string{true: "  (" + p.Server + ")"}[p.Server != shared.DefaultServer])
	if inv.KeyVault {
		line("Key Vault", "%s (connection strings)", e.Vault)
		if len(pl.Roles) > 0 || p.AdminMode == ModeVault {
			line("Server vault", "%s (admin and server role passwords)", pl.ServerVault())
		}
	} else {
		line("Key Vault", "off: new connection strings are shown once in the UI, never stored")
	}
	line("Admin (direct)", "%s:%d  user=%s  sslmode=%s", s.AdminHost, s.AdminPort, p.AdminUser, inv.SSLMode)
	line("App connection", "%s:%d", s.AppHost, s.AppPort)
	if s.MigrationHost != s.AdminHost || s.MigrationPort != s.AdminPort {
		line("Migration connection", "%s:%d", s.MigrationHost, s.MigrationPort)
	}
	for _, r := range pl.Roles {
		var what []string
		if len(r.ServerGrants) > 0 {
			what = append(what, "grants "+strings.Join(r.ServerGrants, ","))
		}
		if len(r.Attributes) > 0 {
			what = append(what, strings.ToUpper(strings.Join(r.Attributes, ",")))
		}
		if len(r.DBPrivileges) > 0 {
			what = append(what, strings.Join(r.DBPrivileges, ",")+" in "+strings.Join(r.Databases, ","))
		}
		line("Server role", "%s = %s  %s", r.Name, r.Role, strings.Join(what, "; "))
	}
	layouts := map[string]bool{}
	for _, sv := range pl.Services {
		if l := inv.Layout(sv.Layout); l.Name != shared.SingleName && !layouts[l.Name] {
			layouts[l.Name] = true
			line("Layout "+l.Name, "instances %s", strings.Join(l.Instances, " "))
		}
	}
	line("Scope", "%s", p.Scope)
	names := make([]string, len(pl.Steps))
	for i, st := range pl.Steps {
		names[i] = st.Name
	}
	line("Steps", "%s", strings.Join(names, " "))
	b.WriteString("Secrets (role/database -> name):\n")
	for _, st := range pl.Steps {
		for _, t := range pl.targets(inv, st) {
			fmt.Fprintf(&b, "  %s -> %s\n", st.Role, t.name)
		}
	}
	if len(p.Rotate) > 0 {
		line("Rotate passwords", "%s", strings.Join(p.Rotate, ", "))
	} else {
		line("Rotate passwords", "none; existing passwords are kept")
	}
	switch p.AdminMode {
	case ModeVault:
		line("Admin password", "Key Vault (%s in %s)", p.AdminSecret, pl.ServerVault())
	case ModeManual:
		if p.Remember {
			line("Admin password", "typed in; saved on this computer once it logs in")
		} else {
			line("Admin password", "typed in for this run only")
		}
	case ModeSaved:
		line("Admin password", "saved on this computer (%s)", pl.SavedKey())
	case ModeLocal:
		if s.AdminPasswordEnv != "" {
			line("Admin password", "$%s", s.AdminPasswordEnv)
		} else {
			line("Admin password", "PGPASSWORD or ~/.pgpass")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// target is one secret a step writes and the connection string (or password) that goes in it.
type target struct {
	name  string
	vault string
	value func(pw string) string
}

func (pl *Plan) targets(inv *Inventory, st Step) []target {
	e, s := pl.Env, pl.Server
	if st.Kind == KindServerRole {
		r := pl.role(st.ServerRole)
		return []target{{r.SecretName, pl.ServerVault(), func(pw string) string { return pw }}}
	}
	sv := pl.service(st.Base)
	var out []target
	for _, t := range layoutTargets(inv.Layout(sv.Layout), sv, st.Instance) {
		host, port := s.AppHost, s.AppPort
		if t.secret.HostOr() == "migration" {
			host, port = s.MigrationHost, s.MigrationPort
		}
		format, role, pool := t.secret.FormatOr(), st.Role, inv.PoolSize
		out = append(out, target{connName(pl.Product.Name, e.Name, t.scope, t.key), e.Vault, func(pw string) string {
			if format == "npgsql-pool" {
				return CellConn(host, port, role, pw, pool)
			}
			return ConnString(host, port, role, pw)
		}})
	}
	return out
}

func csQuote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// ConnString is the npgsql format: an Npgsql connection string with full certificate checks.
func ConnString(host string, port int, role, pw string) string {
	return fmt.Sprintf("Server=%s;Database=%s;Port=%d;User Id=%s;Password=%s;Ssl Mode=VerifyFull;",
		csQuote(host), csQuote(role), port, csQuote(role), csQuote(pw))
}

// CellConn is the npgsql-pool format: SSL required and a Maximum Pool Size.
func CellConn(host string, port int, role, pw string, pool int) string {
	return fmt.Sprintf("Host=%s;Port=%d;Database=%s;Username=%s;Password=%s;SSL Mode=Require;Maximum Pool Size=%d",
		host, port, role, role, pw, pool)
}

// ConnPassword reads Password from an Npgsql connection string (quoted or not).
func ConnPassword(cs string) (string, bool) {
	s := ";" + cs
	i := strings.Index(s, ";Password=")
	if i < 0 {
		i = strings.Index(s, ";password=")
	}
	if i < 0 {
		return "", false
	}
	rest := s[i+len(";Password="):]
	if rest == "" || (rest[0] != '"' && rest[0] != '\'') {
		if j := strings.IndexByte(rest, ';'); j >= 0 {
			rest = rest[:j]
		}
		return rest, true
	}
	q := rest[0]
	rest = rest[1:]
	var out strings.Builder
	for i := 0; i < len(rest); i++ {
		if rest[i] == q {
			if i+1 < len(rest) && rest[i+1] == q {
				out.WriteByte(q)
				i++
				continue
			}
			return out.String(), true
		}
		out.WriteByte(rest[i])
	}
	return "", false
}
