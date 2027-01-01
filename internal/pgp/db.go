package pgp

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// ConnInfo is one connection; Password "" lets the driver use PGPASSWORD or ~/.pgpass.
type ConnInfo struct {
	Host     string
	Port     int
	User     string
	Password string
	Database string
	SSLMode  string
}

// Dialer opens connections; tests use a fake.
type Dialer interface {
	// Admin connects as the admin user to the `postgres` database.
	Admin(ctx context.Context, c ConnInfo) (Admin, error)
	// Login checks that a role can log in to a database with a password.
	Login(ctx context.Context, c ConnInfo) error
}

// Admin is what provisioning does on a server. verifier "" keeps a role's password as it is.
type Admin interface {
	Preflight(ctx context.Context) error
	RoleExists(ctx context.Context, role string) (bool, error)
	DatabaseExists(ctx context.Context, db string) (bool, error)
	// Setting reads a server setting (e.g. wal_level).
	Setting(ctx context.Context, name string) (string, error)
	// EnsureServerRole creates or updates a server role: login, attributes, server grants, settings.
	EnsureServerRole(ctx context.Context, r shared.ServerRole, verifier string) error
	// EnsureService creates the role and its own database (owned by it, closed to PUBLIC).
	EnsureService(ctx context.Context, role, verifier string) error
	// SetupServiceDB runs inside the service database: public schema owner and grants.
	SetupServiceDB(ctx context.Context, role string) error
	// Databases lists the databases that are not the server's own, with their owners. It only reads.
	Databases(ctx context.Context) ([]DatabaseInfo, error)
	// CreateLogin makes a new role and fails when it exists; it never changes one.
	CreateLogin(ctx context.Context, role, verifier string) error
	// CreateOwnDatabase makes a new database of the role's name, owned by it and closed to PUBLIC, and fails
	// when the database exists.
	CreateOwnDatabase(ctx context.Context, role string) (created bool, err error)
	// DropNewRole removes a role CreateLogin has just made. PostgreSQL refuses it when the role owns anything.
	DropNewRole(ctx context.Context, role string) error
	// SetPassword changes a role's password and nothing else.
	SetPassword(ctx context.Context, role, verifier string) error
	// GrantDB gives grantee privileges (shared.DBPrivileges) in the database db, owned by the role db.
	GrantDB(ctx context.Context, db, grantee string, privileges []string) error
	Close()
}

// DatabaseInfo is a database on a server and the role that owns it.
type DatabaseInfo struct {
	Name  string
	Owner string
	Login bool // the owner can log in
	Admin bool // the owner is an administrator: a superuser, the user pgp connects as or one that makes roles
}

// MinServerVersion: GRANT ... WITH INHERIT TRUE, SET TRUE needs PostgreSQL 16.
const MinServerVersion = 160000

// NewPassword is 32 random bytes as hex (64 characters, safe in every connection string format).
func NewPassword() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// Verifier returns the SCRAM-SHA-256 verifier of password, so the password itself is never sent in SQL
// (and never lands in a server log). Non-ASCII passwords would need SASLprep; they are sent as is.
func Verifier(password string) string {
	for i := 0; i < len(password); i++ {
		if password[i] < 0x20 || password[i] > 0x7e {
			return password
		}
	}
	const iter = 4096
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		panic(err)
	}
	salted, err := pbkdf2.Key(sha256.New, password, salt, iter, 32)
	if err != nil {
		panic(err)
	}
	mac := func(key []byte, msg string) []byte {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(msg))
		return h.Sum(nil)
	}
	stored := sha256.Sum256(mac(salted, "Client Key"))
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", iter, b64(salt), b64(stored[:]), b64(mac(salted, "Server Key")))
}

