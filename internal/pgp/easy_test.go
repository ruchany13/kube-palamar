package pgp

import (
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/pgp/saved"
)

type vaultNames struct {
	names []string
	err   error
}

func (v vaultNames) ListVaults() ([]string, error) { return v.names, v.err }

const easyYAML = `servers:
  pg-test: {admin_host: pg-test.example.internal, admin_user: boss, app_host: pooler.example.internal, app_port: 6432, prod: false}
  pg-live: {admin_host: pg-live.example.internal, admin_user: boss, app_host: pg-live.example.internal, app_port: 5432}
`

func easyAPI(t *testing.T, body string) (client, *fakeServer, *fakeVault, *Source) {
	t.Helper()
	c, srv, kv, src := newAPI(t, body)
	c.h.(*HTTPServer).Jobs.Vaults = vaultNames{names: []string{"kv-shop-test-01"}}
	return c, srv, kv, src
}

func (c client) ok(method, path string, body any, headers ...string) map[string]any {
	c.t.Helper()
	code, out := c.do(method, path, body, headers...)
	if code != 200 {
		c.t.Fatalf("%s %s: %d %v", method, path, code, out)
	}
	return out
}

func (c client) refused(want int, text, method, path string, body any, headers ...string) {
	c.t.Helper()
	code, out := c.do(method, path, body, headers...)
	detail, _ := out["detail"].(string)
	if code != want || !strings.Contains(detail, text) {
		c.t.Fatalf("%s %s: %d %v, want %d %q", method, path, code, out, want, text)
	}
}

func (c client) open(name string) {
	c.t.Helper()
	c.ok("POST", "/api/servers/"+name+"/connect", map[string]any{"password": "admin-pw"})
}

func serverNamed(state map[string]any, name string) map[string]any {
	for _, s := range state["servers"].([]any) {
		if m := s.(map[string]any); m["name"] == name {
			return m
		}
	}
	return nil
}

// From an empty file to a connection string, as a newcomer does it.
func TestEasyFromNothing(t *testing.T) {
	c, srv, _, src := easyAPI(t, "")
	srv.dbs["billing"], srv.roles["billing"] = true, "x"
	st := c.ok("GET", "/api/servers", nil)
	if len(st["servers"].([]any)) != 0 || st["protected"] != true || st["service_list"] != false {
		t.Fatalf("%v", st)
	}
	con := map[string]any{"address": "PG-New.example.internal:5433", "user": "boss", "password": "wrong", "prod": false}
	c.refused(422, "did not accept the password of boss", "POST", "/api/servers", con)
	if _, err := os.Stat(src.File()); err == nil {
		b, _ := os.ReadFile(src.File())
		if strings.Contains(string(b), "pg-new") {
			t.Fatal("a server that refused the password was saved")
		}
	}
	con["password"] = "admin-pw"
	out := c.ok("POST", "/api/servers", con)
	s := serverNamed(out["state"].(map[string]any), "pg-new")
	if s == nil || s["mark"] != "test" || s["password"] != "open" || s["port"] != 5433.0 || s["pooler"] != false {
		t.Fatalf("%v", out)
	}
	if list := out["list"].(map[string]any); list["version"] != "18.1" || len(list["databases"].([]any)) != 1 {
		t.Fatalf("%v", list)
	}
	b, _ := os.ReadFile(src.File())
	if strings.Contains(string(b), "admin-pw") || !strings.Contains(string(b), "prod: false") {
		t.Fatalf("%s", b)
	}
	c.refused(409, "already in the list as pg-new", "POST", "/api/servers", con)

	srv.calls = nil
	l := c.ok("POST", "/api/servers/pg-new/databases", map[string]any{"database": "orders"})
	if l["user"] != "orders" || l["warning"] != "" || !strings.HasPrefix(l["formats"].(map[string]any)["uri"].(string), "postgresql://orders:") {
		t.Fatalf("%v", l)
	}
	if !checkVerifier(srv.roles["orders"], l["password"].(string)) || strings.Contains(strings.Join(srv.calls, " "), l["password"].(string)) {
		t.Fatalf("%v", srv.calls)
	}
}

