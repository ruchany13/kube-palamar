package pgp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

const pgpYAML = `product: shop
key_vault: true
cells: [root, pool-01]
services:
  - role: orders
  - role: billing_api
    kv_scope: billing
    cells: true
    cell_extra_scopes: [billing-socket]
environments:
  test:
    vault: kv-shop-test-01
    postgres:
      admin_host: pg-test.example.internal
      admin_user: postgres
      app_host: shop-test-pooler.db.svc.cluster.local
      app_port: 5432
      migration_host: shop-test-rw.db.svc.cluster.local
  prod:
    vault: kv-shop-prod-01
    prod: true
    postgres:
      admin_host: pg-prod.example.internal
      app_host: pg-prod.example.internal
      app_port: 6432
      otel_name: db_2
`

func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func source(t *testing.T, body string) (*Source, string) {
	t.Helper()
	dir := t.TempDir()
	path := writeFile(t, dir, "pgp.yaml", body)
	return NewSource(path, shared.NewStore(filepath.Join(dir, "palamar.yaml"))), dir
}

func inventory(t *testing.T, body string) *Inventory {
	t.Helper()
	src, _ := source(t, body)
	inv, err := src.Inventory()
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

// ---- inventory and plan ---------------------------------------------------------

func TestResolveDefaults(t *testing.T) {
	inv := inventory(t, pgpYAML)
	test, _ := inv.Env("test")
	if test.AdminPort != 5432 || test.AdminUser != "postgres" || test.MigrationPort != 5432 || test.OtelName != "test" ||
		test.AdminSecret != "platform--postgresql--test--admin--Password" || test.Prod {
		t.Fatalf("test env: %+v", test)
	}
	prod, _ := inv.Env("prod")
	if !prod.Prod || prod.AdminUser != "pgadmin" || prod.MigrationHost != "pg-prod.example.internal" {
		t.Fatalf("prod env: %+v", prod)
	}
	if inv.SSLMode != "require" || inv.PoolSize != 20 {
		t.Fatalf("defaults: %+v", inv)
	}
	if s, ok := inv.Service("billing"); !ok || s.Role != "billing_api" || !s.Cells {
		t.Fatalf("service by kv_scope: %+v", s)
	}
}

func TestExpectedSecrets(t *testing.T) {
	inv := inventory(t, pgpYAML)
	e, _ := inv.Env("prod")
	var names []string
	for _, s := range inv.ExpectedSecrets(e) {
		names = append(names, s.Name)
	}
	want := []string{
		"platform--otel--postgres--db_2--password",
		"shop-prod--orders--ConnectionStrings--DefaultConnection",
		"shop-prod--billing--ConnectionStrings--Cells--root",
		"shop-prod--billing--ConnectionStrings--CellMigrations--root",
		"shop-prod--billing-socket--ConnectionStrings--Cells--root",
		"shop-prod--billing--ConnectionStrings--Cells--pool-01",
		"shop-prod--billing--ConnectionStrings--CellMigrations--pool-01",
		"shop-prod--billing-socket--ConnectionStrings--Cells--pool-01",
	}
	if strings.Join(names, "\n") != strings.Join(want, "\n") {
		t.Fatalf("names:\n%s", strings.Join(names, "\n"))
	}
}

func TestServicesAndCellsFiles(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "services.yaml", "cells: [root]\nservices:\n  - role: orders\n  - role: work_item\n    kv_scope: work-item\n")
	writeFile(t, dir, "cells.json", `{"cells": ["work-item"]}`)
	body := "product: shop\nservices_file: " + filepath.Join(dir, "services.yaml") + "\ncells_file: " + filepath.Join(dir, "cells.json") +
		"\nenvironments:\n  test:\n    postgres: {admin_host: a, app_host: b, app_port: 5432}\n"
	inv := inventory(t, body)
	if len(inv.Services) != 2 || !inv.Services[1].Cells || inv.Services[0].Cells || inv.Cells[0] != "root" {
		t.Fatalf("inventory: %+v", inv)
	}
	writeFile(t, dir, "cells.json", `{"cells": ["nope"]}`)
	src, _ := source(t, body)
	if _, err := src.Inventory(); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("expected an unknown cell service error: %v", err)
	}
}