// PasswordMatches reports whether pw is the password a verifier was made from, as a server does at sign-in. A
// password that was never turned into a verifier is compared as it is.
func PasswordMatches(verifier, pw string) bool {
	rest, ok := strings.CutPrefix(verifier, "SCRAM-SHA-256$")
	if !ok {
		return verifier != "" && verifier == pw
	}
	params, keys, _ := strings.Cut(rest, "$")
	iter, salt64, _ := strings.Cut(params, ":")
	stored64, _, _ := strings.Cut(keys, ":")
	n, err := strconv.Atoi(iter)
	if err != nil {
		return false
	}
	salt, err := base64.StdEncoding.DecodeString(salt64)
	if err != nil {
		return false
	}
	salted, err := pbkdf2.Key(sha256.New, pw, salt, n, 32)
	if err != nil {
		return false
	}
	h := hmac.New(sha256.New, salted)
	h.Write([]byte("Client Key"))
	stored := sha256.Sum256(h.Sum(nil))
	return hmac.Equal([]byte(base64.StdEncoding.EncodeToString(stored[:])), []byte(stored64))
}

func ident(s string) string { return pgx.Identifier{s}.Sanitize() }

// dsnValue quotes a value of a libpq connection string, where a backslash escapes.
func dsnValue(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// ErrNoRights: the admin user may not make databases and roles.
var ErrNoRights = errors.New("the admin user needs CREATEDB and CREATEROLE")

// PGX is the real Dialer.
type PGX struct{ ConnectTimeout time.Duration }

func (d PGX) config(c ConnInfo) (*pgx.ConnConfig, error) {
	parts := []string{
		"host=" + dsnValue(c.Host), fmt.Sprintf("port=%d", c.Port), "user=" + dsnValue(c.User),
		"dbname=" + dsnValue(c.Database), "sslmode=" + dsnValue(c.SSLMode), "application_name=pgp",
	}
	timeout := d.ConnectTimeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	parts = append(parts, fmt.Sprintf("connect_timeout=%d", int(timeout.Seconds())))
	if c.Password != "" {
		parts = append(parts, "password="+dsnValue(c.Password))
	}
	cfg, err := pgx.ParseConfig(strings.Join(parts, " "))
	if err != nil {
		// The connection string holds the password: report without it.
		return nil, errors.New("invalid connection settings")
	}
	return cfg, nil
}

func (d PGX) connect(ctx context.Context, c ConnInfo) (*pgx.Conn, error) {
	cfg, err := d.config(c)
	if err != nil {
		return nil, err
	}
	return pgx.ConnectConfig(ctx, cfg)
}

func (d PGX) Admin(ctx context.Context, c ConnInfo) (Admin, error) {
	conn, err := d.connect(ctx, c)
	if err != nil {
		return nil, err
	}
	return &pgxAdmin{d: d, info: c, conn: conn}, nil
}

func (d PGX) Login(ctx context.Context, c ConnInfo) error {
	conn, err := d.connect(ctx, c)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	var one int
	return conn.QueryRow(ctx, "SELECT 1").Scan(&one)
}

type pgxAdmin struct {
	d    PGX
	info ConnInfo
	conn *pgx.Conn
}

func (a *pgxAdmin) Close() { _ = a.conn.Close(context.Background()) }

func (a *pgxAdmin) exec(ctx context.Context, conn *pgx.Conn, stmts ...string) error {
	for _, s := range stmts {
		if _, err := conn.Exec(ctx, s); err != nil {
			// Statements with a password carry a verifier, never the password; still keep them out of messages.
			if strings.Contains(s, "PASSWORD") {
				return fmt.Errorf("%s ROLE: %w", strings.SplitN(s, " ", 2)[0], err)
			}
			return fmt.Errorf("%s: %w", strings.SplitN(s, " ", 3)[0]+" "+strings.SplitN(s, " ", 3)[1], err)
		}
	}
	return nil
}

func (a *pgxAdmin) Preflight(ctx context.Context) error {
	var version int
	if err := a.conn.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); err != nil {
		return err
	}
	if version < MinServerVersion {
		return fmt.Errorf("PostgreSQL 16 or newer is required (server: %d)", version)
	}
	var ok bool
	err := a.conn.QueryRow(ctx, "SELECT rolsuper OR (rolcreatedb AND rolcreaterole) FROM pg_roles WHERE rolname = current_user").Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNoRights
	}
	return nil
}

func (a *pgxAdmin) exists(ctx context.Context, q, name string) (bool, error) {
	var n int
	err := a.conn.QueryRow(ctx, q, name).Scan(&n)
	return n == 1, err
}

