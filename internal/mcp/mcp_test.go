package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/hfm"
	"github.com/ruchany13/kube-palamar/internal/kvm"
	"github.com/ruchany13/kube-palamar/internal/palamar"
)

// Random names on purpose: tests must not carry real cluster or product names.
const helmfile = `environments:
  a-test:
    values:
      - tier: test
        leak: env-value-marker
  b-prod:
    values:
      - tier: prod
---
releases:
  - name: gate
    namespace: gateway
    chart: oci://ghcr.io/acme/charts/gate
    version: 2.0.0
`

var diffLines = []string{
	"gateway, gate, ConfigMap (v1) has changed:",
	"-  DB_PASSWORD: old-marker",
	"+  DB_PASSWORD: new-marker",
	"+  replicas: 3",
	"Affected releases are:",
}

// fakeCLI is helmfile, helm and kubectl. It records every command.
type fakeCLI struct {
	mu    sync.Mutex
	calls []string
	gate  chan struct{} // when set, a diff waits for it
}

func (f *fakeCLI) record(cmd []string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.Join(cmd, " ")
	f.calls = append(f.calls, line)
	return line
}

func (f *fakeCLI) Run(cmd []string, _ string, _ time.Duration) run.Result {
	line := f.record(cmd)
	switch {
	case strings.HasPrefix(line, "helmfile") && strings.Contains(line, " build"):
		cluster := "c1"
		if strings.Contains(line, "b-prod") {
			cluster = "c2"
		}
		return run.Result{Stdout: `environments:
  a-test: {values: [{tier: test, leak: env-value-marker}]}
  b-prod: {values: [{tier: prod}]}
releases:
  - {name: gate, namespace: gateway, chart: "oci://ghcr.io/acme/charts/gate", version: 2.0.0, installed: true, kubeContext: ` + cluster + `, labels: {name: gate}}
`}
	case strings.HasPrefix(line, "helmfile") && strings.Contains(line, " list"):
		return run.Result{Stdout: `[{"name":"gate","namespace":"gateway","installed":true}]`}
	case strings.HasPrefix(line, "helm list"):
		version := "2.0.0"
		if strings.Contains(line, "c2") {
			version = "1.9.0"
		}
		return run.Result{Stdout: `[{"name":"gate","namespace":"gateway","chart":"gate-` + version + `","status":"deployed","revision":"1"}]`}
	}
	return run.Result{Stdout: "ok"}
}

func (f *fakeCLI) Stream(cmd []string, _ string, onLine func(string), _ func(run.Process)) int {
	f.record(cmd)
	if f.gate != nil {
		<-f.gate
	}
	for _, l := range diffLines {
		onLine(l)
	}
	return 2
}

type registry struct{}

func (registry) Get(string, string, time.Duration) (int, http.Header, []byte, error) {
	return 200, http.Header{}, []byte(`{"tags":["2.0.0","2.1.0"]}`), nil
}

// fakeVaults only lists names; any other vault call is a nil dereference and fails the test.
type fakeVaults struct{ kvm.Backend }

func (fakeVaults) VaultInfo(v string) kvm.VaultInfo { return kvm.VaultInfo{Name: v} }
func (fakeVaults) ListSecrets(vault string, _ bool) (float64, []kvm.SecretProps, error) {
	on := true
	names := map[string][]string{
		"kv-test": {"shop-test--web--Db", "shop-test--web--Mail"},
		"kv-prod": {"shop-prod--web--Db"},
	}[vault]
	out := []kvm.SecretProps{}
	for _, n := range names {
		out = append(out, kvm.SecretProps{Name: n, Enabled: &on, Tags: map[string]string{"note": "tag-marker"}})
	}
	return 1, out, nil
}

type env struct {
	t   *testing.T
	cli *fakeCLI
	s   *sdk.ClientSession
}

