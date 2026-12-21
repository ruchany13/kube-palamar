package pgp

import (
	"strings"
	"testing"
)

// Two products share a server (with its own vault); one of them also has a reporting server. The
// server has monitoring and CDC.
const serversYAML = `key_vault: true
servers:
  shared-test:
    vault: kv-platform-test-01
    admin_host: pg-shared.example.internal
    admin_secret: platform--postgresql--shared-test--admin--Password
    app_host: pg-shared.example.internal
    app_port: 6432
    roles:
      monitoring: {}
      cdc: {databases: [orderhub_orders]}
  reports-test:
    admin_host: pg-reports.example.internal
    app_host: pg-reports.example.internal
    app_port: 5432
    roles:
      monitoring: {secret: platform--otel--postgres--reports--password}
server_roles:
  monitoring:
    role: otel_reader
    secret: "platform--otel--postgres--{server}--password"
    server_grants: [pg_monitor]
    settings: {statement_timeout: 30s}
    databases: ["*"]
    db_privileges: [connect]
  cdc:
    role: debezium
    secret: "platform--cdc--{server}--password"
    attributes: [replication]
    db_privileges: [connect, select_tables]
products:
  orderhub:
    environments:
      test:
        vault: kv-orderhub-test-01
        postgres: shared-test
    pgp:
      role_prefix: orderhub_
      services:
        - role: orders
          kv_scope: orders
  deliveryhub:
    environments:
      test:
        vault: kv-deliveryhub-test-01
        postgres: shared-test
        postgres_servers: {reports: reports-test}
    pgp:
      services:
        - role: orders
        - role: stats
          server: reports
`

func TestServersInventoryAndValidation(t *testing.T) {
	inv := inventory(t, serversYAML)
	if len(inv.Products) != 2 || len(inv.Servers) != 2 {
		t.Fatalf("inventory: %+v", inv)
	}
	oh, _ := inv.Product("orderhub")
	if s, _ := oh.Service("orders"); s.Role != "orderhub_orders" || s.KVScope != "orders" {
		t.Fatalf("prefix: %+v", s)
	}
	dh, _ := inv.Product("deliveryhub")
	e, _ := dh.Env("test")
	var names []string
	for _, s := range inv.ExpectedSecrets(dh, e) {
		names = append(names, s.Vault+" "+s.Name)
	}
	want := []string{
		"kv-platform-test-01 platform--otel--postgres--shared-test--password",
		"kv-platform-test-01 platform--cdc--shared-test--password",
		"kv-deliveryhub-test-01 platform--otel--postgres--reports--password",
		"kv-deliveryhub-test-01 deliveryhub-test--orders--ConnectionStrings--DefaultConnection",
		"kv-deliveryhub-test-01 deliveryhub-test--stats--ConnectionStrings--DefaultConnection",
	}
	if strings.Join(names, "\n") != strings.Join(want, "\n") {
		t.Fatalf("secrets:\n%s", strings.Join(names, "\n"))
	}

	// Without the prefix both products put "orders" on the shared server.
	src, _ := source(t, strings.Replace(serversYAML, "role_prefix: orderhub_", "role_prefix: \"\"", 1))
	if err := ValidateView(src.View()); err == nil || !strings.Contains(err.Error(), "database (and role) orders") {
		t.Fatalf("expected a collision: %v", err)
	}
	// Without the server's vault, two products with their own vaults cannot share it.
	src, _ = source(t, strings.Replace(serversYAML, "    vault: kv-platform-test-01\n", "", 1))
	if err := ValidateView(src.View()); err == nil || !strings.Contains(err.Error(), "own vault") {
		t.Fatalf("expected a vault error: %v", err)
	}
}

