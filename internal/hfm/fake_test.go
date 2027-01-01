package hfm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/run"
)

// Random names on purpose: tests must not carry real cluster or product names.
const testHelmfile = `environments:
  a-tst:
    values:
      - cluster: c1
        tier: test
  a-stage:
    values:
      - cluster: c1
        tier: test
  b-prod:
    values:
      - cluster: c2
        tier: prod
---
repositories:
  - name: oo
    url: https://charts.example.com
releases:
  - name: o2 # standalone
    namespace: logs
    chart: oo/openobserve-standalone
    version: "1.0.0" # pinned
    installed: {{ eq .Environment.Values.tier "test" }}

  - name: o2 # HA
    namespace: logs
    chart: oo/openobserve
    version: 2.0.0
    installed: {{ eq .Environment.Values.tier "prod" }}

  - name: redis-insight
    namespace: monitoring
    chart: "../kustomize/redis-insight/overlay/{{ .Environment.Values.cluster }}"

  - name: ngf
    namespace: gateway
    chart: oci://ghcr.io/acme/charts/gateway
    version: 2.6.7
`

var testEnvs = map[string][2]string{"a-tst": {"c1", "test"}, "a-stage": {"c1", "test"}, "b-prod": {"c2", "prod"}}

func buildOutput(env string) string {
	cluster, tier := testEnvs[env][0], testEnvs[env][1]
	releases := []map[string]any{
		{"name": "o2", "namespace": "logs", "chart": "oo/openobserve-standalone", "version": "1.0.0",
			"installed": tier == "test", "kubeContext": cluster,
			"labels": map[string]string{"name": "o2", "namespace": "logs", "chart": "openobserve-standalone"},
			"values": []string{"base-values/o2.yaml", "tier-values/" + tier + "/o2.yaml", "base-values/o2-secrets.yaml.gotmpl", "cluster-values/none.yaml"}},
		{"name": "o2", "namespace": "logs", "chart": "oo/openobserve", "version": "2.0.0",
			"installed": tier == "prod", "kubeContext": cluster,
			"labels": map[string]string{"name": "o2", "namespace": "logs", "chart": "openobserve"}},
		{"name": "redis-insight", "namespace": "monitoring", "chart": "../kustomize/redis-insight/overlay/" + cluster,
			"installed": true, "kubeContext": cluster,
			"labels": map[string]string{"name": "redis-insight", "namespace": "monitoring", "chart": cluster},
			"values": []string{"/tmp/" + env + ".yaml"}},
		{"name": "ngf", "namespace": "gateway", "chart": "oci://ghcr.io/acme/charts/gateway", "version": "2.6.7",
			"installed": true, "kubeContext": cluster, "labels": map[string]string{"name": "ngf", "namespace": "gateway", "chart": "gateway"}},
	}
	envs := map[string]any{}
	for e, ct := range testEnvs {
		envs[e] = map[string]any{"values": []any{map[string]any{"cluster": ct[0], "tier": ct[1]}}}
	}
	out, _ := yaml.Marshal(map[string]any{"environments": envs,
		"repositories": []map[string]string{{"name": "oo", "url": "https://charts.example.com"}}, "releases": releases})
	return string(out)
}

var diffChanged = []string{
	"Comparing release=redis-insight, chart=..., namespace=monitoring",
	"monitoring, redisinsight, Deployment (apps) has changed:",
	"-        memory: 64Mi",
	"+        memory: 128Mi",
	"",
	"Affected releases are:",
	"  redis-insight (...) UPDATED",
}

var noChanges = []string{"Comparing release=x", "No affected releases"}

type chartRef struct{ chart, version string }

type fakeCli struct {
	mu          sync.Mutex
	calls       [][]string
	diffByEnv   map[string][]string
	applyCode   int
	helmList    map[string][]map[string]any // nil entry: unreachable
	chartValues map[chartRef]string
	chartDeps   map[chartRef][]map[string]string
	contextMap  map[string]string   // rewrites kubeContext values in build output (moves releases)
	replace     map[string]string   // edits the build output, as a changed file would
	buildFail   map[string]bool     // environments whose helmfile build fails
	down        map[string]bool     // kube contexts whose API server does not answer
	crdDiff     map[string][]string // kubectl diff output per kube context; nil: crdDiffChanged
	crdCode     int                 // exit code of kubectl apply
}