func (a *pgxAdmin) RoleExists(ctx context.Context, role string) (bool, error) {
	return a.exists(ctx, "SELECT count(*) FROM pg_roles WHERE rolname = $1", role)
}

func (a *pgxAdmin) DatabaseExists(ctx context.Context, db string) (bool, error) {
	return a.exists(ctx, "SELECT count(*) FROM pg_database WHERE datname = $1", db)
}

func (a *pgxAdmin) Setting(ctx context.Context, name string) (string, error) {
	var v string
	err := a.conn.QueryRow(ctx, "SELECT current_setting($1)", name).Scan(&v)
	return v, err
}

func (a *pgxAdmin) ensureRole(ctx context.Context, role, verifier string, attrs ...string) error {
	exists, err := a.RoleExists(ctx, role)
	if err != nil {
		return err
	}
	r := ident(role)
	if !exists {
		if err := a.exec(ctx, a.conn, "CREATE ROLE "+r); err != nil {
			return err
		}
	}
	alter := "ALTER ROLE " + r + " LOGIN INHERIT NOCREATEDB NOCREATEROLE"
	for _, at := range attrs {
		alter += " " + at
	}
	if verifier != "" {
		alter += " PASSWORD " + literal(verifier)
	}
	return a.exec(ctx, a.conn, alter)
}

// roleAttrs maps the attribute words of shared.RoleAttrs to SQL.
var roleAttrs = map[string]string{"replication": "REPLICATION"}

func (a *pgxAdmin) EnsureServerRole(ctx context.Context, sr shared.ServerRole, verifier string) error {
	var attrs []string
	for _, at := range sr.Attributes {
		sql, ok := roleAttrs[at]
		if !ok {
			return fmt.Errorf("unknown role attribute %q", at)
		}
		attrs = append(attrs, sql)
	}
	if err := a.ensureRole(ctx, sr.Role, verifier, attrs...); err != nil {
		return err
	}
	r := ident(sr.Role)
	var stmts []string
	for _, g := range sr.ServerGrants {
		if !slices.Contains(shared.ServerGrants, g) {
			return fmt.Errorf("unknown server grant %q", g)
		}
		stmts = append(stmts, "GRANT "+ident(g)+" TO "+r)
	}
	keys := make([]string, 0, len(sr.Settings))
	for k := range sr.Settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !slices.Contains(shared.RoleSettings, k) || !shared.SettingValueRE.MatchString(sr.Settings[k]) {
			return fmt.Errorf("setting %s is not allowed", k)
		}
		stmts = append(stmts, "ALTER ROLE "+r+" SET "+k+" = "+literal(sr.Settings[k]))
	}
	return a.exec(ctx, a.conn, stmts...)
}

func (a *pgxAdmin) EnsureService(ctx context.Context, role, verifier string) error {
	if err := a.ensureRole(ctx, role, verifier); err != nil {
		return err
	}
	r := ident(role)
	// The admin must be able to hand the database to the role.
	if err := a.exec(ctx, a.conn, "GRANT "+r+" TO CURRENT_USER WITH INHERIT TRUE, SET TRUE"); err != nil {
		return err
	}
	dbExists, err := a.DatabaseExists(ctx, role)
	if err != nil {
		return err
	}
	if !dbExists {
		if err := a.exec(ctx, a.conn, "CREATE DATABASE "+r+" OWNER "+r+" TEMPLATE template0"); err != nil {
			return err
		}
	}
	return a.exec(ctx, a.conn,
		"REVOKE ALL ON DATABASE "+r+" FROM PUBLIC",
		"GRANT ALL ON DATABASE "+r+" TO "+r)
}

// serverDatabases are made by PostgreSQL or by the cloud that runs it.
var serverDatabases = []string{"postgres", "azure_maintenance", "azure_sys", "rdsadmin", "cloudsqladmin"}