// What exists is never touched.
func TestCreateStopsAtWhatExists(t *testing.T) {
	c, srv, _, _ := easyAPI(t, easyYAML)
	c.open("pg-test")
	srv.dbs["old"], srv.roles["someone"] = true, "keep"
	srv.calls = nil
	create := func(name string) (string, string, string, any) {
		return "POST", "/api/servers/pg-test/databases", name, map[string]any{"database": name}
	}
	for name, text := range map[string]string{"old": "already a database called old", "someone": "already a user called someone",
		"Bad-Name": "lowercase", "pg_x": "for itself", "": "lowercase"} {
		m, p, _, b := create(name)
		code := 409
		if name != "old" && name != "someone" {
			code = 422
		}
		c.refused(code, text, m, p, b)
	}
	for _, call := range srv.calls {
		if call != "preflight" {
			t.Fatalf("something was changed: %v", srv.calls)
		}
	}
	if srv.roles["someone"] != "keep" {
		t.Fatal("the user was changed")
	}
	// The database cannot be made: the user made for it goes again.
	srv.failOn = "create-database"
	c.refused(502, "the new user was removed again", "POST", "/api/servers/pg-test/databases", map[string]any{"database": "orders"})
	if _, ok := srv.roles["orders"]; ok || srv.dbs["orders"] {
		t.Fatal("left over")
	}
	// The last step fails: the password still reaches the page.
	srv.failOn = "own-schema"
	l := c.ok("POST", "/api/servers/pg-test/databases", map[string]any{"database": "orders"})
	if !strings.Contains(l["warning"].(string), "last permissions") || l["password"] == "" {
		t.Fatalf("%v", l)
	}
	if l["host"] != "pooler.example.internal" || l["port"] != 6432.0 {
		t.Fatalf("apps use the pooler: %v", l)
	}
}