// crdDiffChanged is kubectl diff output for one changed and one new CRD.
var crdDiffChanged = []string{
	"diff -u -N /tmp/LIVE-111/apiextensions.k8s.io.v1.CustomResourceDefinition..widgets.example.com /tmp/MERGED-222/apiextensions.k8s.io.v1.CustomResourceDefinition..widgets.example.com",
	"--- /tmp/LIVE-111/apiextensions.k8s.io.v1.CustomResourceDefinition..widgets.example.com\t2026-01-01",
	"+++ /tmp/MERGED-222/apiextensions.k8s.io.v1.CustomResourceDefinition..widgets.example.com\t2026-01-01",
	"@@ -5,7 +5,7 @@",
	"-    bundle-version: v1.5.1",
	"+    bundle-version: v1.7.0",
	"diff -u -N /tmp/LIVE-111/apiextensions.k8s.io.v1.CustomResourceDefinition..gadgets.example.com /tmp/MERGED-222/apiextensions.k8s.io.v1.CustomResourceDefinition..gadgets.example.com",
	"--- /tmp/LIVE-111/apiextensions.k8s.io.v1.CustomResourceDefinition..gadgets.example.com\t2026-01-01",
	"+++ /tmp/MERGED-222/apiextensions.k8s.io.v1.CustomResourceDefinition..gadgets.example.com\t2026-01-01",
	"@@ -0,0 +1,3 @@",
	"+kind: CustomResourceDefinition",
}

const dialTimeout = "Unable to connect to the server: dial tcp 10.0.0.2:6443: i/o timeout"

func newFakeCli() *fakeCli {
	return &fakeCli{diffByEnv: map[string][]string{}, helmList: map[string][]map[string]any{}, down: map[string]bool{},
		chartValues: map[chartRef]string{}, chartDeps: map[chartRef][]map[string]string{}}
}

func argAfter(cmd []string, flag string) string {
	for i, c := range cmd {
		if c == flag && i+1 < len(cmd) {
			return cmd[i+1]
		}
	}
	return ""
}

func has(cmd []string, s string) bool {
	for _, c := range cmd {
		if c == s {
			return true
		}
	}
	return false
}

func prefix(cmd []string, p ...string) bool {
	if len(cmd) < len(p) {
		return false
	}
	for i := range p {
		if cmd[i] != p[i] {
			return false
		}
	}
	return true
}

func jsonText(v any) string { b, _ := json.Marshal(v); return string(b) }

func (f *fakeCli) record(cmd []string) {
	f.mu.Lock()
	f.calls = append(f.calls, append([]string{}, cmd...))
	f.mu.Unlock()
}

func (f *fakeCli) Calls(match func([]string) bool) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, c := range f.calls {
		if match(c) {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeCli) Run(cmd []string, cwd string, timeout time.Duration) run.Result {
	code, out := f.run(cmd)
	return run.Result{Code: code, Stdout: out}
}

func (f *fakeCli) run(cmd []string) (int, string) {
	f.record(cmd)
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case cmd[0] == "helmfile" && has(cmd, "build"):
		if f.buildFail[argAfter(cmd, "-e")] {
			return 1, "Error: replace operation does not apply: doc is missing path"
		}
		out := buildOutput(argAfter(cmd, "-e"))
		for from, to := range f.contextMap {
			out = strings.ReplaceAll(out, "kubeContext: "+from+"\n", "kubeContext: "+to+"\n")
		}
		for from, to := range f.replace {
			out = strings.ReplaceAll(out, from, to)
		}
		return 0, out
	case cmd[0] == "helmfile" && has(cmd, "list"):
		name := ""
		for _, p := range strings.Split(argAfter(cmd, "-l"), ",") {
			if k, v, _ := strings.Cut(p, "="); k == "name" {
				name = v
			}
		}
		ns := "logs"
		if name == "redis-insight" {
			ns = "monitoring"
		}
		if name == "ngf" {
			ns = "gateway"
		}
		return 0, jsonText([]map[string]any{{"name": name, "namespace": ns, "installed": true}})
	case prefix(cmd, "kubectl") && has(cmd, "version"):
		if f.down[argAfter(cmd, "--context")] {
			return 1, dialTimeout
		}
		return 0, "Server Version: v1.30.0"
	case prefix(cmd, "helm", "list"):
		if f.down[argAfter(cmd, "--kube-context")] {
			return 1, "Kubernetes cluster unreachable: " + dialTimeout
		}
		items, ok := f.helmList[argAfter(cmd, "--kube-context")]
		if !ok || items == nil {
			return 1, "Kubernetes cluster unreachable"
		}
		return 0, jsonText(items)
	case prefix(cmd, "helm", "repo", "list"):
		return 0, jsonText([]map[string]string{{"name": "oo", "url": "https://charts.example.com"}})
	case prefix(cmd, "helm", "repo", "update"):
		return 0, "ok"
	case prefix(cmd, "helm", "show", "values"):
		key := chartRef{cmd[3], argAfter(cmd, "--version")}
		v, ok := f.chartValues[key]
		if !ok {
			return 1, "chart not found"
		}
		if strings.HasPrefix(key.chart, "oci://") {
			v = fmt.Sprintf("Pulled: %s:%s\nDigest: sha256:abc\n", key.chart[6:], key.version) + v
		}
		return 0, v
	case prefix(cmd, "helm", "show", "chart"):
		key := chartRef{cmd[3], argAfter(cmd, "--version")}
		deps := f.chartDeps[key]
		if deps == nil {
			deps = []map[string]string{}
		}
		out, _ := yaml.Marshal(map[string]any{"name": key.chart, "appVersion": "app-" + key.version, "dependencies": deps})
		return 0, string(out)
	case prefix(cmd, "helm", "search", "repo"):
		var items []map[string]string
		for _, v := range []string{"0.9.0", "1.0.0", "1.1.0", "1.2.0-rc1", "2.0.0", "2.1.0"} {
			items = append(items, map[string]string{"name": cmd[3], "version": v, "app_version": "x"})
		}
		return 0, jsonText(items)
	}
	return 1, "unexpected"
}

