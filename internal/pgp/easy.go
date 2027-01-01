package pgp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/pgp/saved"
)

// The Databases page: connect to a server, see its databases, create one, hand over the connection string.
// It works on what is on the server and needs no products, environments or services in the settings.

// OpenTime is how long a typed admin password stays in memory without use.
const OpenTime = 15 * time.Minute

// Easy is the state of the Databases page. Everything secret in it is in memory only.
type Easy struct {
	src  *Source
	jobs *Manager

	ops sync.Mutex // one change at a time

	mu    sync.Mutex
	open  map[string]*openServer // by openKey
	creds map[string]*newLogin   // by id
}

type openServer struct {
	pw    string
	timer *time.Timer
}

// newLogin is a login pgp has just made, kept so that it can be saved in Key Vault.
type newLogin struct {
	Login
	server string
	timer  *time.Timer
}

func newEasy(src *Source, jobs *Manager) *Easy {
	return &Easy{src: src, jobs: jobs, open: map[string]*openServer{}, creds: map[string]*newLogin{}}
}

// Drain waits for a running change (at most timeout).
func (e *Easy) Drain(timeout time.Duration) {
	done := make(chan struct{})
	go func() { e.ops.Lock(); close(done) }()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

// openKey is the address the password was typed for: a changed address never gets it.
func openKey(s Server) string { return fmt.Sprintf("%s@%s:%d", s.AdminUser, s.AdminHost, s.AdminPort) }

func (e *Easy) keep(s Server, pw string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	k := openKey(s)
	if old := e.open[k]; old != nil {
		old.timer.Stop()
	}
	o := &openServer{pw: pw}
	o.timer = time.AfterFunc(OpenTime, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.open[k] == o {
			delete(e.open, k)
		}
	})
	e.open[k] = o
}

func (e *Easy) opened(s Server) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.open[openKey(s)]
	if o == nil {
		return "", false
	}
	o.timer.Reset(OpenTime)
	return o.pw, true
}

func (e *Easy) close(s Server) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if o := e.open[openKey(s)]; o != nil {
		o.timer.Stop()
		delete(e.open, openKey(s))
	}
}

// ---- where the admin password comes from ------------------------------------

const (
	fromOpen   = "open"   // typed a moment ago
	fromSaved  = "saved"  // saved on this computer
	fromLocked = "locked" // saved, in the encrypted file that needs the master password
	fromEnv    = "env"    // the server's admin_password_env
	fromVault  = "vault"  // the server's admin_secret in Key Vault
)

// savedEntry finds the admin password saved for a server, whichever environment it was saved for.
func (e *Easy) savedEntry(s Server) (entry saved.Entry, locked, ok bool) {
	if e.jobs.Saved == nil {
		return entry, false, false
	}
	st := e.jobs.Saved.Status()
	for _, x := range st.Entries {
		if x.User == s.AdminUser && x.Host == s.AdminHost && x.Port == s.AdminPort && (!ok || x.Env == s.Name) {
			entry, ok = x, true
		}
	}
	return entry, st.Locked, ok
}

// vaultOf is the vault of a server's admin password, "" when none is known.
func vaultOf(g guard, s Server) string {
	if !g.view.KeyVault || s.Vault != "" {
		return s.Vault
	}
	for _, p := range g.view.Products {
		for _, env := range p.Envs {
			if env.Vault != "" && (env.Postgres == s.Name || slices.Contains(slices.Collect(maps.Values(env.PostgresServers)), s.Name)) {
				return env.Vault
			}
		}
	}
	return ""
}

// source says where the admin password of s would come from, without reading it ("": it has to be typed).
func (e *Easy) source(g guard, s Server) string {
	if _, ok := e.opened(s); ok {
		return fromOpen
	}
	if _, locked, ok := e.savedEntry(s); ok && locked {
		return fromLocked
	} else if ok {
		return fromSaved
	}
	if s.AdminPasswordEnv != "" && os.Getenv(s.AdminPasswordEnv) != "" {
		return fromEnv
	}
	if g.view.KeyVault && e.jobs.Vault != nil && vaultOf(g, s) != "" {
		return fromVault
	}
	return ""
}