func TestValidateParams(t *testing.T) {
	inv := inventory(t, pgpYAML)
	bad := []Params{
		{Env: "nope", Scope: "all"},
		{Env: "test", Scope: "everything"},
		{Env: "test", Scope: "service"},
		{Env: "test", Scope: "all", Services: []string{"orders"}},
		{Env: "test", Scope: "infra", Cells: []string{"root"}},
		{Env: "test", Scope: "service", Services: []string{"ghost"}},
		{Env: "test", Scope: "service", Services: []string{"orders"}, Cells: []string{"root"}},
		{Env: "test", Scope: "service", Services: []string{"orders"}, Rotate: []string{"billing_api"}},
		{Env: "test", Scope: "all", AdminMode: "telepathy"},
		{Env: "test", Scope: "all", AdminMode: ModeVault, AdminSecret: "no-double-dash"},
	}
	for _, p := range bad {
		if _, err := p.Validate(inv); err == nil {
			t.Errorf("%+v: expected an error", p)
		}
	}
	pl, err := Params{Env: "test", Scope: "service", Services: []string{"billing", "orders"}, Cells: []string{"pool-01"},
		Rotate: []string{"billing_api_pool01"}}.Validate(inv)
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, s := range pl.Steps {
		steps = append(steps, s.Name)
	}
	if strings.Join(steps, " ") != "billing_api@pool-01 orders" || pl.Params.AdminMode != ModeVault ||
		pl.Params.AdminSecret != "platform--postgresql--test--admin--Password" || pl.Params.AdminUser != "postgres" {
		t.Fatalf("plan: %v %+v", steps, pl.Params)
	}
	if !pl.Rotates(pl.Steps[0]) || pl.Rotates(pl.Steps[1]) {
		t.Fatal("rotation")
	}
	text := pl.Text(inv)
	for _, want := range []string{"Steps:", "billing_api_pool01 -> shop-test--billing--ConnectionStrings--CellMigrations--pool-01",
		"billing_api_pool01 -> shop-test--billing-socket--ConnectionStrings--Cells--pool-01", "Maximum Pool Size=20", "Key Vault (platform--postgresql--test--admin--Password)"} {
		if !strings.Contains(text, want) {
			t.Errorf("plan text lacks %q:\n%s", want, text)
		}
	}
	// a service role rotates all its cells
	pl, _ = Params{Env: "test", Scope: "all", Rotate: []string{"billing_api"}}.Validate(inv)
	if pl.Steps[0].Name != "otel_reader" || len(pl.Steps) != 4 || !pl.Rotates(pl.Steps[2]) || !pl.Rotates(pl.Steps[3]) {
		t.Fatalf("all: %+v", pl.Steps)
	}
}

func TestKeyVaultOffNeedsAnotherPasswordSource(t *testing.T) {
	inv := inventory(t, strings.Replace(pgpYAML, "key_vault: true", "key_vault: false", 1))
	if _, err := (Params{Env: "test", Scope: "all", AdminMode: ModeVault}).Validate(inv); err == nil {
		t.Fatal("vault mode must be refused without Key Vault")
	}
	pl, err := Params{Env: "test", Scope: "all"}.Validate(inv)
	if err != nil || pl.Params.AdminMode != ModeManual {
		t.Fatalf("default mode: %+v %v", pl, err)
	}
	if !strings.Contains(pl.Text(inv), "Key Vault:             off") {
		t.Fatal(pl.Text(inv))
	}
}

func TestConnStrings(t *testing.T) {
	cs := ConnString(`h"ost`, 5432, "orders", `p"w;x`)
	if cs != `Server="h""ost";Database="orders";Port=5432;User Id="orders";Password="p""w;x";Ssl Mode=VerifyFull;` {
		t.Fatal(cs)
	}
	if pw, ok := ConnPassword(cs); !ok || pw != `p"w;x` {
		t.Fatalf("quoted: %q", pw)
	}
	if pw, ok := ConnPassword(CellConn("h", 1, "r", "abc", 20)); !ok || pw != "abc" {
		t.Fatalf("plain: %q", pw)
	}
	if _, ok := ConnPassword("Host=x"); ok {
		t.Fatal("no password")
	}
}

