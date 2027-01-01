package pgp

import (
	"fmt"
	"regexp"
	"strings"
)

// Login is what an app needs to connect.
type Login struct {
	Host     string
	Port     int
	Database string
	User     string
	Password string
	SSLMode  string // libpq's word
}

// Connection formats.
const (
	FormatURI    = "uri"
	FormatNpgsql = "npgsql"
	FormatJDBC   = "jdbc"
	FormatFields = "fields"
)

// Format writes the login in one of the formats. In Key Vault "fields" keeps the password alone.
func (l Login) Format(format string) (string, bool) {
	switch format {
	case FormatURI:
		return l.URI(), true
	case FormatNpgsql:
		return l.Npgsql(), true
	case FormatJDBC:
		return l.JDBC(), true
	case FormatFields:
		return l.Password, true
	}
	return "", false
}

// percent encodes everything but RFC 3986's unreserved characters, so a value reads the same in the user, path
// and query part of an address and a "+" is never taken for a space.
func percent(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte("-._~", c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// URI is libpq's form, which most languages read.
func (l Login) URI() string {
	return fmt.Sprintf("postgresql://%s:%s@%s:%d/%s?sslmode=%s",
		percent(l.User), percent(l.Password), l.Host, l.Port, percent(l.Database), l.SSLMode)
}

// JDBC is pgjdbc's form: the user and the password are URL-encoded parameters.
func (l Login) JDBC() string {
	return fmt.Sprintf("jdbc:postgresql://%s:%d/%s?user=%s&password=%s&sslmode=%s",
		l.Host, l.Port, percent(l.Database), percent(l.User), percent(l.Password), l.SSLMode)
}

var (
	plainRE   = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	npgsqlSSL = map[string]string{"disable": "Disable", "allow": "Allow", "prefer": "Prefer", "require": "Require",
		"verify-ca": "VerifyCA", "verify-full": "VerifyFull"}
)

// Npgsql is the .NET form. A value with other than plain characters is quoted, with its quotes doubled.
func (l Login) Npgsql() string {
	q := func(s string) string {
		if plainRE.MatchString(s) {
			return s
		}
		return csQuote(s)
	}
	return fmt.Sprintf("Host=%s;Port=%d;Database=%s;Username=%s;Password=%s;SSL Mode=%s",
		q(l.Host), l.Port, q(l.Database), q(l.User), q(l.Password), npgsqlSSL[l.SSLMode])
}
