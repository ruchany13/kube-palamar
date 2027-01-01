package demo

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ruchany13/kube-palamar/internal/core/keyvault"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/pgp"
	"github.com/ruchany13/kube-palamar/internal/pgp/saved"
)

// demoPassword lets everyone in until pgp sets another one.
const demoPassword = "demo"

// postgres is pgp's Dialer in memory: servers that exist only in postgres.yaml.
type postgres struct {
	mu      sync.Mutex
	servers map[string]*pgServer
	delay   time.Duration
}

type pgServer struct {
	version string
	noTLS   bool
	users   map[string]*pgUser
	dbs     map[string]string // database -> owner
}

type pgUser struct {
	admin, noLogin bool
	password       string // or a SCRAM verifier pgp has set
}

var _ pgp.Dialer = (*postgres)(nil)

func loadPostgres(path string, delay time.Duration) (*postgres, error) {
	var f struct {
		Servers map[string]struct {
			Version   string   `yaml:"version"`
			NoTLS     bool     `yaml:"no_tls"`
			Admins    []string `yaml:"admins"`
			Users     []string `yaml:"users"`
			NoLogin   []string `yaml:"no_login"`
			Databases []struct {
				Name  string `yaml:"name"`
				Owner string `yaml:"owner"`
			} `yaml:"databases"`
		} `yaml:"servers"`
	}
	if err := load(path, &f); err != nil {
		return nil, err
	}
	p := &postgres{servers: map[string]*pgServer{}, delay: delay}
	for host, sf := range f.Servers {
		s := &pgServer{version: sf.Version, noTLS: sf.NoTLS, users: map[string]*pgUser{}, dbs: map[string]string{"postgres": "postgres"}}
		for _, u := range sf.Users {
			s.users[u] = &pgUser{password: demoPassword}
		}
		for _, d := range sf.Databases {
			s.dbs[d.Name] = d.Owner
			s.users[d.Owner] = &pgUser{password: demoPassword}
		}
		for _, u := range sf.Admins {
			s.users[u] = &pgUser{password: demoPassword, admin: true}
		}
		for _, u := range sf.NoLogin {
			s.users[u] = &pgUser{noLogin: true}
		}
		p.servers[host] = s
	}
	return p, nil
}

// tool is pgp on these servers. Passwords to remember go to an encrypted file in the demo's folder, never to this
// computer's keychain.
func (p *postgres) tool(dir string, store *shared.Store, vaults *azure, hosts []string) (http.Handler, error) {
	jobs := pgp.NewManager(p, pgpVaults{vaults}, filepath.Join(dir, "pgp", "jobs"))
	jobs.Vaults = pgpVaults{vaults}
	st, err := saved.New(saved.Options{Mode: saved.KindFile, Dir: filepath.Join(dir, "pgp")})
	if err != nil {
		return nil, err
	}
	jobs.Saved = st
	return pgp.NewServer(pgp.NewSource(filepath.Join(dir, "pgp.yaml"), store), jobs, hosts), nil
}

func pgError(code, format string, a ...any) error {
	return &pgconn.PgError{Severity: "ERROR", Code: code, Message: fmt.Sprintf(format, a...)}
}

// login returns the server when c may sign in; mu must be held.
func (p *postgres) login(c pgp.ConnInfo) (*pgServer, error) {
	s := p.servers[c.Host]
	if s == nil {
		return nil, &net.DNSError{Err: "no such host", Name: c.Host, IsNotFound: true}
	}
	if s.noTLS && c.SSLMode != "disable" {
		return nil, errors.New("server refused TLS connection")
	}
	u := s.users[c.User]
	if u == nil || u.noLogin || !pgp.PasswordMatches(u.password, c.Password) {
		return nil, pgError("28P01", "password authentication failed for user %q", c.User)
	}
	owner, ok := s.dbs[c.Database]
	if !ok {
		return nil, pgError("3D000", "database %q does not exist", c.Database)
	}
	if c.Database != "postgres" && owner != c.User && !u.admin {
		return nil, pgError("42501", "permission denied for database %q", c.Database)
	}
	return s, nil
}

func (p *postgres) Login(_ context.Context, c pgp.ConnInfo) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err := p.login(c)
	return err
}

func (p *postgres) Admin(_ context.Context, c pgp.ConnInfo) (pgp.Admin, error) {
	time.Sleep(p.delay)
	p.mu.Lock()
	defer p.mu.Unlock()
	s, err := p.login(c)
	if err != nil {
		return nil, err
	}
	return &pgAdmin{p: p, s: s, user: c.User}, nil
}

type pgAdmin struct {
	p    *postgres
	s    *pgServer
	user string
}

func (a *pgAdmin) Close() {}