func (e *Easy) password(g guard, s Server) (string, error) {
	switch e.source(g, s) {
	case fromOpen:
		pw, _ := e.opened(s)
		return pw, nil
	case fromSaved:
		x, _, _ := e.savedEntry(s)
		pw, err := e.jobs.Saved.Get(x.Key)
		if err != nil {
			return "", server.Conflict("The saved password could not be read: %s", sentence(err))
		}
		return pw, nil
	case fromLocked:
		return "", server.Conflict("The saved passwords are locked: unlock them with the master password.")
	case fromEnv:
		return os.Getenv(s.AdminPasswordEnv), nil
	case fromVault:
		vault := vaultOf(g, s)
		pw, found, err := e.jobs.Vault.Get(vault, s.AdminSecret)
		if err != nil {
			return "", server.Errf(http.StatusBadGateway, "The admin password could not be read from Key Vault: %s", vaultMsg(err))
		}
		if !found || pw == "" {
			return "", server.NotFound("Key Vault %s has no admin password for this server (%s). Type it instead.", vault, s.AdminSecret)
		}
		return pw, nil
	}
	return "", server.Conflict("Type the admin password of %s first.", s.Name)
}

// say marks a text for the page that is not an error (see web/i18n_test.go).
func say(format string, a ...any) string { return fmt.Sprintf(format, a...) }

// ---- state ---------------------------------------------------------------------

func (e *Easy) find(g guard, name string) (Server, error) {
	s, ok := g.view.Servers.Find(name)
	if !ok {
		return Server{}, server.NotFound("There is no server called %s in the settings.", name)
	}
	return resolveServer(s, nil), nil
}

func (e *Easy) state() map[string]any {
	g := e.src.guard()
	list := []map[string]any{}
	for _, raw := range g.view.Servers {
		s := resolveServer(raw, nil)
		envs, prod := g.usedBy(s.Name)
		mark := g.mark(s.Name)
		list = append(list, map[string]any{"name": s.Name, "host": s.AdminHost, "port": s.AdminPort, "user": s.AdminUser,
			"app_host": s.AppHost, "app_port": s.AppPort, "pooler": s.AppHost != s.AdminHost || s.AppPort != s.AdminPort,
			"mark": mark, "prod": mark != markTest, "envs": append([]string{}, envs...), "prod_envs": append([]string{}, prod...),
			"password": e.source(g, s)})
	}
	out := map[string]any{"file": e.src.File(), "error": nil, "servers": list, "protected": g.protected(), "service_list": g.serviceList()}
	if g.err != nil {
		out["error"] = g.err.Error()
	}
	return out
}

// ---- connecting ----------------------------------------------------------------

func (e *Easy) info(g guard, s Server, pw, db string) ConnInfo {
	return ConnInfo{Host: s.AdminHost, Port: s.AdminPort, User: s.AdminUser, Password: pw, Database: db, SSLMode: or(g.view.SSLMode, defaultSSLMode)}
}

// dial connects as the admin and checks the version and the rights.
func (e *Easy) dial(ctx context.Context, g guard, s Server, pw string) (Admin, string, error) {
	info := e.info(g, s, pw, "postgres")
	admin, err := e.jobs.Dialer.Admin(ctx, info)
	if err != nil {
		return nil, "", explain(err, info)
	}
	version, _ := admin.Setting(ctx, "server_version")
	version, _, _ = strings.Cut(version, " ") // "16.4 (Ubuntu …)"
	num, _ := admin.Setting(ctx, "server_version_num")
	if n, err := strconv.Atoi(num); err == nil && n < MinServerVersion {
		admin.Close()
		return nil, "", invalid("This server runs PostgreSQL %s. pgp needs PostgreSQL 16 or newer.", version)
	}
	if err := admin.Preflight(ctx); err != nil {
		admin.Close()
		if errors.Is(err, ErrNoRights) {
			return nil, "", invalid("%s can sign in but may not create databases and users. Use the server's admin user, or give it CREATEDB and CREATEROLE.", s.AdminUser)
		}
		return nil, "", explain(err, info)
	}
	return admin, version, nil
}