func newEnv(t *testing.T, diffText bool) *env {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "helmfile.yaml.gotmpl")
	if err := os.WriteFile(path, []byte(helmfile), 0o600); err != nil {
		t.Fatal(err)
	}
	cli := &fakeCLI{}
	tools := []palamar.Tool{
		{Name: "hfm", Title: "hfm", Build: func(hosts []string) (http.Handler, error) {
			st := hfm.NewState(path, cli)
			if _, err := st.Load(); err != nil {
				return nil, err
			}
			return hfm.NewServer(st, cli, hfm.Options{Hosts: hosts, Registry: registry{}}), nil
		}},
		{Name: "kvm", Title: "kvm", Build: func(hosts []string) (http.Handler, error) {
			cfg := kvm.Config{Apps: kvm.Apps{{Name: "shop", Envs: []kvm.EnvVault{{Env: "test", Vault: "kv-test"}, {Env: "prod", Vault: "kv-prod"}}}}, NonProdVaults: []string{"kv-test"}}
			return kvm.NewServer(fakeVaults{}, nil, func() kvm.Config { return cfg }, hosts, nil), nil
		}},
	}
	settings := filepath.Join(dir, "palamar.yaml")
	if err := os.WriteFile(settings, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := palamar.New(tools, palamar.Settings{Store: shared.NewStore(settings)}, []string{"127.0.0.1"})
	p.Wait(5 * time.Second)
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return &env{t: t, cli: cli, s: connect(t, Options{URL: srv.URL + "/", Version: "test", DiffText: diffText})}
}

func connect(t *testing.T, o Options) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	a, b := sdk.NewInMemoryTransports()
	if _, err := New(o).Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	s, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// call runs a tool and returns its whole answer as JSON text, and whether it is an error.
func call(t *testing.T, s *sdk.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	b, _ := json.Marshal(res)
	for _, marker := range []string{"env-value-marker", "tag-marker", "old-marker", "new-marker"} {
		if strings.Contains(string(b), marker) {
			t.Errorf("%s leaks %s: %s", name, marker, b)
		}
	}
	return string(b), res.IsError
}

func (e *env) ok(name string, args map[string]any, out any) {
	e.t.Helper()
	raw, failed := call(e.t, e.s, name, args)
	if failed {
		e.t.Fatalf("%s failed: %s", name, raw)
	}
	var res struct {
		Structured json.RawMessage `json:"structuredContent"`
	}
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		e.t.Fatal(err)
	}
	if err := json.Unmarshal(res.Structured, out); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) fails(name string, args map[string]any, want string) {
	e.t.Helper()
	raw, failed := call(e.t, e.s, name, args)
	if !failed || !strings.Contains(raw, want) {
		e.t.Errorf("%s %v: want an error with %q, got %s", name, args, want, raw)
	}
}

func toolNames(t *testing.T, s *sdk.ClientSession) []string {
	res, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, tool := range res.Tools {
		out = append(out, tool.Name)
	}
	slices.Sort(out)
	return out
}

func TestToolList(t *testing.T) {
	base := []string{"hfm_diff", "hfm_diff_result", "hfm_scan", "hfm_status", "hfm_versions", "kvm_apps", "kvm_compare", "kvm_list_secrets"}
	if got := toolNames(t, connect(t, Options{URL: "http://127.0.0.1:1"})); !slices.Equal(got, base) {
		t.Errorf("tools: %v", got)
	}
	got := toolNames(t, connect(t, Options{URL: "http://127.0.0.1:1", DiffText: true}))
	if len(got) != len(base)+1 || !slices.Contains(got, "hfm_diff_text") {
		t.Errorf("tools with diff text: %v", got)
	}
}