func TestVerifier(t *testing.T) {
	pw := NewPassword()
	v := Verifier(pw)
	if !strings.HasPrefix(v, "SCRAM-SHA-256$4096:") || strings.Contains(v, pw) || !checkVerifier(v, pw) || checkVerifier(v, pw+"x") {
		t.Fatalf("verifier: %s", v)
	}
	if Verifier("pässword") != "pässword" {
		t.Fatal("non-ASCII passwords are sent as they are")
	}
}

// ---- runs ---------------------------------------------------------------------

func runPlan(t *testing.T, m *Manager, inv *Inventory, p Params, pw string) *Job {
	t.Helper()
	pl, err := p.Validate(inv)
	if err != nil {
		t.Fatal(err)
	}
	j, err := m.Start(pl, inv, pw)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-j.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("run did not end")
	}
	return j
}

func lines(j *Job) string { return strings.Join(j.Detail(0)["lines"].([]string), "\n") }

func TestRunWithKeyVault(t *testing.T) {
	inv := inventory(t, pgpYAML)
	srv, kv := newFakeServer(), newFakeVault()
	kv.put("kv-shop-test-01", "platform--postgresql--test--admin--Password", "admin-pw")
	m := NewManager(srv, kv, t.TempDir())
	j := runPlan(t, m, inv, Params{Env: "test", Scope: "all"}, "")
	if j.Status != "ok" {
		t.Fatalf("status %s\n%s", j.Status, lines(j))
	}
	cs := kv.secrets["kv-shop-test-01"]["shop-test--orders--ConnectionStrings--DefaultConnection"]
	pw, _ := ConnPassword(cs)
	if !strings.Contains(cs, `Server="shop-test-pooler.db.svc.cluster.local"`) || !checkVerifier(srv.roles["orders"], pw) {
		t.Fatalf("orders: %s", cs)
	}
	mig := kv.secrets["kv-shop-test-01"]["shop-test--billing--ConnectionStrings--CellMigrations--root"]
	if !strings.HasPrefix(mig, "Host=shop-test-rw.db.svc.cluster.local;Port=5432;Database=billing_api_root;") {
		t.Fatalf("migrations: %s", mig)
	}
	if kv.secrets["kv-shop-test-01"]["shop-test--billing-socket--ConnectionStrings--Cells--pool-01"] == "" {
		t.Fatal("extra scope copy missing")
	}
	if len(j.Credentials()) != 0 {
		t.Fatal("with Key Vault nothing is shown")
	}
	logData, _ := os.ReadFile(j.LogPath)
	if strings.Contains(string(logData), pw) || strings.Contains(lines(j), pw) || strings.Contains(string(logData), "admin-pw") {
		t.Fatal("a password reached the log")
	}

	// A second run verifies the stored passwords and changes nothing in Key Vault.
	before := len(kv.secrets["kv-shop-test-01"])
	j = runPlan(t, m, inv, Params{Env: "test", Scope: "all"}, "")
	if j.Status != "ok" || !strings.Contains(lines(j), "(unchanged)") || strings.Contains(lines(j), "new password") {
		t.Fatalf("rerun:\n%s", lines(j))
	}
	if len(kv.secrets["kv-shop-test-01"]) != before || kv.secrets["kv-shop-test-01"]["shop-test--orders--ConnectionStrings--DefaultConnection"] != cs {
		t.Fatal("rerun changed Key Vault")
	}

	// Rotation gives a new password.
	j = runPlan(t, m, inv, Params{Env: "test", Scope: "service", Services: []string{"orders"}, Rotate: []string{"orders"}}, "")
	if j.Status != "ok" || kv.secrets["kv-shop-test-01"]["shop-test--orders--ConnectionStrings--DefaultConnection"] == cs {
		t.Fatalf("rotate:\n%s", lines(j))
	}
}

func TestRunRoleWithoutKeyVaultEntry(t *testing.T) {
	inv := inventory(t, pgpYAML)
	srv, kv := newFakeServer(), newFakeVault()
	srv.roles[otelRole] = Verifier("x")
	srv.roles["orders"] = Verifier("old")
	m := NewManager(srv, kv, "")
	j := runPlan(t, m, inv, Params{Env: "test", Scope: "service", Services: []string{"orders"}, AdminMode: ModeManual}, "admin-pw")
	steps := j.Detail(0)["steps"].([]StepState)
	if j.Status != "failed" || steps[0].Status != "error" || steps[0].Rotate != "orders" || !strings.Contains(steps[0].Error, "rotate orders") {
		t.Fatalf("steps: %+v\n%s", steps, lines(j))
	}
	if !checkVerifier(srv.roles["orders"], "old") {
		t.Fatal("the password must not change")
	}
}