// session connects with the password pgp has for the server.
func (e *Easy) session(ctx context.Context, g guard, s Server) (Admin, string, error) {
	from := e.source(g, s)
	pw, err := e.password(g, s)
	if err != nil {
		return nil, "", err
	}
	admin, version, err := e.dial(ctx, g, s, pw)
	if err != nil {
		if server.StatusOf(err, 0) == http.StatusUnprocessableEntity { // refused, not just unreachable: ask again
			e.close(s)
		}
		return nil, "", err
	}
	if from == fromVault { // the others are read again at once
		e.keep(s, pw)
	}
	return admin, version, nil
}

// Why a user's password cannot be renewed here.
const (
	noLogin   = "nologin"
	adminUser = "admin"
)

func renewable(d DatabaseInfo) string {
	switch {
	case d.Admin:
		return adminUser
	case !d.Login:
		return noLogin
	}
	return ""
}

func (e *Easy) databases(ctx context.Context, g guard, s Server, admin Admin, version string) (any, error) {
	list, err := admin.Databases(ctx)
	if err != nil {
		return nil, explain(err, e.info(g, s, "", "postgres"))
	}
	services := map[string]string{}
	for _, d := range g.view.Config().Databases(s.Name) {
		services[d.DB] = d.Product + "/" + d.Env
	}
	rows := []map[string]any{}
	for _, d := range list {
		var also []string
		for _, x := range list {
			if x.Owner == d.Owner && x.Name != d.Name {
				also = append(also, x.Name)
			}
		}
		rows = append(rows, map[string]any{"name": d.Name, "user": d.Owner, "fixed": renewable(d), "also": append([]string{}, also...), "service": services[d.Name]})
	}
	return map[string]any{"server": s.Name, "version": version, "databases": rows}, nil
}

var notNameRE = regexp.MustCompile(`[^a-z0-9]+`)

// address reads "host", "host:port" or a pasted postgres:// address; only its host and port are used.
func address(text string) (string, int, error) {
	text = strings.TrimSpace(text)
	if strings.Contains(text, "://") {
		u, err := url.Parse(text)
		if err != nil || u.Host == "" {
			return "", 0, invalid("This address could not be read. Write it as host or host:port.")
		}
		text = u.Host
	}
	host, port := text, defaultAdminPort
	if h, p, err := net.SplitHostPort(text); err == nil {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return "", 0, invalid("%q is not a port. It is a number from 1 to 65535.", p)
		}
		host, port = h, n
	}
	if !shared.HostRE.MatchString(host) {
		return "", 0, invalid("%q is not an address. Write the server's host name, like pg-test.example.com or pg-test.example.com:5432.", text)
	}
	return strings.ToLower(host), port, nil
}