func TestStatusScanAndDiff(t *testing.T) {
	e := newEnv(t, false)
	var st hfmStatusOut
	e.ok("hfm_status", nil, &st)
	if st.Total != 2 || len(st.Clusters) != 0 || st.Releases[0].State != "pending" {
		t.Fatalf("before a scan: %+v", st)
	}

	var scan hfmScanOut
	e.ok("hfm_scan", nil, &scan)
	if scan.Job == "" || scan.States["ok"] != 1 || scan.States["drift"] != 1 {
		t.Fatalf("scan: %+v", scan)
	}
	var res hfmDiffOut
	e.ok("hfm_diff_result", map[string]any{"job": scan.Job}, &res)
	if res.Status != "done" || len(res.Runs) != 2 {
		t.Fatalf("scan result: %+v", res)
	}

	e.ok("hfm_status", map[string]any{"env": "b-prod", "only_problems": true}, &st)
	if len(st.Environments) != 2 || !st.Environments[0].Prod || st.Environments[0].Why != "not chosen yet" || st.ConfirmOff {
		t.Fatalf("tier: test alone must not make a test environment: %+v", st.Environments)
	}
	if st.Total != 1 {
		t.Fatalf("status: %+v", st)
	}
	r := st.Releases[0]
	if r.State != "drift" || r.Deployed != "1.9.0" || !slices.Equal(r.Desired, []string{"2.0.0"}) || !r.Prod ||
		r.Sync != "changes" || r.SyncCounts != "+0 ~1 -0" {
		t.Errorf("release: %+v", r)
	}
	e.fails("hfm_status", map[string]any{"env": "nope"}, "no environment")

	e.ok("hfm_diff", map[string]any{"targets": []map[string]any{{"index": 0, "env": "b-prod"}}}, &res)
	if res.Status != "done" || len(res.Runs) != 1 || res.Runs[0].Summary.Resources[0].Kind != "ConfigMap (v1)" {
		t.Errorf("diff: %+v", res)
	}
	e.fails("hfm_diff", map[string]any{"targets": []any{}}, "1-20")

	e.cli.mu.Lock()
	defer e.cli.mu.Unlock()
	for _, c := range e.cli.calls {
		if strings.Contains(c, " apply") || strings.Contains(c, " sync") || strings.Contains(c, " destroy") {
			t.Errorf("ran %q", c)
		}
	}
}

func TestDiffAnswersWhileTheJobRuns(t *testing.T) {
	old := jobWait
	jobWait = 0
	defer func() { jobWait = old }()
	e := newEnv(t, false)
	e.cli.gate = make(chan struct{})
	var res hfmDiffOut
	e.ok("hfm_diff", map[string]any{"targets": []map[string]any{{"index": 0, "env": "a-test"}}}, &res)
	if res.Status != "pending" && res.Status != "running" {
		t.Errorf("status %q", res.Status)
	}
	close(e.cli.gate)
	jobWait = 5 * time.Second
	e.ok("hfm_diff_result", map[string]any{"job": res.Job}, &res)
	if res.Status != "done" {
		t.Errorf("status %q", res.Status)
	}
}

func TestDiffTextIsMaskedAndPaged(t *testing.T) {
	e := newEnv(t, true)
	var res hfmDiffOut
	e.ok("hfm_diff", map[string]any{"targets": []map[string]any{{"index": 0, "env": "a-test"}}}, &res)
	var out hfmTextOut
	args := map[string]any{"job": res.Job, "run": res.Runs[0].Run}
	e.ok("hfm_diff_text", args, &out)
	if !strings.Contains(out.Text, "+  DB_PASSWORD: [masked]") || !strings.Contains(out.Text, "replicas: 3") {
		t.Errorf("text: %s", out.Text)
	}
	args["offset"] = 3
	e.ok("hfm_diff_text", args, &out)
	if !strings.HasPrefix(out.Text, "+  replicas: 3") {
		t.Errorf("from line 3: %s", out.Text)
	}
}

