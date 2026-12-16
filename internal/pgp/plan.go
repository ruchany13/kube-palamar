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

var scopes = []string{"all", "infra", "service"}

// Params is what the Provision form sends. It never holds a password.
type Params struct {
	Env         string   `json:"env"`
	Scope       string   `json:"scope"`
	Services    []string `json:"services"`
	Cells       []string `json:"cells"`
	Rotate      []string `json:"rotate"`
	AdminUser   string   `json:"admin_user"`
	AdminMode   string   `json:"admin_mode"`
	AdminSecret string   `json:"admin_secret"`
	// Remember saves a typed (manual) admin password on this computer once it has logged in.
	Remember bool `json:"remember"`
}

// Step is one unit of work: otel_reader, <role> (one database) or <role>@<cell>.
type Step struct {
	Name string `json:"name"`
	Role string `json:"role"` // the PostgreSQL role (and database) the step creates
	Base string `json:"base"` // the service role (cell steps) or Role
	Cell string `json:"cell,omitempty"`
}

// Plan is a validated selection.
type Plan struct {
	Params   Params
	Env      Env
	Steps    []Step
	Services []Service
	Cells    []string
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

// Validate checks p against the inventory, fills in defaults and works out the steps.
func (p Params) Validate(inv *Inventory) (*Plan, error) {
	env, ok := inv.Env(p.Env)
	if !ok {
		return nil, errf("Unknown environment: %s.", p.Env)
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
	if p.Scope == "infra" && len(p.Cells) > 0 {
		return nil, errf("Cells are not used in the infra scope.")
	}
	for _, c := range p.Cells {
		if !inv.hasCell(c) {
			return nil, errf("Unknown cell: %s.", c)
		}
	}
	if p.AdminUser != "" && !shared.UserRE.MatchString(p.AdminUser) {
		return nil, errf("Invalid admin user name.")
	}
	if p.AdminUser == "" {
		p.AdminUser = env.AdminUser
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
			p.AdminSecret = env.AdminSecret
		}
		if !eso.NameRE.MatchString(p.AdminSecret) || !strings.Contains(p.AdminSecret, "--") {
			return nil, errf("The admin password secret must be a Key Vault secret name like <scope>--<key>.")
		}
	} else {
		p.AdminSecret = ""
	}

	plan := &Plan{Env: env}
	switch p.Scope {
	case "all":
		plan.Services = inv.Services
	case "service":
		seen := map[string]bool{}
		for _, name := range p.Services {
			s, ok := inv.Service(name)
			if !ok {
				return nil, errf("Not in the service list: %s.", name)
			}
			if !seen[s.Role] {
				seen[s.Role] = true
				plan.Services = append(plan.Services, s)
			}
		}
	}
	plan.Cells = inv.Cells
	if len(p.Cells) > 0 {
		plan.Cells = p.Cells
	}
	if p.Scope != "service" {
		plan.Steps = append(plan.Steps, Step{Name: otelRole, Role: otelRole, Base: otelRole})
	}
	hasCell := false
	for _, s := range plan.Services {
		if !s.Cells {
			plan.Steps = append(plan.Steps, Step{Name: s.Role, Role: s.Role, Base: s.Role})
			continue
		}
		for _, c := range plan.Cells {
			db := CellDB(s.Role, c)
			if !roleRE.MatchString(db) {
				return nil, errf("Cell role name is invalid or longer than 63 characters: %s.", db)
			}
			plan.Steps = append(plan.Steps, Step{Name: s.Role + "@" + c, Role: db, Base: s.Role, Cell: c})
			hasCell = true
		}
	}
	if len(p.Cells) > 0 && !hasCell {
		return nil, errf("Cells were picked but the selection has no cell service.")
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
	if p.Services == nil {
		p.Services = []string{}
	}
	if p.Cells == nil {
		p.Cells = []string{}
	}
	if p.Rotate == nil {
		p.Rotate = []string{}
	}
	plan.Params = p
	return plan, nil
}

// SavedKey is the name the admin password is saved under on this computer.
func (pl *Plan) SavedKey() string {
	e := pl.Env
	return saved.Key(e.Name, pl.Params.AdminUser, e.AdminHost, e.AdminPort)
}

// SavedEntry describes the admin password to save (no password in it).
func (pl *Plan) SavedEntry() saved.Entry {
	e := pl.Env
	return saved.Entry{Env: e.Name, User: pl.Params.AdminUser, Host: e.AdminHost, Port: e.AdminPort}
}

// Rotates reports whether st gets a new password: its own role or, for a cell step, its service role.
func (pl *Plan) Rotates(st Step) bool {
	return has(pl.Params.Rotate, st.Role) || has(pl.Params.Rotate, st.Base)
}

func (pl *Plan) hasCellStep() bool {
	for _, s := range pl.Steps {
		if s.Cell != "" {
			return true
		}
	}
	return false
}

func (pl *Plan) service(role string) Service {
	for _, s := range pl.Services {
		if s.Role == role {
			return s
		}
	}
	return Service{Role: role, KVScope: role}
}

// Summary is a one-line description of the selection, like a command line (no secrets).
func (pl *Plan) Summary() string {
	p := pl.Params
	parts := []string{"pgp", "--env", p.Env, "--scope", p.Scope}
	if len(p.Services) > 0 {
		parts = append(parts, "--service", strings.Join(p.Services, ","))
	}
	if len(p.Cells) > 0 {
		parts = append(parts, "--cell", strings.Join(p.Cells, ","))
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
	e, p := pl.Env, pl.Params
	var b strings.Builder
	line := func(label, format string, a ...any) {
		fmt.Fprintf(&b, "%-22s %s\n", label+":", fmt.Sprintf(format, a...))
	}
	line("Environment", "%s%s", e.Name, map[bool]string{true: "  (PRODUCTION)"}[e.Prod])
	if inv.KeyVault {
		line("Key Vault", "%s", e.Vault)
	} else {
		line("Key Vault", "off: new connection strings are shown once in the UI, never stored")
	}
	line("Admin (direct)", "%s:%d  user=%s  sslmode=%s", e.AdminHost, e.AdminPort, p.AdminUser, inv.SSLMode)
	line("App connection", "%s:%d  (Ssl Mode=VerifyFull)", e.AppHost, e.AppPort)
	if p.Scope != "service" {
		line("OTel password secret", "%s", OtelSecret(e))
	}
	if pl.hasCellStep() {
		line("Cell connection", "Cells -> %s:%d, CellMigrations -> %s:%d  (SSL Mode=Require, Maximum Pool Size=%d)",
			e.AppHost, e.AppPort, e.MigrationHost, e.MigrationPort, inv.PoolSize)
		line("Cells", "%s", strings.Join(pl.Cells, " "))
	}
	line("Scope", "%s", p.Scope)
	names := make([]string, len(pl.Steps))
	for i, s := range pl.Steps {
		names[i] = s.Name
	}
	line("Steps", "%s", strings.Join(names, " "))
	b.WriteString("Secrets (role/database -> name):\n")
	for _, s := range pl.Steps {
		for _, t := range pl.targets(inv, s) {
			fmt.Fprintf(&b, "  %s -> %s\n", s.Role, t.name)
		}
	}
	if len(p.Rotate) > 0 {
		line("Rotate passwords", "%s", strings.Join(p.Rotate, ", "))
	} else {
		line("Rotate passwords", "none; existing passwords are kept")
	}
	switch p.AdminMode {
	case ModeVault:
		line("Admin password", "Key Vault (%s)", p.AdminSecret)
	case ModeManual:
		if p.Remember {
			line("Admin password", "typed in; saved on this computer once it logs in")
		} else {
			line("Admin password", "typed in for this run only")
		}
	case ModeSaved:
		line("Admin password", "saved on this computer (%s)", pl.SavedKey())
	case ModeLocal:
		if e.AdminPasswordEnv != "" {
			line("Admin password", "$%s", e.AdminPasswordEnv)
		} else {
			line("Admin password", "PGPASSWORD or ~/.pgpass")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// target is one secret a step writes and the connection string (or password) that goes in it.
type target struct {
	name  string
	value func(pw string) string
}

func (pl *Plan) targets(inv *Inventory, st Step) []target {
	e := pl.Env
	if st.Name == otelRole {
		return []target{{OtelSecret(e), func(pw string) string { return pw }}}
	}
	s := pl.service(st.Base)
	if st.Cell == "" {
		return []target{{inv.connName(e.Name, s.KVScope, "DefaultConnection"),
			func(pw string) string { return ConnString(e.AppHost, e.AppPort, st.Role, pw) }}}
	}
	cell := func(host string, port int) func(string) string {
		return func(pw string) string { return CellConn(host, port, st.Role, pw, inv.PoolSize) }
	}
	out := []target{
		{inv.connName(e.Name, s.KVScope, "Cells--"+st.Cell), cell(e.AppHost, e.AppPort)},
		{inv.connName(e.Name, s.KVScope, "CellMigrations--"+st.Cell), cell(e.MigrationHost, e.MigrationPort)},
	}
	for _, x := range s.CellExtraScopes {
		out = append(out, target{inv.connName(e.Name, x, "Cells--"+st.Cell), cell(e.AppHost, e.AppPort)})
	}
	return out
}

func csQuote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// ConnString is the Npgsql DefaultConnection of a single-database service.
func ConnString(host string, port int, role, pw string) string {
	return fmt.Sprintf("Server=%s;Database=%s;Port=%d;User Id=%s;Password=%s;Ssl Mode=VerifyFull;",
		csQuote(host), csQuote(role), port, csQuote(role), csQuote(pw))
}

// CellConn is the Cells / CellMigrations connection string of a cell database.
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