func TestProductionIsConfirmed(t *testing.T) {
	c, srv, _, src := easyAPI(t, easyYAML)
	c.open("pg-live")
	c.open("pg-test")
	body := map[string]any{"database": "orders"}
	c.refused(428, "type PROD", "POST", "/api/servers/pg-live/databases", body)
	c.refused(428, "type PROD", "POST", "/api/servers/pg-live/databases", body, ConfirmHeader, "yes")
	if srv.dbs["orders"] {
		t.Fatal("made without the confirmation")
	}
	c.ok("POST", "/api/servers/pg-live/databases", body, ConfirmHeader, "PROD")

	c.refused(428, "has to be confirmed", "PUT", "/api/prod-confirmation", map[string]any{"on": false})
	c.ok("PUT", "/api/prod-confirmation", map[string]any{"on": false}, ConfirmHeader, "OFF")
	c.ok("POST", "/api/servers/pg-live/databases", map[string]any{"database": "billing"})
	// Renewing a password asks even then.
	renew := map[string]any{"database": "billing", "user": "billing"}
	c.refused(428, "confirmed", "POST", "/api/servers/pg-live/renew", renew)
	old := srv.roles["billing"]
	l := c.ok("POST", "/api/servers/pg-live/renew", renew, ConfirmHeader, "RENEW")
	if srv.roles["billing"] == old || !checkVerifier(srv.roles["billing"], l["password"].(string)) {
		t.Fatal("not renewed")
	}
	// The settings form cannot turn the protection on or off.
	c.ok("PUT", "/api/prod-confirmation", map[string]any{"on": true})
	s := c.ok("GET", "/api/settings", nil)
	cfg := s["config"].(map[string]any)
	cfg["prod_confirmation"] = false
	c.ok("PUT", "/api/settings", map[string]any{"sha": s["sha"], "config": cfg})
	if !src.guard().protected() {
		t.Fatal("the form turned the protection off")
	}
	c.refused(428, "type PROD", "POST", "/api/servers/pg-live/renew", renew, ConfirmHeader, "RENEW")

	// A file that cannot be read: everything is production and protected, also when it was off before.
	c.ok("PUT", "/api/prod-confirmation", map[string]any{"on": false}, ConfirmHeader, "OFF")
	if err := os.WriteFile(src.File(), []byte("servers: [broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.refused(428, "type PROD", "POST", "/api/servers/pg-test/databases", map[string]any{"database": "late"})
	if st := c.ok("GET", "/api/servers", nil); st["protected"] != true || st["error"] == nil {
		t.Fatalf("%v", st)
	}
	c.refused(409, "cannot be read", "PUT", "/api/service-list", map[string]any{"on": true})
}

// One production environment makes its server production, whatever the server's own mark says.
func TestProductionEnvironmentMarksTheServer(t *testing.T) {
	c, _, _, src := easyAPI(t, serversYAML)
	mark := func(name string) any { return serverNamed(c.ok("GET", "/api/servers", nil), name)["mark"] }
	if mark("shared-test") != "new" {
		t.Fatal(mark("shared-test"))
	}
	c.ok("PUT", "/api/servers/shared-test", map[string]any{"prod": false})
	if mark("shared-test") != "test" {
		t.Fatal(mark("shared-test"))
	}
	if err := src.Change(func(p *shared.PGP) {}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(src.File())
	body := strings.Replace(string(b), "vault: kv-deliveryhub-test-01\n", "vault: kv-deliveryhub-test-01\n        prod: true\n", 1)
	c, _, _, _ = easyAPI(t, body)
	if mark("shared-test") != "env" {
		t.Fatal(mark("shared-test"))
	}
	c.refused(409, "deliveryhub/test uses this server", "PUT", "/api/servers/shared-test", map[string]any{"prod": false})
	c.refused(409, "uses this server", "DELETE", "/api/servers/shared-test", nil)
	// The other way round: a server marked production makes the run of the service list ask for the name.
	c, _, _, src = easyAPI(t, serversYAML)
	c.ok("PUT", "/api/servers/shared-test", map[string]any{"prod": true})
	inv, err := src.Inventory()
	if err != nil || !inv.Products[0].Envs[0].Prod {
		t.Fatal(err, inv.Products[0].Envs[0])
	}
}

func TestRenewAndTry(t *testing.T) {
	c, srv, _, _ := easyAPI(t, easyYAML)
	c.open("pg-test")
	srv.dbs["a"], srv.dbs["b"], srv.dbs["c"] = true, true, true
	srv.roles["team"], srv.roles["boss"] = "pw", "pw"
	srv.owners = map[string]string{"a": "team", "b": "team", "c": "boss"}
	srv.special = map[string]string{"boss": "admin"}
	list := c.ok("GET", "/api/servers/pg-test/databases", nil)["list"].(map[string]any)["databases"].([]any)
	if a := list[0].(map[string]any); a["fixed"] != "" || len(a["also"].([]any)) != 1 || a["also"].([]any)[0] != "b" {
		t.Fatalf("%v", a)
	}
	c.refused(422, "is an administrator", "POST", "/api/servers/pg-test/renew", map[string]any{"database": "c", "user": "boss"}, ConfirmHeader, "RENEW")
	c.refused(409, "no longer belongs", "POST", "/api/servers/pg-test/renew", map[string]any{"database": "a", "user": "boss"}, ConfirmHeader, "RENEW")
	if out := c.ok("POST", "/api/servers/pg-test/try", map[string]any{"database": "a", "user": "team", "password": "pw"}); out["ok"] != true {
		t.Fatal(out)
	}
	if out := c.ok("POST", "/api/servers/pg-test/try", map[string]any{"database": "a", "user": "team", "password": "no"}); out["ok"] != false || out["error"] == "" {
		t.Fatal(out)
	}
	if slices.Contains(srv.calls, "set-password boss") {
		t.Fatal("the admin's password was changed")
	}
}

func TestSaveInKeyVault(t *testing.T) {
	c, _, kv, _ := easyAPI(t, easyYAML)
	c.open("pg-test")
	l := c.ok("POST", "/api/servers/pg-test/databases", map[string]any{"database": "orders"})
	path := "/api/logins/" + l["id"].(string)
	body := map[string]any{"vault": "kv-shop-test-01", "name": "orders-connection", "format": "uri"}
	if out := c.ok("POST", path+"/vault", body); out["saved"] != true {
		t.Fatal(out)
	}
	if kv.secrets["kv-shop-test-01"]["orders-connection"] != l["formats"].(map[string]any)["uri"] {
		t.Fatal(kv.secrets)
	}
	kv.put("kv-shop-test-01", "taken", "keep me")
	body["name"] = "taken"
	if out := c.ok("POST", path+"/vault", body); out["saved"] != false || out["exists"] != true || kv.secrets["kv-shop-test-01"]["taken"] != "keep me" {
		t.Fatal(out)
	}
	if out := c.ok("POST", path+"/vault", body, ConfirmHeader, "REPLACE"); out["saved"] != true {
		t.Fatal(out)
	}
	c.ok("DELETE", path, nil)
	c.refused(404, "no longer has this password", "POST", path+"/vault", body)

	c.h.(*HTTPServer).Jobs.Vaults = vaultNames{err: errors.New("no az")}
	if v := c.ok("GET", "/api/vaults", nil); v["reason"] != "no az" || len(v["vaults"].([]any)) != 0 {
		t.Fatal(v)
	}
}

func TestAdminPasswordSources(t *testing.T) {
	c, srv, kv, src := easyAPI(t, serversYAML)
	m := c.h.(*HTTPServer).Jobs
	from := func() any { return serverNamed(c.ok("GET", "/api/servers", nil), "shared-test")["password"] }
	if from() != "vault" {
		t.Fatal(from())
	}
	c.refused(404, "has no admin password", "GET", "/api/servers/shared-test/databases", nil)
	kv.put("kv-platform-test-01", "platform--postgresql--shared-test--admin--Password", "admin-pw")
	c.ok("GET", "/api/servers/shared-test/databases", nil)
	c.ok("POST", "/api/servers/shared-test/disconnect", map[string]any{})

	st, _ := savedStore(t, saved.KindKeychain)
	m.Saved = st
	out := c.ok("POST", "/api/servers/shared-test/connect", map[string]any{"password": "admin-pw", "remember": true})
	if out["not_saved"] != "" {
		t.Fatal(out)
	}
	c.ok("POST", "/api/servers/shared-test/disconnect", map[string]any{})
	if from() != "saved" {
		t.Fatal(from())
	}
	c.ok("GET", "/api/servers/shared-test/databases", nil)
	// The saved password belongs to the address: after a change it is not sent to the new one.
	if err := src.Change(func(p *shared.PGP) { p.Servers[0].AdminHost = "elsewhere.example.internal" }); err != nil {
		t.Fatal(err)
	}
	if from() != "vault" {
		t.Fatal(from())
	}
	srv.version = 150004
	c.refused(422, "runs PostgreSQL 15.1", "GET", "/api/servers/shared-test/databases", nil)
}

func TestAddressAndName(t *testing.T) {
	for in, want := range map[string]string{"pg.example.com": "pg.example.com 5432", " PG.example.com:6432 ": "pg.example.com 6432",
		"postgres://me:pw@pg.example.com:5433/db?x=1": "pg.example.com 5433", "10.0.0.5": "10.0.0.5 5432"} {
		h, p, err := address(in)
		if got := strings.TrimSpace(h) + " " + strconv.Itoa(p); err != nil || got != want {
			t.Errorf("%q: %s %v", in, got, err)
		}
	}
	for _, in := range []string{"", "pg example", "pg:port", "pg:0", "pg:70000", "host='x'"} {
		if _, _, err := address(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
	taken := shared.Servers{{Name: "pg-test"}}
	for host, want := range map[string]string{"pg-test.example.com": "pg-test-2", "10.0.0.5": "pg-10-0-0-5", "9db.example.com": "pg-9db", strings.Repeat("a", 60): strings.Repeat("a", 36)} {
		if got := serverName(host, taken); got != want || !shared.NameKeyRE.MatchString(got) {
			t.Errorf("%s: %s", host, got)
		}
	}
}

func TestServiceListIsOnForFilesWithServices(t *testing.T) {
	for body, want := range map[string]bool{"": false, easyYAML: false, serversYAML: true, pgpYAML: true, serversYAML + "service_list: false\n": false, easyYAML + "service_list: true\n": true} {
		src, _ := source(t, body)
		if got := src.guard().serviceList(); got != want {
			t.Errorf("%.40q: %v", body, got)
		}
	}
}