func TestRunWrongKeyVaultPassword(t *testing.T) {
	inv := inventory(t, pgpYAML)
	srv, kv := newFakeServer(), newFakeVault()
	srv.roles[otelRole] = ""
	srv.roles["orders"] = Verifier("real")
	srv.dbs["orders"] = true
	kv.put("kv-shop-test-01", "shop-test--orders--ConnectionStrings--DefaultConnection", ConnString("h", 1, "orders", "stale"))
	j := runPlan(t, NewManager(srv, kv, ""), inv, Params{Env: "test", Scope: "service", Services: []string{"orders"}, AdminMode: ModeManual}, "admin-pw")
	steps := j.Detail(0)["steps"].([]StepState)
	if steps[0].Rotate != "orders" || !strings.Contains(steps[0].Error, "could not log in with the Key Vault password") {
		t.Fatalf("steps: %+v", steps)
	}
	for _, c := range srv.calls {
		if strings.HasPrefix(c, "service") {
			t.Fatal("nothing may change after a failed check")
		}
	}
}

func TestRunKeyVaultWriteFailureKeepsCredentials(t *testing.T) {
	inv := inventory(t, pgpYAML)
	srv, kv := newFakeServer(), newFakeVault()
	kv.failSet = "orders"
	srv.roles[otelRole] = ""
	j := runPlan(t, NewManager(srv, kv, ""), inv, Params{Env: "test", Scope: "service", Services: []string{"orders"}, AdminMode: ModeManual}, "admin-pw")
	creds := j.Credentials()
	if j.Status != "failed" || len(creds) != 1 || !strings.Contains(creds[0].Value, "Password=") {
		t.Fatalf("creds: %+v\n%s", creds, lines(j))
	}
	if strings.Contains(lines(j), creds[0].Value) {
		t.Fatal("the value must not be in the log")
	}
}

func TestRunWithoutKeyVault(t *testing.T) {
	inv := inventory(t, strings.Replace(pgpYAML, "key_vault: true", "key_vault: false", 1))
	srv := newFakeServer()
	srv.roles["orders"] = Verifier("existing")
	m := NewManager(srv, nil, t.TempDir())
	m.TTL = 50 * time.Millisecond
	j := runPlan(t, m, inv, Params{Env: "test", Scope: "all"}, "admin-pw")
	if j.Status != "ok" {
		t.Fatalf("status %s\n%s", j.Status, lines(j))
	}
	names := map[string]string{}
	for _, c := range j.Credentials() {
		names[c.Name] = c.Value
	}
	if _, ok := names["shop-test--orders--ConnectionStrings--DefaultConnection"]; ok {
		t.Fatal("an existing role keeps its password and gets no connection string")
	}
	if !checkVerifier(srv.roles["orders"], "existing") || !strings.Contains(lines(j), "its password is kept") {
		t.Fatal("existing password must be kept")
	}
	if names["platform--otel--postgres--test--password"] == "" || names["shop-test--billing--ConnectionStrings--Cells--root"] == "" {
		t.Fatalf("credentials: %v", names)
	}
	for _, v := range names {
		if strings.Contains(lines(j), v) {
			t.Fatal("a credential reached the log")
		}
	}
	time.Sleep(150 * time.Millisecond)
	if len(j.Credentials()) != 0 || !j.Detail(0)["credentials_cleared"].(bool) {
		t.Fatal("credentials must expire")
	}
}

func TestRunStopsBetweenSteps(t *testing.T) {
	inv := inventory(t, strings.Replace(pgpYAML, "key_vault: true", "key_vault: false", 1))
	srv := newFakeServer()
	m := NewManager(srv, nil, "")
	var job *Job
	stopped := false
	srv.onStep = func(call string) {
		if call == "otel otel_reader" && !stopped {
			stopped = true
			go func() { _, _ = m.Stop(job.ID) }()
			time.Sleep(50 * time.Millisecond)
		}
	}
	pl, _ := Params{Env: "test", Scope: "all"}.Validate(inv)
	srv.mu.Lock()
	job, _ = m.Start(pl, inv, "admin-pw")
	srv.mu.Unlock()
	<-job.Done()
	steps := job.Detail(0)["steps"].([]StepState)
	if job.Status != "stopped" || steps[0].Status != "ok" || steps[1].Status != "stopped" {
		t.Fatalf("status %s steps %+v\n%s", job.Status, steps, lines(job))
	}
}

