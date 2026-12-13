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
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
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
	EnsureOtelReader(ctx context.Context, verifier string) error
	// EnsureService creates the role and its own database (owned by it, closed to PUBLIC).
	EnsureService(ctx context.Context, role, verifier string) error
	// SetupServiceDB runs inside the service database: public schema owner and grants.
	SetupServiceDB(ctx context.Context, role string) error
	Close()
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

func ident(s string) string { return pgx.Identifier{s}.Sanitize() }

func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// PGX is the real Dialer.
type PGX struct{ ConnectTimeout time.Duration }

func (d PGX) config(c ConnInfo) (*pgx.ConnConfig, error) {
	parts := []string{
		"host=" + literal(c.Host), fmt.Sprintf("port=%d", c.Port), "user=" + literal(c.User),
		"dbname=" + literal(c.Database), "sslmode=" + literal(c.SSLMode), "application_name=pgp",
	}
	timeout := d.ConnectTimeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	parts = append(parts, fmt.Sprintf("connect_timeout=%d", int(timeout.Seconds())))
	if c.Password != "" {
		parts = append(parts, "password="+literal(c.Password))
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
				return fmt.Errorf("ALTER ROLE: %w", err)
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
		return fmt.Errorf("the admin user needs CREATEDB and CREATEROLE")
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

func (a *pgxAdmin) ensureRole(ctx context.Context, role, verifier string) error {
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
	if verifier != "" {
		alter += " PASSWORD " + literal(verifier)
	}
	return a.exec(ctx, a.conn, alter)
}

func (a *pgxAdmin) EnsureOtelReader(ctx context.Context, verifier string) error {
	if err := a.ensureRole(ctx, otelRole, verifier); err != nil {
		return err
	}
	r := ident(otelRole)
	return a.exec(ctx, a.conn,
		"GRANT pg_monitor TO "+r,
		"ALTER ROLE "+r+" SET statement_timeout = '30s'",
		"ALTER ROLE "+r+" SET idle_in_transaction_session_timeout = '1min'")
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
		"GRANT ALL ON DATABASE "+r+" TO "+r,
		"GRANT CONNECT ON DATABASE "+r+" TO "+ident(otelRole))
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
