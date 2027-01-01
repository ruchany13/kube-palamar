package pgp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ruchany13/kube-palamar/internal/core/server"
)

// explain says in plain words why PostgreSQL could not be reached or refused. pgp never lowers the encryption
// by itself: it says what is missing instead.
func explain(err error, c ConnInfo) error {
	var se *server.Error
	if errors.As(err, &se) {
		return err
	}
	at, text := fmt.Sprintf("%s:%d", c.Host, c.Port), err.Error()
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "28P01":
			return server.Errf(http.StatusUnprocessableEntity, "%s did not accept the password of %s. Check the user name and the password.", at, c.User)
		case "28000":
			if strings.Contains(pe.Message, "no encryption") || strings.Contains(pe.Message, "SSL off") {
				return server.Errf(http.StatusUnprocessableEntity, "%s accepts encrypted connections only, and encryption is turned off in pgp's settings (sslmode).", at)
			}
			return server.Errf(http.StatusUnprocessableEntity, "%s does not let %s in from this computer. The server says: %s", at, c.User, pe.Message)
		case "3D000":
			return server.Errf(http.StatusUnprocessableEntity, "There is no database called %s on %s.", c.Database, at)
		case "53300":
			return server.Errf(http.StatusBadGateway, "%s has no free connection left. Try again in a moment.", at)
		case "42501":
			return server.Errf(http.StatusUnprocessableEntity, "%s is not allowed to do this. The server says: %s", c.User, pe.Message)
		}
		return server.Errf(http.StatusBadGateway, "The server says: %s", pe.Message)
	}
	var dns *net.DNSError
	var nerr net.Error
	switch {
	case strings.Contains(text, "server refused TLS connection"):
		return server.Errf(http.StatusBadGateway, "%s does not offer encrypted connections (TLS), so the password was not sent. Turn on TLS on the server. For a local test server you can allow unencrypted connections in Settings (sslmode).", at)
	case strings.Contains(text, "x509:") || strings.Contains(text, "tls: "):
		return server.Errf(http.StatusBadGateway, "The certificate of %s could not be checked: %s", at, lastCause(err))
	case errors.As(err, &dns):
		return server.Errf(http.StatusBadGateway, "%s was not found. Check the address. Some names only work on the company network or VPN.", c.Host)
	case errors.Is(err, syscall.ECONNREFUSED):
		return server.Errf(http.StatusBadGateway, "Nothing answers at %s. Check the port, and that PostgreSQL is running.", at)
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &nerr) && nerr.Timeout()):
		return server.Errf(http.StatusGatewayTimeout, "%s did not answer. Check your VPN and the server's firewall rules.", at)
	}
	return server.Errf(http.StatusBadGateway, "Could not connect to %s: %s", at, lastCause(err))
}

// lastCause is the innermost message, without the driver's own prefixes.
func lastCause(err error) string {
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return err.Error()
		}
		err = next
	}
}