func TestPreflightAndBadAdminPassword(t *testing.T) {
	inv := inventory(t, strings.Replace(pgpYAML, "key_vault: true", "key_vault: false", 1))
	srv := newFakeServer()
	j := runPlan(t, NewManager(srv, nil, ""), inv, Params{Env: "test", Scope: "all"}, "wrong")
	if j.Status != "failed" || !strings.Contains(lines(j), "preflight failed") || len(srv.calls) != 0 {
		t.Fatalf("%s\n%v", lines(j), srv.calls)
	}
	srv.version = 150000
	j = runPlan(t, NewManager(srv, nil, ""), inv, Params{Env: "test", Scope: "all"}, "admin-pw")
	if !strings.Contains(lines(j), "16 or newer") {
		t.Fatal(lines(j))
	}
	t.Setenv("PGP_TEST_ADMIN", "admin-pw")
	inv.Envs[0].AdminPasswordEnv = "PGP_TEST_ADMIN"
	srv.version = 180000
	j = runPlan(t, NewManager(srv, nil, ""), inv, Params{Env: "test", Scope: "infra", AdminMode: ModeLocal}, "")
	if j.Status != "ok" {
		t.Fatal(lines(j))
	}
}

// ---- API ----------------------------------------------------------------------

type client struct {
	t *testing.T
	h http.Handler
}

func (c client) do(method, path string, body any, headers ...string) (int, map[string]any) {
	c.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, "http://127.0.0.1"+path, &buf)
	req.Header.Set(APIHeader, "1")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out == nil {
		var list []any
		if json.Unmarshal(rec.Body.Bytes(), &list) == nil {
			out = map[string]any{"list": list}
		}
	}
	return rec.Code, out
}

func newAPI(t *testing.T, body string) (client, *fakeServer, *fakeVault, *Source) {
	src, _ := source(t, body)
	srv, kv := newFakeServer(), newFakeVault()
	return client{t, NewServer(src, NewManager(srv, kv, ""), []string{"127.0.0.1"})}, srv, kv, src
}

func TestAPIHeaderAndOrigin(t *testing.T) {
	c, _, _, _ := newAPI(t, pgpYAML)
	req := httptest.NewRequest("GET", "http://127.0.0.1/api/inventory", nil)
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("no header: %d", rec.Code)
	}
	if code, _ := c.do("GET", "/api/inventory", nil, "Origin", "http://evil.example"); code != http.StatusForbidden {
		t.Fatalf("foreign origin: %d", code)
	}
	req = httptest.NewRequest("GET", "http://evil.example/", nil)
	rec = httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("host: %d", rec.Code)
	}
}