func (a *pgAdmin) lock() func() { a.p.mu.Lock(); return a.p.mu.Unlock }

func (a *pgAdmin) Preflight(context.Context) error {
	defer a.lock()()
	if !a.s.users[a.user].admin {
		return pgp.ErrNoRights
	}
	return nil
}

func (a *pgAdmin) RoleExists(_ context.Context, role string) (bool, error) {
	defer a.lock()()
	return a.s.users[role] != nil, nil
}

func (a *pgAdmin) DatabaseExists(_ context.Context, db string) (bool, error) {
	defer a.lock()()
	_, ok := a.s.dbs[db]
	return ok, nil
}

func (a *pgAdmin) Setting(_ context.Context, name string) (string, error) {
	switch name {
	case "server_version":
		return a.s.version, nil
	case "server_version_num":
		major, minor, _ := strings.Cut(a.s.version, ".")
		x, _ := strconv.Atoi(major)
		y, _ := strconv.Atoi(minor)
		return strconv.Itoa(x*10000 + y), nil
	case "wal_level":
		return "replica", nil
	}
	return "", pgError("42704", "unrecognized configuration parameter %q", name)
}

func (a *pgAdmin) Databases(context.Context) ([]pgp.DatabaseInfo, error) {
	defer a.lock()()
	var out []pgp.DatabaseInfo
	for _, name := range slices.Sorted(maps.Keys(a.s.dbs)) {
		if name == "postgres" {
			continue
		}
		u := a.s.users[a.s.dbs[name]]
		out = append(out, pgp.DatabaseInfo{Name: name, Owner: a.s.dbs[name], Login: !u.noLogin, Admin: u.admin})
	}
	return out, nil
}

func (a *pgAdmin) CreateLogin(_ context.Context, role, verifier string) error {
	defer a.lock()()
	if a.s.users[role] != nil {
		return pgError("42710", "role %q already exists", role)
	}
	a.s.users[role] = &pgUser{password: verifier}
	return nil
}

func (a *pgAdmin) CreateOwnDatabase(_ context.Context, role string) (bool, error) {
	time.Sleep(a.p.delay)
	defer a.lock()()
	if _, ok := a.s.dbs[role]; ok {
		return false, pgError("42P04", "database %q already exists", role)
	}
	a.s.dbs[role] = role
	return true, nil
}

func (a *pgAdmin) DropNewRole(_ context.Context, role string) error {
	defer a.lock()()
	delete(a.s.users, role)
	return nil
}

func (a *pgAdmin) SetPassword(_ context.Context, role, verifier string) error {
	defer a.lock()()
	a.s.users[role].password = verifier
	return nil
}

// ---- what the service list uses ------------------------------------------------

func (a *pgAdmin) ensure(role, verifier string) {
	if a.s.users[role] == nil {
		a.s.users[role] = &pgUser{}
	}
	if verifier != "" {
		a.s.users[role].password = verifier
	}
}

func (a *pgAdmin) EnsureServerRole(_ context.Context, r shared.ServerRole, verifier string) error {
	defer a.lock()()
	a.ensure(r.Role, verifier)
	return nil
}

func (a *pgAdmin) EnsureService(_ context.Context, role, verifier string) error {
	time.Sleep(a.p.delay)
	defer a.lock()()
	a.ensure(role, verifier)
	if _, ok := a.s.dbs[role]; !ok {
		a.s.dbs[role] = role
	}
	return nil
}

func (a *pgAdmin) SetupServiceDB(context.Context, string) error            { return nil }
func (a *pgAdmin) GrantDB(context.Context, string, string, []string) error { return nil }

// pgpVaults is the demo's Key Vaults as pgp uses them, the same ones kvm shows.
type pgpVaults struct{ a *azure }

func (v pgpVaults) ListVaults() ([]string, error) {
	return slices.Sorted(maps.Keys(v.a.vaults)), nil
}

func (v pgpVaults) Names(vault string, refresh bool) (float64, map[string]bool, error) {
	at, items, err := v.a.ListSecrets(vault, refresh)
	out := map[string]bool{}
	for _, s := range items {
		out[s.Name] = s.Enabled == nil || *s.Enabled
	}
	return at, out, err
}

func (v pgpVaults) Get(vault, name string) (string, bool, error) {
	value, err := v.a.GetValue(vault, name, "")
	if errors.Is(err, keyvault.ErrNotFound) {
		return "", false, nil
	}
	return value, err == nil, err
}

func (v pgpVaults) Set(vault, name, value string) (bool, error) {
	if old, found, err := v.Get(vault, name); err != nil || (found && old == value) {
		return false, err
	}
	_, err := v.a.SetSecret(vault, name, value, nil, nil)
	return err == nil, err
}

func (pgpVaults) Forget(string) {}
