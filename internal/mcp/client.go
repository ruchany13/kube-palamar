package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// maxResponse bounds one API response (a diff of a very large release).
const maxResponse = 64 << 20

// segmentRE is what a {placeholder} in a route accepts: ids and vault names, never "." or "/".
var segmentRE = regexp.MustCompile(`^[A-Za-z0-9-]{1,127}$`)

// client calls the running palamar. It reaches only the routes it was given, so a tool can never apply a
// release, read a secret value or write anything, whatever arguments the model sends. It never sends a
// confirmation header.
type client struct {
	base    string // http://127.0.0.1:8760
	routes  []string
	headers map[string]string // tool name -> the header its API requires
	http    *http.Client
}

func newClient(base string, modules []module) *client {
	c := &client{base: strings.TrimRight(base, "/"), headers: map[string]string{}, http: &http.Client{
		Timeout: 5 * time.Minute, // a chart version check of a large helmfile
		// Local only: no proxy, and no redirect to a path that is not in routes.
		Transport:     &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	for _, m := range modules {
		c.headers[m.name] = m.header
		for _, r := range m.routes {
			method, path, _ := strings.Cut(r, " ")
			c.routes = append(c.routes, method+" /"+m.name+path)
		}
	}
	return c
}

func (c *client) allowed(method, path string) bool {
	got := strings.Split(path, "/")
next:
	for _, r := range c.routes {
		m, pattern, _ := strings.Cut(r, " ")
		want := strings.Split(pattern, "/")
		if m != method || len(want) != len(got) {
			continue
		}
		for i, w := range want {
			if strings.HasPrefix(w, "{") {
				if !segmentRE.MatchString(got[i]) {
					continue next
				}
			} else if w != got[i] {
				continue next
			}
		}
		return true
	}
	return false
}

// call sends body (nil: none) and decodes the JSON answer into out.
func (c *client) call(ctx context.Context, method, path string, query url.Values, body, out any) error {
	if !c.allowed(method, path) {
		return fmt.Errorf("%s %s is not available over MCP", method, path)
	}
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(b)
	}
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, payload)
	if err != nil {
		return err
	}
	req.Header.Set(c.headers[strings.Split(path, "/")[1]], "1")
	res, err := c.http.Do(req)
	if errors.Is(err, syscall.ECONNREFUSED) {
		return fmt.Errorf("palamar is not running on %s; start it with `palamar start` (or pass its --port to `palamar mcp`)", c.base)
	}
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return err
	}
	if len(data) > maxResponse {
		return errors.New("palamar's answer is too large")
	}
	if res.StatusCode != http.StatusOK {
		var e struct {
			Detail string `json:"detail"`
		}
		if json.Unmarshal(data, &e) != nil || e.Detail == "" {
			return fmt.Errorf("unexpected answer from %s (HTTP %d); is it palamar?", c.base, res.StatusCode)
		}
		return errors.New(maskText(e.Detail))
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("unexpected answer from %s: %w", c.base, err)
	}
	return nil
}