func TestAPIStatusPlanRun(t *testing.T) {
	c, _, kv, _ := newAPI(t, pgpYAML)
	kv.put("kv-shop-test-01", "shop-test--orders--ConnectionStrings--DefaultConnection", "x")
	code, st := c.do("GET", "/api/status?env=test", nil)
	if code != 200 || st["admin_secret"].(map[string]any)["exists"] != false {
		t.Fatalf("status %d %v", code, st)
	}
	states := map[string]string{}
	for _, r := range st["rows"].([]any) {
		row := r.(map[string]any)
		states[row["name"].(string)] = row["state"].(string)
	}
	if states["shop-test--orders--ConnectionStrings--DefaultConnection"] != "present" || states["platform--otel--postgres--test--password"] != "missing" {
		t.Fatalf("states: %v", states)
	}
	p := map[string]any{"env": "prod", "scope": "infra", "admin_mode": "manual"}
	code, plan := c.do("POST", "/api/plan", p)
	if code != 200 || !strings.Contains(plan["output"].(string), "PRODUCTION") {
		t.Fatalf("plan %d %v", code, plan)
	}
	if code, _ := c.do("POST", "/api/plan", map[string]any{"env": "prod", "scope": "bogus"}); code != 400 {
		t.Fatalf("bad plan: %d", code)
	}
	run := map[string]any{"env": "prod", "scope": "infra", "admin_mode": "manual", "password": "admin-pw"}
	if code, _ := c.do("POST", "/api/jobs", run, ConfirmHeader, "yes"); code != http.StatusPreconditionRequired {
		t.Fatalf("prod needs its name: %d", code)
	}
	code, job := c.do("POST", "/api/jobs", run, ConfirmHeader, "prod")
	if code != 200 {
		t.Fatalf("run %d %v", code, job)
	}
	id := job["id"].(string)
	if _, ok := job["password"]; ok {
		t.Fatal("password echoed")
	}
	for i := 0; i < 100; i++ {
		_, d := c.do("GET", "/api/jobs/"+id, nil)
		if d["status"] != "running" {
			if d["status"] != "ok" {
				t.Fatalf("job: %v", d)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code, l := c.do("GET", "/api/jobs", nil); code != 200 || len(l["list"].([]any)) != 1 {
		t.Fatalf("list %d %v", code, l)
	}
	if code, _ := c.do("POST", "/api/jobs/"+id+"/stop", nil); code != http.StatusConflict {
		t.Fatalf("stop finished: %d", code)
	}
	if code, _ := c.do("GET", "/api/jobs/nope", nil); code != 404 {
		t.Fatalf("missing job: %d", code)
	}
}

func TestAPIStatusWithoutKeyVaultAndDBStatus(t *testing.T) {
	c, srv, _, _ := newAPI(t, strings.Replace(pgpYAML, "key_vault: true", "key_vault: false", 1))
	_, st := c.do("GET", "/api/status?env=test", nil)
	if st["key_vault"] != false || st["rows"].([]any)[0].(map[string]any)["state"] != "unknown" {
		t.Fatalf("status: %v", st)
	}
	srv.roles["orders"] = ""
	srv.dbs["orders"] = true
	code, db := c.do("POST", "/api/db-status", map[string]any{"env": "test", "admin_mode": "manual", "password": "admin-pw"})
	if code != 200 {
		t.Fatalf("db status %d %v", code, db)
	}
	roles := db["roles"].(map[string]any)
	if roles["orders"].(map[string]any)["database"] != true || roles["billing_api_root"].(map[string]any)["role"] != false {
		t.Fatalf("roles: %v", roles)
	}
	if code, _ := c.do("POST", "/api/db-status", map[string]any{"env": "test", "admin_mode": "manual", "password": "bad"}); code != http.StatusBadGateway {
		t.Fatalf("bad password: %d", code)
	}
}

func TestAPICredentials(t *testing.T) {
	c, _, _, _ := newAPI(t, strings.Replace(pgpYAML, "key_vault: true", "key_vault: false", 1))
	_, job := c.do("POST", "/api/jobs", map[string]any{"env": "test", "scope": "infra", "password": "admin-pw"}, ConfirmHeader, "yes")
	id := job["id"].(string)
	for i := 0; i < 100; i++ {
		if _, d := c.do("GET", "/api/jobs/"+id, nil); d["status"] != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, cr := c.do("GET", "/api/jobs/"+id+"/credentials", nil)
	if len(cr["credentials"].([]any)) != 1 {
		t.Fatalf("credentials: %v", cr)
	}
	c.do("DELETE", "/api/jobs/"+id+"/credentials", nil)
	_, cr = c.do("GET", "/api/jobs/"+id+"/credentials", nil)
	if len(cr["credentials"].([]any)) != 0 {
		t.Fatal("cleared")
	}
}

func TestAPISettingsOwnFile(t *testing.T) {
	c, _, _, src := newAPI(t, "port: 9999\n"+pgpYAML)
	_, st := c.do("GET", "/api/settings", nil)
	if st["shared"] != false || st["file"] != src.Own.Path {
		t.Fatalf("settings: %v", st)
	}
	cfg := st["config"].(map[string]any)
	cfg["key_vault"] = false
	envs := cfg["environments"].([]any)
	cfg["environments"] = envs[:1]
	code, out := c.do("PUT", "/api/settings", map[string]any{"sha": st["sha"], "config": cfg})
	if code != 200 {
		t.Fatalf("save %d %v", code, out)
	}
	if code, _ := c.do("PUT", "/api/settings", map[string]any{"sha": st["sha"], "config": cfg}); code != 422 {
		t.Fatalf("stale hash: %d", code)
	}
	own := src.OwnConfig()
	if own.Port != 9999 || own.KeyVault || len(own.Environments) != 1 {
		t.Fatalf("written: %+v", own)
	}
	if _, err := os.Stat(src.Own.Path + ".bak"); err != nil {
		t.Fatal("backup missing")
	}
	cfg["product"] = "my-shop"
	if code, _ := c.do("PUT", "/api/settings", map[string]any{"sha": out["sha"], "config": cfg}); code != 422 {
		t.Fatalf("invalid product: %d", code)
	}
}

func TestSettingsUseSharedFile(t *testing.T) {
	src, dir := source(t, "port: 9999\nproduct: old\n")
	writeFile(t, dir, "palamar.yaml", `products:
  shop:
    environments:
      test:
        vault: kv-shop-test-01
        kube_context: shop-test
        postgres: {admin_host: a.example.internal, app_host: b, app_port: 5432}
pgp:
  key_vault: true
  services: [{role: orders}]
`)
	srv, kv := newFakeServer(), newFakeVault()
	c := client{t, NewServer(src, NewManager(srv, kv, ""), []string{"127.0.0.1"})}
	_, inv := c.do("GET", "/api/inventory", nil)
	if inv["product"] != "shop" || inv["shared"] != true || len(inv["envs"].([]any)) != 1 {
		t.Fatalf("inventory: %v", inv)
	}
	_, st := c.do("GET", "/api/settings", nil)
	cfg := st["config"].(map[string]any)
	cfg["environments"].([]any)[0].(map[string]any)["vault"] = "kv-shop-test-02"
	if code, out := c.do("PUT", "/api/settings", map[string]any{"sha": st["sha"], "config": cfg}); code != 200 {
		t.Fatalf("save %d %v", code, out)
	}
	sc, _ := src.Shared.Get()
	e, _ := sc.Products[0].Envs.Find("test")
	if e.Vault != "kv-shop-test-02" || e.KubeContext != "shop-test" || sc.KVM().Apps[0].Envs[0].Vault != "kv-shop-test-02" {
		t.Fatalf("shared: %+v", sc)
	}
	if src.OwnConfig().Port != 9999 || src.OwnConfig().Product != "old" {
		t.Fatal("pgp.yaml must stay untouched")
	}
}

func TestSettingsLegacyImport(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPS_CONFIG", writeFile(t, dir, "config.yaml", `products:
  shop:
    environments:
      test:
        vault: kv-shop-test-01
        postgres: {admin_host: a.example.internal, admin_port: 5432, app_host: b, app_port: 6432, admin_secret: platform--pg--test--Password}
      prod: {vault: kv-shop-prod-01, prod: true}
pgp: {product: shop}
`))
	c, _, _, _ := newAPI(t, pgpYAML)
	code, out := c.do("GET", "/api/settings/legacy", nil)
	if code != 200 {
		t.Fatalf("legacy %d %v", code, out)
	}
	cfg := out["config"].(map[string]any)
	envs := cfg["environments"].([]any)
	if cfg["product"] != "shop" || len(envs) != 1 || envs[0].(map[string]any)["postgres"].(map[string]any)["app_port"].(float64) != 6432 {
		t.Fatalf("import: %v", cfg)
	}
	t.Setenv("OPS_CONFIG", filepath.Join(dir, "none.yaml"))
	if code, _ := c.do("GET", "/api/settings/legacy", nil); code != 404 {
		t.Fatalf("missing: %d", code)
	}
}

func TestDrainWaitsForStep(t *testing.T) {
	inv := inventory(t, strings.Replace(pgpYAML, "key_vault: true", "key_vault: false", 1))
	srv := newFakeServer()
	release := make(chan struct{})
	srv.onStep = func(call string) {
		if call == "otel otel_reader" {
			srv.mu.Unlock()
			<-release
			srv.mu.Lock()
		}
	}
	m := NewManager(srv, nil, "")
	pl, _ := Params{Env: "test", Scope: "all"}.Validate(inv)
	j, _ := m.Start(pl, inv, "admin-pw")
	go func() { time.Sleep(50 * time.Millisecond); close(release) }()
	m.Drain(5 * time.Second)
	if j.Summary()["status"] != "stopped" {
		t.Fatalf("drain: %v\n%s", j.Summary(), lines(j))
	}
}
