package pgp

import (
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// npgsqlParse reads a connection string as .NET's DbConnectionStringBuilder does: a value is plain up to the next
// semicolon, or quoted with its quotes doubled.
func npgsqlParse(t *testing.T, s string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for s != "" {
		key, rest, ok := strings.Cut(s, "=")
		if !ok {
			t.Fatalf("no value: %q", s)
		}
		if !strings.HasPrefix(rest, `"`) {
			out[key], s, _ = strings.Cut(rest, ";")
			continue
		}
		var b strings.Builder
		i := 1
		for ; ; i++ {
			if rest[i] == '"' {
				if i+1 == len(rest) || rest[i+1] != '"' {
					break
				}
				i++
			}
			b.WriteByte(rest[i])
		}
		out[key] = b.String()
		s = strings.TrimPrefix(rest[i+1:], ";")
	}
	return out
}

// Every format must read back to what went in, also for names and passwords pgp does not make itself.
func TestFormatsReadBack(t *testing.T) {
	for _, l := range []Login{
		{"pg-test.example.internal", 5432, "orders", "orders", "0a1b2c", "require"},
		{"pg-test.example.internal", 6432, "My App", "web user@corp", `p@ss:w/o?r#d&=+%20 ;"'\ü`, "verify-full"},
		{"10.0.0.5", 5433, `a"b;c=d`, `x'y\z`, `";Host=evil;`, "disable"},
		{"pg", 5432, "a/b?c#d", "u:v", " lead and trail ", "verify-ca"},
	} {
		t.Setenv("PGSSLROOTCERT", "")
		cfg, err := pgx.ParseConfig(strings.Replace(l.URI(), "sslmode="+l.SSLMode, "sslmode=disable", 1))
		if err != nil {
			t.Fatalf("%s: %v", l.URI(), err)
		}
		if cfg.Host != l.Host || int(cfg.Port) != l.Port || cfg.Database != l.Database || cfg.User != l.User || cfg.Password != l.Password {
			t.Errorf("uri %s: %q %q %q", l.URI(), cfg.Database, cfg.User, cfg.Password)
		}
		n := npgsqlParse(t, l.Npgsql())
		if n["Host"] != l.Host || n["Database"] != l.Database || n["Username"] != l.User || n["Password"] != l.Password || n["SSL Mode"] == "" {
			t.Errorf("npgsql %s: %v", l.Npgsql(), n)
		}
		u, err := url.Parse(strings.TrimPrefix(l.JDBC(), "jdbc:"))
		if err != nil {
			t.Fatal(err)
		}
		// pgjdbc decodes the path and the parameters like Java's URLDecoder: "+" is a space there.
		q := u.Query()
		if u.Hostname() != l.Host || u.Path != "/"+l.Database || q.Get("user") != l.User || q.Get("password") != l.Password || q.Get("sslmode") != l.SSLMode {
			t.Errorf("jdbc %s: %v", l.JDBC(), q)
		}
		// The driver's own form, which the admin password goes through.
		c, err := PGX{}.config(ConnInfo{Host: l.Host, Port: l.Port, User: l.User, Password: l.Password, Database: l.Database, SSLMode: "disable"})
		if err != nil || c.Host != l.Host || c.User != l.User || c.Password != l.Password || c.Database != l.Database {
			t.Errorf("dsn: %v %+v", err, l)
		}
	}
	l := Login{"pg.example.com", 5432, "orders", "orders", "abc123", "require"}
	for format, want := range map[string]string{
		FormatURI:    "postgresql://orders:abc123@pg.example.com:5432/orders?sslmode=require",
		FormatNpgsql: "Host=pg.example.com;Port=5432;Database=orders;Username=orders;Password=abc123;SSL Mode=Require",
		FormatJDBC:   "jdbc:postgresql://pg.example.com:5432/orders?user=orders&password=abc123&sslmode=require",
		FormatFields: "abc123",
	} {
		if got, ok := l.Format(format); !ok || got != want {
			t.Errorf("%s: %s", format, got)
		}
	}
}