// serverName is the first part of the host, made unique.
func serverName(host string, taken shared.Servers) string {
	first, _, _ := strings.Cut(host, ".")
	if net.ParseIP(host) != nil {
		first = "pg-" + host
	}
	base := strings.Trim(notNameRE.ReplaceAllString(strings.ToLower(first), "-"), "-")
	if base == "" || base[0] < 'a' || base[0] > 'z' {
		base = "pg-" + base
	}
	base = strings.TrimRight(base[:min(len(base), 36)], "-")
	name := base
	for i := 2; ; i++ {
		if _, ok := taken.Find(name); !ok {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}

type connectBody struct {
	Address    string `json:"address"`
	User       string `json:"user"`
	Password   string `json:"password"`
	Prod       *bool  `json:"prod"`
	Remember   bool   `json:"remember"`
	AppAddress string `json:"app_address"`
}

func opTime() (context.Context, context.CancelFunc) {
	// Not the request's: closing the page must not stop a change half way.
	return context.WithTimeout(context.Background(), stepTime)
}

// connect adds a server after it has let the admin in.
func (e *Easy) connect(b connectBody) (any, error) {
	g := e.src.guard()
	if g.err != nil {
		return nil, server.Conflict("%s cannot be read, so nothing was saved. Fix the file first.", e.src.File())
	}
	host, port, err := address(b.Address)
	if err != nil {
		return nil, err
	}
	b.User = strings.TrimSpace(b.User)
	if !shared.UserRE.MatchString(b.User) {
		return nil, invalid("Write the admin user's name.")
	}
	if b.Password == "" {
		return nil, invalid("Type the admin password.")
	}
	raw := shared.Server{AdminHost: host, AdminUser: b.User, AppHost: host, AppPort: port, Prod: b.Prod}
	if port != defaultAdminPort {
		raw.AdminPort = port
	}
	if strings.TrimSpace(b.AppAddress) != "" {
		if raw.AppHost, raw.AppPort, err = address(b.AppAddress); err != nil {
			return nil, err
		}
	}
	for _, x := range g.view.Servers {
		if s := resolveServer(x, nil); strings.EqualFold(s.AdminHost, host) && s.AdminPort == port {
			return nil, server.Conflict("This server is already in the list as %s. Pick it there.", s.Name)
		}
	}
	raw.Name = serverName(host, g.view.Servers)
	s := resolveServer(raw, nil)
	ctx, cancel := opTime()
	defer cancel()
	admin, version, err := e.dial(ctx, g, s, b.Password)
	if err != nil {
		return nil, err
	}
	defer admin.Close()
	if err := e.src.Change(func(p *shared.PGP) { p.Servers = append(p.Servers, raw) }); err != nil {
		return nil, err
	}
	return e.entered(ctx, s, admin, version, b.Password, b.Remember)
}

// reopen connects to a server of the list with a typed password.
func (e *Easy) reopen(name string, b connectBody) (any, error) {
	g := e.src.guard()
	s, err := e.find(g, name)
	if err != nil {
		return nil, err
	}
	if b.Password == "" {
		return nil, invalid("Type the admin password.")
	}
	ctx, cancel := opTime()
	defer cancel()
	admin, version, err := e.dial(ctx, g, s, b.Password)
	if err != nil {
		return nil, err
	}
	defer admin.Close()
	return e.entered(ctx, s, admin, version, b.Password, b.Remember)
}

func (e *Easy) entered(ctx context.Context, s Server, admin Admin, version, pw string, remember bool) (any, error) {
	e.keep(s, pw)
	notSaved := ""
	if remember {
		err := errors.New("saved passwords are not available")
		if e.jobs.Saved != nil {
			entry := saved.Entry{Env: s.Name, User: s.AdminUser, Host: s.AdminHost, Port: s.AdminPort}
			if old, _, ok := e.savedEntry(s); ok {
				entry.Env = old.Env // replace it, do not keep an old password next to the new one
			}
			err = e.jobs.Saved.Put(entry, pw)
		}
		if err != nil {
			notSaved = sentence(err)
		}
	}
	dbs, err := e.databases(ctx, e.src.guard(), s, admin, version)
	if err != nil {
		return nil, err
	}
	return map[string]any{"state": e.state(), "list": dbs, "not_saved": notSaved}, nil
}

// ---- changes on a server ---------------------------------------------------------

// change opens a server for a change that the request confirms, one change at a time.
func (e *Easy) change(r *http.Request, name, word string, f func(ctx context.Context, g guard, s Server, admin Admin) (any, error)) (any, error) {
	e.ops.Lock()
	defer e.ops.Unlock()
	g := e.src.guard()
	s, err := e.find(g, name)
	if err != nil {
		return nil, err
	}
	if err := g.confirmed(r, name, word); err != nil {
		return nil, err
	}
	if e.jobs.Running() != nil {
		return nil, server.Conflict("A run of the service list is in progress; wait for it or stop it.")
	}
	ctx, cancel := opTime()
	defer cancel()
	admin, _, err := e.session(ctx, g, s)
	if err != nil {
		return nil, err
	}
	defer admin.Close()
	return f(ctx, g, s, admin)
}

func checkName(name string) error {
	if !roleRE.MatchString(name) {
		return invalid("Use lowercase letters, digits and _ for the name, starting with a letter (at most 63).")
	}
	if strings.HasPrefix(name, "pg_") || name == "public" || name == "none" {
		return invalid("PostgreSQL keeps the name %s for itself. Choose another one.", name)
	}
	return nil
}

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// create makes a new database and a user of the same name. It stops when either exists, and changes nothing
// that was there before.
func (e *Easy) create(r *http.Request, on, name string) (any, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	return e.change(r, on, "", func(ctx context.Context, g guard, s Server, admin Admin) (any, error) {
		info := e.info(g, s, "", "postgres")
		db, err := admin.DatabaseExists(ctx, name)
		if err != nil {
			return nil, explain(err, info)
		}
		user, err := admin.RoleExists(ctx, name)
		if err != nil {
			return nil, explain(err, info)
		}
		dbTaken := server.Conflict("There is already a database called %s. Nothing was changed; choose another name.", name)
		userTaken := server.Conflict("There is already a user called %s. Nothing was changed; choose another name.", name)
		switch {
		case db:
			return nil, dbTaken
		case user:
			return nil, userTaken
		}
		pw := NewPassword()
		if err := admin.CreateLogin(ctx, name, Verifier(pw)); err != nil {
			if pgCode(err) == "42710" { // made by someone else just now
				return nil, userTaken
			}
			return nil, explain(err, info)
		}
		warning := ""
		made, err := admin.CreateOwnDatabase(ctx, name)
		if err != nil && !made {
			if derr := admin.DropNewRole(ctx, name); derr != nil {
				return nil, server.Errf(http.StatusBadGateway, "The database was not created, but the new user %s is on the server and could not be removed. The server says: %s", name, lastCause(err))
			}
			if pgCode(err) == "42P04" {
				return nil, dbTaken
			}
			return nil, server.Errf(http.StatusBadGateway, "The database was not created, and the new user was removed again. The server says: %s", lastCause(err))
		}
		if err != nil {
			warning = say("The database and the user are there, but the last permissions could not be set. The server says: %s", lastCause(err))
		}
		return e.hand(ctx, g, s, Login{Database: name, User: name, Password: pw}, warning)
	})
}

// renew gives the user of a database a new password.
func (e *Easy) renew(r *http.Request, on, database, user string) (any, error) {
	return e.change(r, on, "RENEW", func(ctx context.Context, g guard, s Server, admin Admin) (any, error) {
		info := e.info(g, s, "", database)
		list, err := admin.Databases(ctx)
		if err != nil {
			return nil, explain(err, info)
		}
		i := slices.IndexFunc(list, func(d DatabaseInfo) bool { return d.Name == database })
		if i < 0 || list[i].Owner != user {
			return nil, server.Conflict("%s no longer belongs to %s. Look at the list again.", database, user)
		}
		switch renewable(list[i]) {
		case adminUser:
			return nil, invalid("%s is an administrator of the server. pgp does not change its password.", user)
		case noLogin:
			return nil, invalid("%s cannot sign in, so it has no password to renew.", user)
		}
		pw := NewPassword()
		if err := admin.SetPassword(ctx, user, Verifier(pw)); err != nil {
			return nil, explain(err, info)
		}
		return e.hand(ctx, g, s, Login{Database: database, User: user, Password: pw}, "")
	})
}

// hand checks that the new login works and gives it to the page. A problem here is a warning: the password is
// already set, so it must not get lost.
func (e *Easy) hand(ctx context.Context, g guard, s Server, l Login, warning string) (any, error) {
	info := e.info(g, s, l.Password, l.Database)
	info.User = l.User
	if err := e.jobs.Dialer.Login(ctx, info); err != nil && warning == "" {
		warning = say("The password is set, but signing in with it did not work: %s", explain(err, info).Error())
	}
	l.Host, l.Port, l.SSLMode = s.AppHost, s.AppPort, info.SSLMode
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	id := hex.EncodeToString(b)
	n := &newLogin{Login: l, server: s.Name}
	e.mu.Lock()
	n.timer = time.AfterFunc(CredentialTTL, func() { e.forget(id) })
	e.creds[id] = n
	e.mu.Unlock()
	return map[string]any{"id": id, "server": s.Name, "warning": warning,
		"host": l.Host, "port": l.Port, "database": l.Database, "user": l.User, "password": l.Password,
		"formats": map[string]string{FormatURI: l.URI(), FormatNpgsql: l.Npgsql(), FormatJDBC: l.JDBC()}}, nil
}

func (e *Easy) forget(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if n := e.creds[id]; n != nil {
		n.timer.Stop()
		delete(e.creds, id)
	}
}

// try signs in as a database's user with a typed password. A refusal is an answer, not an error.
func (e *Easy) try(name, database, user, pw string) (any, error) {
	g := e.src.guard()
	s, err := e.find(g, name)
	if err != nil {
		return nil, err
	}
	if pw == "" || user == "" || database == "" {
		return nil, invalid("Type the password.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	info := e.info(g, s, pw, database)
	info.User = user
	out := map[string]any{"ok": true, "at": fmt.Sprintf("%s:%d", info.Host, info.Port), "error": ""}
	if err := e.jobs.Dialer.Login(ctx, info); err != nil {
		out["ok"], out["error"] = false, explain(err, info).Error()
	}
	return out, nil
}

// ---- Key Vault ---------------------------------------------------------------------

// vaults lists where a connection string can be saved, or says why that is not possible.
func (e *Easy) vaults() map[string]any {
	names, reason := []string{}, ""
	if e.jobs.Vault == nil || e.jobs.Vaults == nil {
		reason = say("Key Vault is not available here.")
	} else if list, err := e.jobs.Vaults.ListVaults(); err != nil {
		reason = err.Error()
	} else {
		names = append(names, list...)
		for _, p := range e.src.View().Products {
			for _, env := range p.Envs {
				if env.Vault != "" && !slices.Contains(names, env.Vault) {
					names = append(names, env.Vault)
				}
			}
		}
		if len(names) == 0 {
			reason = say("Your Azure account has no Key Vault in the selected subscription.")
		}
	}
	return map[string]any{"vaults": names, "reason": reason}
}

var secretNameRE = regexp.MustCompile(`^[0-9A-Za-z-]{1,127}$`)

// store writes a login pgp has just made to Key Vault. An existing secret is only replaced when the request
// says so.
func (e *Easy) store(r *http.Request, id, vault, name, format string) (any, error) {
	e.mu.Lock()
	n := e.creds[id]
	e.mu.Unlock()
	if n == nil {
		return nil, server.NotFound("pgp no longer has this password. Renew it to get a new one.")
	}
	if e.jobs.Vault == nil {
		return nil, server.Errf(http.StatusNotImplemented, "Key Vault is not available here.")
	}
	if !shared.VaultRE.MatchString(vault) {
		return nil, invalid("Choose a Key Vault.")
	}
	if !secretNameRE.MatchString(name) {
		return nil, invalid("A secret's name has letters, digits and dashes only.")
	}
	value, ok := n.Format(format)
	if !ok {
		return nil, invalid("Choose a format.")
	}
	e.ops.Lock()
	defer e.ops.Unlock()
	old, found, err := e.jobs.Vault.Get(vault, name)
	if err != nil {
		return nil, server.Errf(http.StatusBadGateway, "Key Vault could not be read, so nothing was saved: %s", vaultMsg(err))
	}
	if found && old != value {
		if r.Header.Get(ConfirmHeader) == "" {
			return map[string]any{"saved": false, "exists": true}, nil
		}
		if err := e.src.guard().confirmed(r, n.server, "REPLACE"); err != nil {
			return nil, err
		}
	}
	if _, err := e.jobs.Vault.Set(vault, name, value); err != nil {
		return nil, server.Errf(http.StatusBadGateway, "Key Vault did not save it: %s", vaultMsg(err))
	}
	e.jobs.Vault.Forget(vault)
	return map[string]any{"saved": true, "exists": found}, nil
}