func TestApplyJobsAreNotReadable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"aa","kind":"apply","status":"done"}`))
	}))
	defer srv.Close()
	s := connect(t, Options{URL: srv.URL, DiffText: true})
	for name, args := range map[string]map[string]any{"hfm_diff_result": {"job": "aa"}, "hfm_diff_text": {"job": "aa", "run": "bb"}} {
		if raw, failed := call(t, s, name, args); !failed || !strings.Contains(raw, "only diff jobs") {
			t.Errorf("%s: %s", name, raw)
		}
	}
}

func TestVersions(t *testing.T) {
	e := newEnv(t, false)
	var out hfmVersionsOut
	e.ok("hfm_versions", nil, &out)
	if len(out.Releases) != 0 || !slices.Equal(out.Unchecked, []string{"gate"}) {
		t.Errorf("before a check: %+v", out)
	}
	e.ok("hfm_versions", map[string]any{"check": true}, &out)
	if len(out.Releases) != 1 || out.Releases[0].Latest == nil || *out.Releases[0].Latest != "2.1.0" {
		t.Errorf("after a check: %+v", out)
	}
}

func TestSecretNames(t *testing.T) {
	e := newEnv(t, false)
	var apps kvmAppsOut
	e.ok("kvm_apps", nil, &apps)
	if len(apps.Apps) != 1 || apps.Apps[0].Envs[1].Vault != "kv-prod" {
		t.Errorf("apps: %+v", apps)
	}
	var cmp kvmCompareOut
	e.ok("kvm_compare", map[string]any{"app": "shop", "base": "test"}, &cmp)
	if cmp.Naming.Template != "{app}-{env}--{scope}--{key}" {
		t.Fatalf("naming: %+v", cmp.Naming)
	}
	if len(cmp.Rows) != 1 || cmp.Rows[0].Key != "web--Mail" || cmp.Rows[0].Cells["prod"] != "missing" {
		t.Errorf("differences: %+v", cmp)
	}
	e.ok("kvm_compare", map[string]any{"app": "shop", "base": "test", "all": true}, &cmp)
	if len(cmp.Rows) != 2 {
		t.Errorf("all: %+v", cmp)
	}
	var list kvmListOut
	e.ok("kvm_list_secrets", map[string]any{"vault": "kv-test", "search": "mail"}, &list)
	if list.Naming == nil || list.Naming.Regex != "" || list.Naming.Template == "" {
		t.Fatalf("naming: %+v", list.Naming)
	}
	if list.Total != 1 || list.Secrets[0].Name != "shop-test--web--Mail" || list.Prod {
		t.Errorf("list: %+v", list)
	}
	for _, v := range []string{"someone-elses-vault", "kv-test/secrets/x", "..", ""} {
		e.fails("kvm_list_secrets", map[string]any{"vault": v}, "not in palamar's settings")
	}
}

// Everything that writes or returns a value must stay out of reach, also through a crafted argument.
func TestRoutesOutOfReach(t *testing.T) {
	c := newClient("http://127.0.0.1:1", modules())
	for _, r := range []string{
		"POST /hfm/api/jobs/apply", "POST /hfm/api/versions/apply", "POST /hfm/api/versions/values-diff", "POST /hfm/api/reload",
		"POST /hfm/api/jobs/aa/cancel", "GET /hfm/api/jobs/..", "GET /hfm/api/jobs/aa/runs/..", "GET /hfm/api/jobs/a%2Fb",
		"GET /hfm/api/jobs/aa?x", "GET /hfm/api/jobs/",
		"GET /kvm/api/vaults/v/secrets/n", "GET /kvm/api/vaults/v/secrets/n/value", "PUT /kvm/api/vaults/v/secrets/n",
		"PATCH /kvm/api/vaults/v/secrets/n", "DELETE /kvm/api/vaults/v/secrets/n", "POST /kvm/api/vaults/v/bulk",
		"POST /kvm/api/vaults/v/force-sync", "DELETE /kvm/api/vaults/v/deleted/n", "PUT /kvm/api/settings",
		"GET /pgp/api/jobs/aa/credentials", "POST /pgp/api/jobs", "PUT /_palamar/api/settings",
	} {
		method, path, _ := strings.Cut(r, " ")
		if err := c.call(context.Background(), method, path, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "not available over MCP") {
			t.Errorf("%s: %v", r, err)
		}
	}
	if !c.allowed("GET", "/hfm/api/jobs/0a1b2c3d4e") {
		t.Error("a job must be readable")
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	followed := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			followed = true
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	if raw, failed := call(t, connect(t, Options{URL: srv.URL}), "kvm_apps", nil); !failed || followed {
		t.Errorf("followed %v: %s", followed, raw)
	}
}

func TestPalamarNotRunning(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	if raw, failed := call(t, connect(t, Options{URL: srv.URL}), "hfm_status", nil); !failed || !strings.Contains(raw, "palamar start") {
		t.Errorf("got %s", raw)
	}
}
