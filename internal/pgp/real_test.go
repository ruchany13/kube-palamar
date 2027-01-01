package pgp

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The SQL against a real server that may be thrown away: PGP_TEST_SERVER is the address of a superuser, e.g.
// postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable. Left out, the test is skipped.
func TestRealServer(t *testing.T) {
	addr := os.Getenv("PGP_TEST_SERVER")
	if addr == "" {
		t.Skip("PGP_TEST_SERVER is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	u, err := url.Parse(addr)
	if err != nil {
		t.Fatal("PGP_TEST_SERVER is not an address")
	}
	root, err := pgx.Connect(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close(ctx)
	run := func(sql string) {
		t.Helper()
		if _, err := root.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	id := strconv.FormatInt(time.Now().UnixNano(), 36)
	boss, name, adminPW := "boss_"+id, "app_"+id, `a'b\c "d;`
	run("CREATE ROLE " + boss + " LOGIN CREATEDB CREATEROLE PASSWORD '" + strings.ReplaceAll(adminPW, "'", "''") + "'") // what a cloud gives: no superuser
	defer func() {
		run("DROP DATABASE IF EXISTS " + name)
		run("DROP ROLE IF EXISTS " + name)
		run("DROP ROLE IF EXISTS " + name + "_x")
		run("DROP ROLE IF EXISTS " + boss)
	}()
	port, _ := strconv.Atoi(u.Port())
	mode := or(u.Query().Get("sslmode"), "prefer")
	c, _, _, _ := easyAPI(t, "sslmode: "+mode+"\n")
	c.h.(*HTTPServer).Jobs.Dialer = PGX{}
	e := c.h.(*HTTPServer).easy
	e.jobs.Dialer = PGX{}

	con := map[string]any{"address": fmt.Sprintf("%s:%d", u.Hostname(), port), "user": boss, "password": "wrong", "prod": false}
	c.refused(422, "did not accept the password", "POST", "/api/servers", con)
	con["password"] = adminPW
	out := c.ok("POST", "/api/servers", con)
	server := out["list"].(map[string]any)["server"].(string)

	l := c.ok("POST", "/api/servers/"+server+"/databases", map[string]any{"database": name})
	if l["warning"] != "" {
		t.Fatal(l["warning"])
	}
	// The owner can make tables, and nobody else may connect.
	app, err := pgx.Connect(ctx, l["formats"].(map[string]any)["uri"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Exec(ctx, "CREATE TABLE t (id int); INSERT INTO t VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	app.Close(ctx)
	run("CREATE ROLE " + name + "_x LOGIN PASSWORD 'x'")
	if out := c.ok("POST", "/api/servers/"+server+"/try", map[string]any{"database": name, "user": name + "_x", "password": "x"}); out["ok"] != false {
		t.Fatal("another user can connect")
	}
	c.refused(409, "already a database", "POST", "/api/servers/"+server+"/databases", map[string]any{"database": name})
	c.refused(409, "already a user", "POST", "/api/servers/"+server+"/databases", map[string]any{"database": name + "_x"})

	rows := c.ok("GET", "/api/servers/"+server+"/databases", nil)["list"].(map[string]any)["databases"].([]any)
	found := false
	for _, r := range rows {
		m := r.(map[string]any)
		if m["name"] == "postgres" || strings.HasPrefix(m["name"].(string), "template") {
			t.Errorf("system database listed: %v", m)
		}
		found = found || (m["name"] == name && m["user"] == name && m["fixed"] == "")
	}
	if !found {
		t.Fatalf("%v", rows)
	}
	n := c.ok("POST", "/api/servers/"+server+"/renew", map[string]any{"database": name, "user": name}, ConfirmHeader, "RENEW")
	for pw, want := range map[any]bool{l["password"]: false, n["password"]: true} {
		if out := c.ok("POST", "/api/servers/"+server+"/try", map[string]any{"database": name, "user": name, "password": pw}); out["ok"] != want {
			t.Fatalf("%v, want %v", out, want)
		}
	}
}