func (a *pgxAdmin) Databases(ctx context.Context) ([]DatabaseInfo, error) {
	rows, err := a.conn.Query(ctx, `SELECT d.datname, r.rolname, r.rolcanlogin,
			r.rolsuper OR r.rolcreaterole OR r.rolname = current_user OR r.rolname LIKE 'pg\_%'
		FROM pg_database d JOIN pg_roles r ON r.oid = d.datdba
		WHERE NOT d.datistemplate AND d.datname <> ALL($1) ORDER BY d.datname`, serverDatabases)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (d DatabaseInfo, err error) {
		err = row.Scan(&d.Name, &d.Owner, &d.Login, &d.Admin)
		return d, err
	})
}

func (a *pgxAdmin) CreateLogin(ctx context.Context, role, verifier string) error {
	return a.exec(ctx, a.conn, "CREATE ROLE "+ident(role)+" LOGIN INHERIT NOCREATEDB NOCREATEROLE PASSWORD "+literal(verifier))
}

func (a *pgxAdmin) CreateOwnDatabase(ctx context.Context, role string) (bool, error) {
	r := ident(role)
	if err := a.exec(ctx, a.conn,
		"GRANT "+r+" TO CURRENT_USER WITH INHERIT TRUE, SET TRUE", // to hand the database to the role
		"CREATE DATABASE "+r+" OWNER "+r+" TEMPLATE template0"); err != nil {
		return false, err
	}
	if err := a.exec(ctx, a.conn, "REVOKE ALL ON DATABASE "+r+" FROM PUBLIC", "GRANT ALL ON DATABASE "+r+" TO "+r); err != nil {
		return true, err
	}
	return true, a.SetupServiceDB(ctx, role)
}

func (a *pgxAdmin) DropNewRole(ctx context.Context, role string) error {
	return a.exec(ctx, a.conn, "DROP ROLE "+ident(role))
}

func (a *pgxAdmin) SetPassword(ctx context.Context, role, verifier string) error {
	return a.exec(ctx, a.conn, "ALTER ROLE "+ident(role)+" PASSWORD "+literal(verifier))
}

func (a *pgxAdmin) SetupServiceDB(ctx context.Context, role string) error {
	info := a.info
	info.Database = role
	conn, err := a.d.connect(ctx, info)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	r := ident(role)
	return a.exec(ctx, conn,
		"ALTER SCHEMA public OWNER TO "+r,
		"REVOKE CREATE ON SCHEMA public FROM PUBLIC",
		"GRANT ALL ON ALL TABLES IN SCHEMA public TO "+r,
		"GRANT ALL ON ALL SEQUENCES IN SCHEMA public TO "+r)
}

func (a *pgxAdmin) GrantDB(ctx context.Context, db, grantee string, privileges []string) error {
	d, g := ident(db), ident(grantee)
	var inDB []string
	for _, p := range privileges {
		switch p {
		case "connect":
			if err := a.exec(ctx, a.conn, "GRANT CONNECT ON DATABASE "+d+" TO "+g); err != nil {
				return err
			}
		case "usage_schema":
			inDB = append(inDB, "GRANT USAGE ON SCHEMA public TO "+g)
		case "select_tables":
			// Tables made later by the database's owner are covered by its default privileges.
			inDB = append(inDB, "GRANT USAGE ON SCHEMA public TO "+g,
				"GRANT SELECT ON ALL TABLES IN SCHEMA public TO "+g,
				"ALTER DEFAULT PRIVILEGES FOR ROLE "+d+" IN SCHEMA public GRANT SELECT ON TABLES TO "+g)
		case "select_sequences":
			inDB = append(inDB, "GRANT USAGE ON SCHEMA public TO "+g,
				"GRANT SELECT ON ALL SEQUENCES IN SCHEMA public TO "+g,
				"ALTER DEFAULT PRIVILEGES FOR ROLE "+d+" IN SCHEMA public GRANT SELECT ON SEQUENCES TO "+g)
		default:
			return fmt.Errorf("unknown database privilege %q", p)
		}
	}
	if len(inDB) == 0 {
		return nil
	}
	info := a.info
	info.Database = db
	conn, err := a.d.connect(ctx, info)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	return a.exec(ctx, conn, uniq(inDB)...)
}

func uniq(list []string) []string {
	var out []string
	for _, x := range list {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}