func (f *fakeCli) Stream(cmd []string, cwd string, onLine func(string), onStart func(run.Process)) int {
	f.record(cmd)
	if cmd[0] == "kubectl" {
		f.mu.Lock()
		defer f.mu.Unlock()
		if has(cmd, "apply") {
			onLine("customresourcedefinition.apiextensions.k8s.io/widgets.example.com serverside-applied")
			return f.crdCode
		}
		lines, ok := f.crdDiff[argAfter(cmd, "--context")]
		if !ok {
			lines = crdDiffChanged
		}
		for _, l := range lines {
			onLine(l)
		}
		if len(lines) == 0 {
			return 0
		}
		if strings.HasPrefix(lines[0], "error") {
			return 2
		}
		return 1
	}
	f.mu.Lock()
	down := f.down[testEnvs[argAfter(cmd, "-e")][0]]
	f.mu.Unlock()
	if down { // the real helmfile would hang here for up to a minute
		onLine("Error: " + dialTimeout)
		return 1
	}
	if has(cmd, "apply") {
		onLine("UPDATED RELEASES:")
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.applyCode
	}
	f.mu.Lock()
	lines, ok := f.diffByEnv[argAfter(cmd, "-e")]
	f.mu.Unlock()
	if !ok {
		lines = diffChanged
	}
	changed := false
	for _, l := range lines {
		onLine(l)
		if strings.HasPrefix(l, "Error") {
			return 1
		}
		if strings.Contains(l, " has ") {
			changed = true
		}
	}
	if changed {
		return 2
	}
	return 0
}

// fakeRegistry serves a paged, token-protected tag list for ghcr.io/acme/charts/gateway.
type fakeRegistry struct {
	mu     sync.Mutex
	tags   []string
	status int
}

func newFakeRegistry() *fakeRegistry {
	return &fakeRegistry{tags: []string{"2.6.6", "2.6.7", "latest", "0.0.0-edge", "2.7.0", "artifacthub.io", "3.0.0-rc.1", "2.8.0_build1"}, status: 200}
}

func (r *fakeRegistry) Get(u, token string, timeout time.Duration) (int, http.Header, []byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := http.Header{}
	if strings.HasPrefix(u, "https://ghcr.io/token?") {
		if !strings.Contains(u, "scope=repository%3Aacme%2Fcharts%2Fgateway%3Apull") {
			return 400, h, nil, nil
		}
		return 200, h, []byte(`{"token": "tok"}`), nil
	}
	if token != "tok" {
		h.Set("Www-Authenticate", `Bearer realm="https://ghcr.io/token",service="ghcr.io",scope="repository:acme/charts/gateway:pull"`)
		return 401, h, []byte("{}"), nil
	}
	if r.status != 200 {
		return r.status, h, []byte("{}"), nil
	}
	half := len(r.tags) / 2
	if strings.Contains(u, "last=") {
		return 200, h, []byte(jsonText(map[string]any{"tags": r.tags[half:]})), nil
	}
	h.Set("Link", `</v2/acme/charts/gateway/tags/list?last=x&n=1000>; rel="next"`)
	return 200, h, []byte(jsonText(map[string]any{"tags": r.tags[:half]})), nil
}

