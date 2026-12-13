// Package server holds the web security and JSON helpers shared by the local UIs.
//
//   - Host: only 127.0.0.1, localhost and *.internal (reserved, never resolves on the internet: an /etc/hosts
//     name like hfm.example.internal works, DNS-rebinding hosts are rejected), plus configured extra hosts.
//   - API: a custom header (x-hfm, x-kvm, ...) is required. A browser cannot add it to a cross-site request
//     without a CORS preflight, which these apps never allow, so other web pages cannot call the API.
//     A foreign Origin is rejected as well.
//   - Every response: no-store, no framing, CSP limited to the app's own origin.
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// DefaultHosts are always accepted in the Host header.
var DefaultHosts = []string{"127.0.0.1", "localhost", "*.internal"}

const blocked = "Cross-site request blocked."

// AllowedHosts returns the default hosts, the configured ones and those in envVar (comma separated).
func AllowedHosts(envVar string, extra []string) []string {
	out := append([]string{}, DefaultHosts...)
	out = append(out, extra...)
	for _, h := range strings.Split(os.Getenv(envVar), ",") {
		if h = strings.TrimSpace(h); h != "" {
			out = append(out, h)
		}
	}
	return out
}

func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

func hostAllowed(host string, allowed []string) bool {
	host = strings.ToLower(hostOnly(host))
	for _, a := range allowed {
		a = strings.ToLower(a)
		if a == "*" || a == host {
			return true
		}
		if strings.HasPrefix(a, "*.") && strings.HasSuffix(host, a[1:]) {
			return true
		}
	}
	return false
}

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}

// Options configure Secure.
type Options struct {
	APIHeader string   // e.g. "X-HFM"
	Hosts     []string // from AllowedHosts
	APIPrefix string   // default "/api/"
}

var securityHeaders = map[string]string{
	"Cache-Control":           "no-store",
	"X-Frame-Options":         "DENY",
	"X-Content-Type-Options":  "nosniff",
	"Content-Security-Policy": "default-src 'self'; style-src 'self'; script-src 'self'; frame-ancestors 'none'",
}

// Secure wraps h with the host allow-list, the API header + Origin check and security headers.
func Secure(h http.Handler, o Options) http.Handler {
	prefix := o.APIPrefix
	if prefix == "" {
		prefix = "/api/"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostAllowed(r.Host, o.Hosts) {
			http.Error(w, "Invalid host header", http.StatusBadRequest)
			return
		}
		for k, v := range securityHeaders {
			w.Header().Set(k, v)
		}
		if strings.HasPrefix(r.URL.Path, prefix) && (r.Header.Get(o.APIHeader) != "1" || !sameOrigin(r)) {
			WriteJSON(w, http.StatusForbidden, map[string]string{"detail": blocked})
			return
		}
		h.ServeHTTP(w, r)
	})
}

// Error is an error with an HTTP status.
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func Errf(status int, format string, a ...any) *Error {
	return &Error{Status: status, Msg: fmt.Sprintf(format, a...)}
}
func BadRequest(format string, a ...any) *Error { return Errf(http.StatusBadRequest, format, a...) }
func Conflict(format string, a ...any) *Error   { return Errf(http.StatusConflict, format, a...) }
func NotFound(format string, a ...any) *Error   { return Errf(http.StatusNotFound, format, a...) }

// StatusOf returns the HTTP status for err: an *Error's own, otherwise fallback.
func StatusOf(err error, fallback int) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return fallback
}

// WriteJSON writes v as JSON with status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Handler adapts a func returning (value, error) to http.Handler. Errors become {"detail": msg}; errors
// that are not *Error get fallback as status.
func Handler(fallback int, f func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := f(r)
		if err != nil {
			WriteJSON(w, StatusOf(err, fallback), map[string]string{"detail": err.Error()})
			return
		}
		WriteJSON(w, http.StatusOK, v)
	}
}

// Decode reads a JSON body into v (an empty body leaves v unchanged). Errors are 422.
func Decode(r *http.Request, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return Errf(http.StatusUnprocessableEntity, "Could not read body: %v", err)
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, v); err != nil {
		return Errf(http.StatusUnprocessableEntity, "Invalid request body: %v", err)
	}
	return nil
}

// Static serves files of fsys (no directory listings).
func Static(fsys fs.FS) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})
}

// File serves one file of fsys.
func File(fsys fs.FS, name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, fsys, name)
	}
}

// PortFree reports whether 127.0.0.1:port can be bound (TIME_WAIT leftovers do not count as in use).
func PortFree(port int) bool {
	// Go sets SO_REUSEADDR on Unix listeners, like uvicorn did.
	l, err := Listen(port)
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// Listen binds 127.0.0.1:port.
func Listen(port int) (net.Listener, error) {
	return net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
}