func TestServersPlan(t *testing.T) {
	inv := inventory(t, serversYAML)
	bad := []Params{
		{Env: "test", Scope: "all"}, // two products: say which
		{Product: "deliveryhub", Env: "test", Server: "nope", Scope: "all"},
		{Product: "deliveryhub", Env: "test", Scope: "service", Services: []string{"stats"}}, // stats is on reports
		{Product: "deliveryhub", Env: "test", Scope: "infra", ServerRoles: []string{"ghost"}},
		{Product: "deliveryhub", Env: "test", Scope: "service", Services: []string{"orders"}, ServerRoles: []string{"cdc"}},
	}
	for _, p := range bad {
		if _, err := p.Validate(inv); err == nil {
			t.Errorf("%+v: expected an error", p)
		}
	}
	pl, err := Params{Product: "orderhub", Env: "test", Scope: "all"}.Validate(inv)
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, s := range pl.Steps {
		steps = append(steps, s.Kind+":"+s.Name)
	}
	if strings.Join(steps, " ") != "server_role:otel_reader server_role:debezium service:orderhub_orders" ||
		pl.Params.AdminSecret != "platform--postgresql--shared-test--admin--Password" || pl.ServerVault() != "kv-platform-test-01" {
		t.Fatalf("plan: %v %+v", steps, pl.Params)
	}
	if cov := pl.covering("orderhub_orders"); len(cov) != 2 || len(pl.covering("orders")) != 1 {
		t.Fatalf("covering: %+v", cov)
	}
	pl, err = Params{Product: "deliveryhub", Env: "test", Server: "reports", Scope: "all"}.Validate(inv)
	if err != nil || pl.Server.Name != "reports-test" || len(pl.Steps) != 2 || pl.Steps[1].Name != "stats" {
		t.Fatalf("reports: %+v %v", pl, err)
	}
	pl, _ = Params{Product: "deliveryhub", Env: "test", Scope: "infra", ServerRoles: []string{"cdc"}}.Validate(inv)
	if len(pl.Steps) != 1 || pl.Steps[0].Role != "debezium" {
		t.Fatalf("cdc only: %+v", pl.Steps)
	}
}

func TestServersRun(t *testing.T) {
	inv := inventory(t, serversYAML)
	srv, kv := newFakeServer(), newFakeVault()
	kv.put("kv-platform-test-01", "platform--postgresql--shared-test--admin--Password", "admin-pw")
	m := NewManager(srv, kv, "")

	// A service run before the server roles exist stops before touching anything.
	j := runPlan(t, m, inv, Params{Product: "orderhub", Env: "test", Scope: "service", Services: []string{"orders"}}, "")
	if j.Status != "failed" || !strings.Contains(lines(j), "monitoring server role (otel_reader) is missing") {
		t.Fatalf("%s\n%s", j.Status, lines(j))
	}

	// deliveryhub first: its orders database exists when orderhub's run makes the server roles.
	srv.roles["otel_reader"], srv.roles["debezium"] = "", ""
	j = runPlan(t, m, inv, Params{Product: "deliveryhub", Env: "test", Scope: "service", Services: []string{"orders"}}, "")
	if j.Status != "ok" {
		t.Fatalf("deliveryhub:\n%s", lines(j))
	}
	delete(srv.roles, "otel_reader")
	delete(srv.roles, "debezium")
	srv.calls = nil
	j = runPlan(t, m, inv, Params{Product: "orderhub", Env: "test", Scope: "all"}, "")
	if j.Status != "ok" {
		t.Fatalf("orderhub:\n%s", lines(j))
	}
	calls := strings.Join(srv.calls, "\n")
	for _, want := range []string{
		"server-role otel_reader",
		"grant orders otel_reader connect", // deliveryhub's database, already on the server
		"server-role debezium replication",
		"service orderhub_orders",
		"grant orderhub_orders otel_reader connect",
		"grant orderhub_orders debezium connect,select_tables",
	} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing call %q in:\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "grant orders debezium") {
		t.Error("cdc covers only orderhub_orders")
	}
	if !strings.Contains(lines(j), "wal_level is replica") {
		t.Errorf("no wal_level warning:\n%s", lines(j))
	}
	if kv.secrets["kv-platform-test-01"]["platform--cdc--shared-test--password"] == "" ||
		kv.secrets["kv-orderhub-test-01"]["orderhub-test--orders--ConnectionStrings--DefaultConnection"] == "" {
		t.Fatalf("vaults: %v", kv.secrets)
	}
	if cs := kv.secrets["kv-orderhub-test-01"]["orderhub-test--orders--ConnectionStrings--DefaultConnection"]; !strings.Contains(cs, `Database="orderhub_orders"`) {
		t.Fatalf("connection string: %s", cs)
	}
	if _, ok := kv.secrets["kv-orderhub-test-01"]["platform--otel--postgres--shared-test--password"]; ok {
		t.Fatal("server role passwords go to the server's vault only")
	}
}