type env struct {
	t     *testing.T
	state *HelmfileState
	cli   *fakeCli
	reg   *fakeRegistry
	h     http.Handler
}

func newEnv(t *testing.T) *env {
	t.Helper()
	path := filepath.Join(t.TempDir(), "helmfile.yaml.gotmpl")
	if err := os.WriteFile(path, []byte(testHelmfile), 0o644); err != nil {
		t.Fatal(err)
	}
	cli := newFakeCli()
	state := NewState(path, cli)
	// The user chose the two test environments; b-prod was not asked yet.
	state.Settings = NewSettings(nil, filepath.Join(filepath.Dir(path), "hfm.yaml"))
	writeSettings(t, state, "environments: {a-tst: {test: true, contexts: [c1]}, a-stage: {test: true, contexts: [c1]}}\n")
	if _, err := state.Load(); err != nil {
		t.Fatal(err)
	}
	reg := newFakeRegistry()
	return &env{t: t, state: state, cli: cli, reg: reg,
		h: NewServer(state, cli, Options{Hosts: []string{"127.0.0.1", "localhost", "*.internal"}, Registry: reg})}
}

func writeSettings(t *testing.T, s *HelmfileState, text string) {
	t.Helper()
	if err := os.WriteFile(s.Settings.own.Path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Settings.own.Forget()
}

// settings replaces hfm.yaml, as an editor would.
func (e *env) settings(text string) { e.t.Helper(); writeSettings(e.t, e.state, text) }

type resp struct {
	code int
	body []byte
}

func (r resp) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		t.Fatalf("not a JSON object (%d): %s", r.code, r.body)
	}
	return m
}

func (r resp) list(t *testing.T) []any {
	t.Helper()
	var l []any
	if err := json.Unmarshal(r.body, &l); err != nil {
		t.Fatalf("not a JSON list (%d): %s", r.code, r.body)
	}
	return l
}

// do sends a request; headers default to the API header.
func (e *env) do(method, path string, body any, headers ...string) resp {
	var rd *bytes.Reader
	if body != nil {
		rd = bytes.NewReader([]byte(jsonText(body)))
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, "http://127.0.0.1"+path, rd)
	req.Header.Set("X-HFM", "1")
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "Host" {
			req.Host = headers[i+1]
		} else if headers[i+1] == "" {
			req.Header.Del(headers[i])
		} else {
			req.Header.Set(headers[i], headers[i+1])
		}
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return resp{rec.Code, rec.Body.Bytes()}
}

func (e *env) get(path string) map[string]any  { return e.do("GET", path, nil).json(e.t) }
func (e *env) post(path string, body any) resp { return e.do("POST", path, body) }

func (e *env) wait(id string) map[string]any {
	e.t.Helper()
	for i := 0; i < 400; i++ {
		job := e.get("/api/jobs/" + id)
		if s := job["status"]; s != "pending" && s != "running" {
			return job
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("job did not finish")
	return nil
}

func (e *env) startDiff(targets []Target, intent string) map[string]any {
	e.t.Helper()
	body := map[string]any{"targets": targets}
	if intent != "" {
		body["intent"] = intent
	}
	r := e.post("/api/jobs/diff", body)
	if r.code != 200 {
		e.t.Fatalf("diff: %d %s", r.code, r.body)
	}
	return e.wait(r.json(e.t)["id"].(string))
}

func strs(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func maps(v any) []map[string]any {
	var out []map[string]any
	for _, x := range v.([]any) {
		out = append(out, x.(map[string]any))
	}
	return out
}

func applyCalls(f *fakeCli) [][]string {
	return f.Calls(func(c []string) bool { return has(c, "apply") })
}

func envsOf(calls [][]string) []string {
	var out []string
	for _, c := range calls {
		out = append(out, argAfter(c, "-e"))
	}
	return out
}
