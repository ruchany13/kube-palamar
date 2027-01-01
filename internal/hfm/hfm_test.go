package hfm

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

func eq(t *testing.T, got, want any, what string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: got %#v, want %#v", what, got, want)
	}
}

// ---- state ----------------------------------------------------------------
func TestDefinitionsAndInstallations(t *testing.T) {
	e := newEnv(t)
	snap, _ := e.state.Current()
	defs := snap.Definitions
	eq(t, len(defs), 4, "definitions")
	eq(t, *defs[0].Comment, "standalone", "comment 0")
	eq(t, *defs[1].Comment, "HA", "comment 1")
	eq(t, defs[0].ActiveEnvs, []string{"a-tst", "a-stage"}, "active envs")
	eq(t, defs[0].Kind, "helm", "kind 0")
	eq(t, defs[2].Kind, "kustomize", "kind 2")
	if !strings.Contains(defs[0].InstalledExpr, `eq .Environment.Values.tier "test"`) {
		t.Fatal(defs[0].InstalledExpr)
	}
	// a-tst and a-stage share cluster c1: one real installation.
	insts := map[string]*Installation{}
	for _, i := range defs[2].Installations {
		insts[i.Context] = i
	}
	eq(t, insts["c1"].Envs, []string{"a-tst", "a-stage"}, "c1 envs")
	eq(t, insts["c1"].Prod, false, "c1 prod")
	eq(t, insts["c2"].Prod, true, "c2 prod")
}

func TestTestEnvsSkipProdConfirmation(t *testing.T) {
	e := newEnv(t)
	e.state.TestRule = func() TestRule { return NewTestRule(shared.Helmfile{TestEnvs: []string{"b-prod"}}) }
	snap, err := e.state.Load()
	if err != nil {
		t.Fatal(err)
	}
	if snap.IsProd("b-prod") {
		t.Fatal("test_envs must win over tier")
	}
	if snap.IsProd("a-tst") || !snap.IsProd("other") {
		t.Fatal("tier: test still counts, and an unknown env is prod")
	}
}

func TestSelectorDisambiguatesSameName(t *testing.T) {
	e := newEnv(t)
	_, sel, err := e.state.Target(0, "a-tst")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, sel, "name=o2,namespace=logs,chart=openobserve-standalone", "selector")
	if _, _, err := e.state.Target(1, "a-tst"); err == nil {
		t.Fatal("installed=false must fail")
	}
	snap, _ := e.state.Current()
	releases := snap.Rendered["a-tst"]
	releases[1].Labels["chart"] = "openobserve-standalone"
	if _, err := selectorFor(releases[0], releases); err == nil {
		t.Fatal("ambiguous selector must fail")
	}
}

func TestReleaseBlocksAndVersionLine(t *testing.T) {
	blocks, err := ReleaseBlocks(testHelmfile)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, len(blocks), 4, "blocks")
	lines := strings.Split(testHelmfile, "\n")
	if !strings.HasPrefix(strings.TrimSpace(lines[blocks[0].VersionLine]), `version: "1.0.0"`) {
		t.Fatal(lines[blocks[0].VersionLine])
	}
	eq(t, blocks[2].VersionLine, -1, "no version line")
}

func TestEnvironmentNamesKeepFileOrder(t *testing.T) {
	names, err := EnvironmentNames("environments:\n  zeta: {}\n  alpha: {}\n  mid: {}\n---\nreleases: []\n")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, names, []string{"zeta", "alpha", "mid"}, "order")
}

// ---- helpers --------------------------------------------------------------
func TestParseDiffAndVersions(t *testing.T) {
	body, summary := ParseDiff(diffChanged)
	eq(t, summary["changed"], 1, "changed")
	eq(t, summary["added"], 0, "added")
	if !strings.HasPrefix(body[0], "monitoring, redisinsight") {
		t.Fatal(body)
	}
	for _, l := range body {
		if strings.Contains(l, "Affected") {
			t.Fatal("footer captured")
		}
	}
	var avail []VersionInfo
	for _, v := range []string{"2.1.0", "2.0.0", "1.2.0-rc1", "1.1.0", "1.0.0"} {
		avail = append(avail, VersionInfo{Version: v})
	}
	s := SummarizeVersions("1.0.0", avail)
	var newer []string
	for _, v := range s.Newer {
		newer = append(newer, v.Version)
	}
	eq(t, newer, []string{"2.1.0", "2.0.0", "1.1.0"}, "newer")
	if !s.Major {
		t.Fatal("major expected")
	}
	if CompareVersions("1.10.0", "1.9.9") <= 0 {
		t.Fatal("1.10.0 > 1.9.9")
	}
}

func TestSplitChart(t *testing.T) {
	check := func(chart, expected, name, version string) {
		t.Helper()
		n, v := SplitChart(chart, expected)
		eq(t, [2]string{n, v}, [2]string{name, version}, chart)
	}
	check("apisix-2.18.2", "apisix", "apisix", "2.18.2")
	check("opentelemetry-collector-0.178.1", "", "opentelemetry-collector", "0.178.1")
	check("ama-metrics-7.4.1-hotfix-7-4-1", "", "ama-metrics", "7.4.1-hotfix-7-4-1")
	check("openobserve-standalone-1.1.0-rc.1", "openobserve-standalone", "openobserve-standalone", "1.1.0-rc.1")
}

// ---- api ------------------------------------------------------------------
func TestCrossSiteRequestsBlockedAndHosts(t *testing.T) {
	e := newEnv(t)
	eq(t, e.do("GET", "/api/state", nil, "X-HFM", "").code, 403, "no header")
	eq(t, e.do("GET", "/api/state", nil, "Origin", "https://evil.example").code, 403, "foreign origin")
	eq(t, e.do("GET", "/api/state", nil, "Origin", "http://127.0.0.1").code, 200, "same origin")
	eq(t, e.do("GET", "/api/state", nil, "Host", "hfm.example.internal:8766", "Origin", "http://hfm.example.internal:8766").code, 200, "internal alias")
	eq(t, e.do("GET", "/api/state", nil, "Host", "attacker.example").code, 400, "DNS rebinding host")
	r := e.do("GET", "/", nil, "X-HFM", "")
	eq(t, r.code, 200, "index without header")
	if !strings.Contains(string(r.body), "Helmfile Manager") {
		t.Fatal("index.html not served")
	}
	eq(t, e.do("GET", "/static/app.js", nil).code, 200, "static")
	eq(t, e.do("GET", "/kit/base.css", nil).code, 200, "kit")
}

func TestDiffDedupAndTestApply(t *testing.T) {
	e := newEnv(t)
	job := e.startDiff([]Target{{2, "a-tst"}, {2, "a-stage"}}, "apply")
	eq(t, job["status"], "done", "status")
	insts, groups := maps(job["installations"]), maps(job["groups"])
	eq(t, len(insts), 1, "installations")
	eq(t, insts[0]["status"], "changes", "inst status")
	eq(t, len(groups), 1, "groups")
	eq(t, strs(groups[0]["envs"]), []string{"a-tst", "a-stage"}, "group envs")
	r := e.post("/api/jobs/apply", map[string]any{"diff_job": job["id"], "runs": groups[0]["runs"]})
	eq(t, r.code, 200, string(r.body))
	applied := e.wait(r.json(t)["id"].(string))
	eq(t, applied["status"], "done", "apply status")
	eq(t, len(applied["runs"].([]any)), 1, "apply runs")
	calls := applyCalls(e.cli)
	eq(t, len(calls), 1, "apply calls")
	if !has(calls[0], "name=redis-insight,namespace=monitoring,chart=c1") {
		t.Fatal(calls[0])
	}
}

func TestHelmJobsReuseRepoIndex(t *testing.T) {
	e := newEnv(t)
	diff := e.startDiff([]Target{{0, "a-tst"}}, "")
	eq(t, diff["status"], "done", "diff")
	r := e.post("/api/jobs/apply", map[string]any{"diff_job": diff["id"], "runs": []any{maps(diff["runs"])[0]["id"]}})
	eq(t, r.code, 200, string(r.body))
	eq(t, e.wait(r.json(t)["id"].(string))["status"], "done", "apply")
	e.cli.helmList = map[string][]map[string]any{"c1": {}, "c2": {}}
	e.scan(map[string]any{})
	eq(t, len(e.cli.Calls(func(c []string) bool { return prefix(c, "helm", "repo", "update") })), 0, "jobs reuse index")
}

func groupsWithLabel(job map[string]any, label string, want bool) []map[string]any {
	var out []map[string]any
	for _, g := range maps(job["groups"]) {
		if (g["label"] == label) == want {
			out = append(out, g)
		}
	}
	return out
}

func concat(a, b any) []any { return append(append([]any{}, a.([]any)...), b.([]any)...) }

func TestDivergentDiffsShownSeparatelyAndSelectedEnvApplies(t *testing.T) {
	e := newEnv(t)
	e.cli.diffByEnv["a-stage"] = append(append([]string{}, diffChanged[:2]...), "+        memory: 256Mi")
	job := e.startDiff([]Target{{2, "a-tst"}, {2, "a-stage"}, {0, "a-tst"}}, "")
	for _, i := range maps(job["installations"]) {
		if i["label"] == "redis-insight" {
			eq(t, i["status"], "conflict", "redis status")
		}
	}
	redis := groupsWithLabel(job, "redis-insight", true)
	eq(t, [][]string{strs(redis[0]["envs"]), strs(redis[1]["envs"])}, [][]string{{"a-tst"}, {"a-stage"}}, "redis groups")
	o2 := groupsWithLabel(job, "redis-insight", false)[0]

	r := e.post("/api/jobs/apply", map[string]any{"diff_job": job["id"], "runs": concat(redis[0]["runs"], redis[1]["runs"])})
	eq(t, r.code, 400, "two diffs on one installation")
	if !strings.Contains(r.json(t)["detail"].(string), "single env diff") {
		t.Fatal(string(r.body))
	}
	eq(t, len(applyCalls(e.cli)), 0, "no apply")

	r = e.post("/api/jobs/apply", map[string]any{"diff_job": job["id"], "runs": concat(redis[1]["runs"], o2["runs"])})
	eq(t, r.code, 200, string(r.body))
	applied := e.wait(r.json(t)["id"].(string))
	eq(t, applied["status"], "done", "status")
	var envs []string
	for _, x := range maps(applied["runs"]) {
		envs = append(envs, x["env"].(string))
	}
	eq(t, envs, []string{"a-stage", "a-tst"}, "apply run envs")
	eq(t, envsOf(applyCalls(e.cli)), []string{"a-stage", "a-tst"}, "apply call envs")
}

func TestConflictedInstallationDoesNotShareCardWithOtherCluster(t *testing.T) {
	e := newEnv(t)
	e.cli.diffByEnv["a-stage"] = append(append([]string{}, diffChanged[:2]...), "+        memory: 256Mi")
	job := e.startDiff([]Target{{2, "a-tst"}, {2, "a-stage"}, {2, "b-prod"}}, "")
	groups := maps(job["groups"])
	var envs [][]string
	for _, g := range groups {
		envs = append(envs, strs(g["envs"]))
		eq(t, len(g["installations"].([]any)), 1, "one installation per card")
	}
	eq(t, envs, [][]string{{"a-tst"}, {"a-stage"}, {"b-prod"}}, "cards")
	r := e.do("POST", "/api/jobs/apply", map[string]any{"diff_job": job["id"], "runs": concat(groups[1]["runs"], groups[2]["runs"])},
		"X-HFM-Confirm", "PROD")
	eq(t, r.code, 200, string(r.body))
	eq(t, e.wait(r.json(t)["id"].(string))["status"], "done", "status")
	eq(t, envsOf(applyCalls(e.cli)), []string{"a-stage", "b-prod"}, "apply envs")
}

func TestProdApplyRequiresConfirm(t *testing.T) {
	e := newEnv(t)
	job := e.startDiff([]Target{{2, "b-prod"}}, "")
	body := map[string]any{"diff_job": job["id"], "runs": maps(job["groups"])[0]["runs"]}
	eq(t, e.post("/api/jobs/apply", body).code, 428, "needs confirm")
	eq(t, len(applyCalls(e.cli)), 0, "no apply")
	r := e.do("POST", "/api/jobs/apply", body, "X-HFM-Confirm", "PROD")
	eq(t, r.code, 200, string(r.body))
	eq(t, e.wait(r.json(t)["id"].(string))["status"], "done", "status")
}

func TestNoChangeInstallationNotApplicable(t *testing.T) {
	e := newEnv(t)
	e.cli.diffByEnv["a-tst"] = []string{"Comparing release=redis-insight", "No affected releases"}
	job := e.startDiff([]Target{{2, "a-tst"}}, "")
	eq(t, maps(job["installations"])[0]["status"], "no_changes", "status")
	r := e.post("/api/jobs/apply", map[string]any{"diff_job": job["id"], "runs": maps(job["groups"])[0]["runs"]})
	eq(t, r.code, 400, "not applicable")
}

func TestFailedApplyStopsRemaining(t *testing.T) {
	e := newEnv(t)
	e.cli.applyCode = 1
	job := e.startDiff([]Target{{2, "a-tst"}, {0, "a-tst"}}, "")
	var ids []any
	for _, r := range maps(job["runs"]) {
		ids = append(ids, r["id"])
	}
	r := e.post("/api/jobs/apply", map[string]any{"diff_job": job["id"], "runs": ids})
	applied := e.wait(r.json(t)["id"].(string))
	eq(t, applied["status"], "error", "status")
	var statuses []string
	for _, x := range maps(applied["runs"]) {
		statuses = append(statuses, x["status"].(string))
	}
	eq(t, statuses, []string{"error", "skipped"}, "run statuses")
}

func change(index int, from, to string) map[string]any {
	return map[string]any{"changes": []map[string]any{{"index": index, "from": from, "to": to}}}
}

func TestVersionCheckAndWrite(t *testing.T) {
	e := newEnv(t)
	var idx []int
	for _, c := range maps(e.get("/api/versions")["candidates"]) {
		idx = append(idx, int(c["index"].(float64)))
	}
	eq(t, idx, []int{0, 1, 3}, "candidates (kustomize excluded, OCI included)")
	eq(t, e.post("/api/versions/apply", change(0, "1.0.0", "1.1.0")).code, 400, "not checked yet")
	res := e.post("/api/versions/check", map[string]any{"indexes": []int{0}}).list(t)
	eq(t, len(e.cli.Calls(func(c []string) bool { return prefix(c, "helm", "repo", "update") })), 1, "version check refreshes repo")
	row := res[0].(map[string]any)
	eq(t, row["status"], "update", "status")
	eq(t, row["latest"], "2.1.0", "latest")
	eq(t, e.post("/api/versions/apply", change(0, "1.0.0", "9.9.9")).code, 400, "not offered")
	r := e.post("/api/versions/apply", change(0, "1.0.0", "1.1.0"))
	eq(t, r.code, 200, string(r.body))
	data, _ := os.ReadFile(e.state.Path())
	text := string(data)
	if !strings.Contains(text, "    version: \"1.1.0\" # pinned\n") || !strings.Contains(text, "    version: 2.0.0\n") {
		t.Fatal(text)
	}
	eq(t, strings.Replace(text, `"1.1.0"`, `"1.0.0"`, 1), testHelmfile, "only the version changed")
}

func TestVersionWriteRefusesChangedFile(t *testing.T) {
	e := newEnv(t)
	e.post("/api/versions/check", map[string]any{"indexes": []int{0}})
	_ = os.WriteFile(e.state.Path(), []byte(testHelmfile+"\n# edited\n"), 0o644)
	eq(t, e.post("/api/versions/apply", change(0, "1.0.0", "1.1.0")).code, 409, "changed on disk")
	data, _ := os.ReadFile(e.state.Path())
	if !strings.HasSuffix(string(data), "# edited\n") {
		t.Fatal("file was overwritten")
	}
}

func defsOf(t *testing.T, r map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for k, v := range r["definitions"].(map[string]any) {
		out[k] = v.(map[string]any)
	}
	return out
}

func TestLiveStatusShowsClusterDrift(t *testing.T) {
	e := newEnv(t)
	e.cli.helmList = map[string][]map[string]any{
		"c1": {{"name": "o2", "namespace": "logs", "chart": "openobserve-standalone-0.9.0", "status": "deployed", "revision": "3"},
			{"name": "redis-insight", "namespace": "monitoring", "chart": "c1-1.0.0", "status": "deployed", "revision": "5"}},
		"c2": {{"name": "o2", "namespace": "logs", "chart": "openobserve-2.0.0", "status": "deployed", "revision": "1"},
			{"name": "redis-insight", "namespace": "monitoring", "chart": "c2-1.0.0", "status": "failed", "revision": "2"}},
	}
	eq(t, defsOf(t, e.get("/api/live"))["0"]["state"], "pending", "before scan")
	rep := defsOf(t, e.post("/api/live/refresh", map[string]any{}).json(t))
	o2s, o2ha, redis := rep["0"], rep["1"], rep["2"]
	inst0 := maps(o2s["installations"])[0]
	eq(t, o2s["state"], "drift", "o2 standalone")
	eq(t, inst0["deployed"], "0.9.0", "deployed")
	eq(t, strs(inst0["desired"]), []string{"1.0.0"}, "desired")
	eq(t, o2ha["state"], "ok", "o2 HA")
	eq(t, strs(o2ha["deployed_versions"]), []string{"2.0.0"}, "deployed versions")
	byCtx := map[string]any{}
	for _, i := range maps(redis["installations"]) {
		byCtx[i["context"].(string)] = i["state"]
	}
	eq(t, byCtx, map[string]any{"c1": "unknown", "c2": "failed"}, "redis states")
	eq(t, redis["state"], "failed", "redis state")

	e.cli.mu.Lock()
	e.cli.helmList["c2"] = nil
	e.cli.mu.Unlock()
	rep2 := e.post("/api/live/refresh", map[string]any{"contexts": []string{"c2"}}).json(t)
	if rep2["contexts"].(map[string]any)["c2"].(map[string]any)["error"] == nil {
		t.Fatal("c2 error expected")
	}
	defs := defsOf(t, rep2)
	eq(t, defs["1"]["state"], "unreachable", "c2 unreachable")
	eq(t, defs["0"]["state"], "drift", "c1 cache kept")
}

func TestVersionWriteMarksClustersOutOfSync(t *testing.T) {
	e := newEnv(t)
	e.cli.helmList = map[string][]map[string]any{
		"c1": {{"name": "o2", "namespace": "logs", "chart": "openobserve-standalone-1.0.0", "status": "deployed"}},
		"c2": {},
	}
	eq(t, defsOf(t, e.post("/api/live/refresh", map[string]any{}).json(t))["0"]["state"], "ok", "in sync")
	e.post("/api/versions/check", map[string]any{"indexes": []int{0}})
	r := e.post("/api/versions/apply", change(0, "1.0.0", "1.1.0"))
	eq(t, r.code, 200, string(r.body))
	// build output of the fake is static, so emulate the re-rendered version
	snap, _ := e.state.Current()
	v := "1.1.0"
	for _, rel := range snap.Rendered {
		rel[0].Version = &v
	}
	live := defsOf(t, e.get("/api/live"))
	inst := maps(live["0"]["installations"])[0]
	eq(t, live["0"]["state"], "drift", "drift after write")
	eq(t, inst["deployed"], "1.0.0", "deployed")
	eq(t, strs(inst["desired"]), []string{"1.1.0"}, "desired")
	eq(t, live["2"]["state"], "missing", "redis-insight missing on c2")
}

// ---- sync scan ----------------------------------------------------------------
func (e *env) scan(body map[string]any) map[string]any {
	e.t.Helper()
	rep := e.post("/api/live/refresh", body).json(e.t)
	id, ok := rep["scan_job"].(string)
	if !ok {
		e.t.Fatalf("no scan job: %v", rep)
	}
	e.wait(id)
	return e.get("/api/live")
}

func syncOf(live map[string]any, inst string) map[string]any {
	return live["sync"].(map[string]any)[inst].(map[string]any)
}

func diffCalls(f *fakeCli) [][]string {
	return f.Calls(func(c []string) bool { return c[0] == "helmfile" && has(c, "diff") })
}

func TestRescanRunsHelmfileDiffAndMarksChanges(t *testing.T) {
	e := newEnv(t)
	e.cli.helmList = map[string][]map[string]any{"c1": {}, "c2": {}}
	e.cli.diffByEnv = map[string][]string{"a-tst": noChanges, "a-stage": diffChanged, "b-prod": noChanges}
	live := e.scan(map[string]any{})
	eq(t, live["scan_job"], nil, "scan finished")
	// Shared installation (a-tst + a-stage on c1): one env with changes is enough to be out of sync.
	s := syncOf(live, "0:c1/logs/o2")
	eq(t, s["status"], "changes", "status")
	eq(t, strs(s["envs"]), []string{"a-stage"}, "envs")
	eq(t, s["summary"].(map[string]any)["changed"], 1.0, "summary")
	eq(t, syncOf(live, "1:c2/logs/o2")["status"], "no_changes", "o2 HA")
	eq(t, syncOf(live, "2:c2/monitoring/redis-insight")["status"], "no_changes", "redis c2")
	diffs := diffCalls(e.cli)
	eq(t, len(diffs), 9, "every active env target")
	for _, c := range diffs {
		if !has(c, "--detailed-exitcode") {
			t.Fatal(c)
		}
	}
	eq(t, e.do("GET", "/api/jobs", nil).list(t)[0].(map[string]any)["intent"], "scan", "scan job listed")

	// A later manual diff replaces the scan result for that installation.
	e.cli.mu.Lock()
	e.cli.diffByEnv["a-stage"] = noChanges
	e.cli.mu.Unlock()
	e.startDiff([]Target{{0, "a-tst"}, {0, "a-stage"}}, "")
	eq(t, syncOf(e.get("/api/live"), "0:c1/logs/o2")["status"], "no_changes", "manual diff wins")

	// Scoped rescan only diffs installations on the given cluster; other results are kept.
	e.cli.mu.Lock()
	e.cli.diffByEnv["b-prod"] = []string{"Error: cluster unreachable"}
	e.cli.mu.Unlock()
	before := len(diffCalls(e.cli))
	live = e.scan(map[string]any{"contexts": []string{"c2"}})
	eq(t, len(diffCalls(e.cli))-before, 3, "o2 HA, redis-insight, ngf")
	eq(t, syncOf(live, "1:c2/logs/o2")["status"], "error", "c2 error")
	eq(t, syncOf(live, "0:c1/logs/o2")["status"], "no_changes", "c1 kept")
}

func TestApplyMarksInstallationInSync(t *testing.T) {
	e := newEnv(t)
	e.cli.helmList = map[string][]map[string]any{"c1": {}, "c2": {}}
	e.cli.diffByEnv = map[string][]string{"a-tst": diffChanged, "a-stage": diffChanged, "b-prod": noChanges}
	eq(t, syncOf(e.scan(map[string]any{}), "2:c1/monitoring/redis-insight")["status"], "changes", "after scan")
	diff := e.startDiff([]Target{{2, "a-tst"}}, "")
	r := e.post("/api/jobs/apply", map[string]any{"diff_job": diff["id"], "runs": []any{maps(diff["runs"])[0]["id"]}})
	e.wait(r.json(t)["id"].(string))
	eq(t, syncOf(e.get("/api/live"), "2:c1/monitoring/redis-insight")["status"], "applied", "after apply")
}

func TestScanRunsBesideUserJobs(t *testing.T) {
	e := newEnv(t)
	jobs := NewJobManager(e.state, e.cli, func() int { return 4 })
	jobs.jobs["s"] = &Job{ID: "s", Kind: "diff", Intent: "scan", Status: "running"}
	jobs.order = append(jobs.order, "s")
	if _, err := jobs.StartScan(nil); err == nil || !strings.Contains(err.Error(), "sync scan is already running") {
		t.Fatalf("got %v", err)
	}
	if _, err := jobs.create("diff", "diff", nil, nil); err != nil {
		t.Fatal("a user diff is allowed while a scan runs:", err)
	}
	if _, err := jobs.create("diff", "apply", nil, nil); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("got %v", err)
	}
}

// ---- values diff ------------------------------------------------------------
func yamlMap(s string) map[string]any {
	var v any
	_ = yaml.Unmarshal([]byte(s), &v)
	return normalize(v).(map[string]any)
}

const oldDefaults = `
image: {repository: o2, tag: "1.0"}
replicas: 1
resources: {}
podAnnotations: {}
auth: {enabled: true, legacyMode: basic}
service: {type: ClusterIP, port: 80}
plugins: [a, b]
oldFeature: {x: 1, y: 2}
extra: {labels: {}}
`

const newDefaults = `
image: {repository: o2, tag: "2.0"}
replicas: 2
resources: {}
auth: {enabled: true, mode: basic}
service: {type: LoadBalancer, port: 80}
plugins: [a, b, c]
metrics: {enabled: false, port: 9090}
extra: {labels: {}}
`

func byPath(items any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, i := range items.([]map[string]any) {
		out[i["path"].(string)] = i
	}
	return out
}

func pathSet(items any) map[string]bool {
	out := map[string]bool{}
	for p := range byPath(items) {
		out[p] = true
	}
	return out
}

func set(paths ...string) map[string]bool {
	out := map[string]bool{}
	for _, p := range paths {
		out[p] = true
	}
	return out
}

func TestClassifyCategories(t *testing.T) {
	sources := []Source{
		{File: "base.yaml", Envs: []string{"a", "b"}, Values: yamlMap(`
replicas: 2                          # default changed, override now redundant
service: {type: NodePort}            # default changed, override still differs
auth: {legacyMode: token}            # removed in new version (renamed to auth.mode)
resources: {limits: {cpu: "1"}}      # free-form map -> fine
podAnnotations: {team: x}            # free-form parent removed
extra: {labels: {a: b}}              # free-form, kept
imagee: {tag: typo}                  # never existed
redis: {enabled: true}               # subchart
global: {storageClass: fast}         # shared with subcharts
`)},
		{File: "prod.yaml", Envs: []string{"b"}, Values: yamlMap("replicas: 3")},
	}
	r := Classify(yamlMap(oldDefaults), yamlMap(newDefaults), sources, []string{"redis"})

	removed := byPath(r["removed_overrides"])
	eq(t, pathSet(r["removed_overrides"]), set("auth.legacyMode", "podAnnotations.team"), "removed overrides")
	eq(t, removed["auth.legacyMode"]["old"], "basic", "old value")
	eq(t, removed["auth.legacyMode"]["hints"], []string{"auth.mode"}, "hints")
	eq(t, removed["podAnnotations.team"]["removed_parent"], "podAnnotations", "removed parent")

	changed := byPath(r["override_changed"])
	eq(t, pathSet(r["override_changed"]), set("replicas", "service.type"), "override changed")
	eq(t, changed["replicas"]["old"], int64(1), "replicas old")
	eq(t, changed["replicas"]["new"], int64(2), "replicas new")
	var files []string
	for _, s := range changed["replicas"]["overrides"].([]override) {
		files = append(files, s.File)
	}
	eq(t, files, []string{"base.yaml", "prod.yaml"}, "override files")
	eq(t, changed["replicas"]["redundant"], false, "prod.yaml still sets 3")
	eq(t, changed["service.type"]["redundant"], false, "service.type redundant")

	eq(t, pathSet(r["changed_defaults"]), set("image.tag", "plugins"), "inherited default changes only")

	added := byPath(r["added"])
	eq(t, pathSet(r["added"]), set("auth.mode", "metrics"), "added")
	eq(t, added["metrics"]["leaves"], 2, "metrics leaves")
	eq(t, added["metrics"]["new"], map[string]any{"enabled": false, "port": int64(9090)}, "metrics value")
	eq(t, added["auth.mode"]["under_override"], true, "auth.mode under override")
	eq(t, added["metrics"]["under_override"], false, "metrics not under override")
	eq(t, r["added"].([]map[string]any)[0]["path"], "auth.mode", "under override listed first")

	eq(t, pathSet(r["removed"]), set("oldFeature"), "removed unused")
	eq(t, byPath(r["removed"])["oldFeature"]["leaves"], 2, "oldFeature leaves")

	var unknown []string
	for _, i := range r["unknown_overrides"].([]map[string]any) {
		unknown = append(unknown, i["path"].(string))
	}
	eq(t, unknown, []string{"imagee"}, "grouped at the first unknown key")
	eq(t, pathSet(r["subchart_overrides"]), set("redis", "global"), "subchart overrides")
	eq(t, byPath(r["subchart_overrides"])["redis"]["overrides"].([]override)[0].Value, map[string]any{"enabled": true}, "redis value")
}

func TestClassifyRedundantAndNewParameter(t *testing.T) {
	sources := []Source{{File: "f", Envs: []string{"a"}, Values: yamlMap("replicas: 2\nmetrics: {port: 9090}")}}
	r := Classify(yamlMap(oldDefaults), yamlMap(newDefaults), sources, nil)
	changed := byPath(r["override_changed"])
	eq(t, changed["replicas"]["redundant"], true, "replicas redundant")
	// metrics.port did not exist before: the override starts taking effect.
	eq(t, changed["metrics.port"]["old_missing"], true, "old missing")
	eq(t, changed["metrics.port"]["redundant"], true, "redundant")
	if pathSet(r["unknown_overrides"])["metrics"] {
		t.Fatal("metrics is not unknown")
	}
}

func TestClassifyEmptyMapOverrideDoesNotMaskDefaultChange(t *testing.T) {
	r := Classify(yamlMap(oldDefaults), yamlMap(newDefaults), []Source{{File: "f", Envs: []string{"a"}, Values: yamlMap("image: {}")}}, nil)
	if !pathSet(r["changed_defaults"])["image.tag"] {
		t.Fatal(r["changed_defaults"])
	}
}

func TestClassifyReshapedKeysReportedOnce(t *testing.T) {
	r := Classify(yamlMap(`securityContext: {}
probe: {path: /, port: 80}`), yamlMap(`securityContext: {runAsNonRoot: true, capabilities: {drop: [ALL]}}
probe: default`), nil, nil)
	eq(t, pathSet(r["changed_defaults"]), set("securityContext", "probe"), "reshaped")
	eq(t, len(r["added"].([]map[string]any)), 0, "added")
	eq(t, len(r["removed"].([]map[string]any)), 0, "removed")
}

func TestPathTextQuotesSpecialKeys(t *testing.T) {
	eq(t, PathText(path{"podAnnotations", "prometheus.io/scrape"}), `podAnnotations["prometheus.io/scrape"]`, "path text")
}

func TestValuesDiffEndpoint(t *testing.T) {
	e := newEnv(t)
	base := filepath.Dir(e.state.Path())
	_ = os.MkdirAll(filepath.Join(base, "base-values"), 0o755)
	_ = os.MkdirAll(filepath.Join(base, "tier-values", "test"), 0o755)
	_ = os.WriteFile(filepath.Join(base, "base-values", "o2.yaml"), []byte("auth:\n  legacyMode: token\nreplicas: 2\n"), 0o644)
	_ = os.WriteFile(filepath.Join(base, "tier-values", "test", "o2.yaml"), []byte("service:\n  type: NodePort\n"), 0o644)
	chart := "oo/openobserve-standalone"
	e.cli.chartValues[chartRef{chart, "1.0.0"}] = oldDefaults
	e.cli.chartValues[chartRef{chart, "2.1.0"}] = newDefaults
	e.cli.chartDeps[chartRef{chart, "2.1.0"}] = []map[string]string{{"name": "redis", "version": "1"}, {"name": "x", "alias": "cache"}}

	body := map[string]any{"index": 0, "to": "2.1.0"}
	eq(t, e.post("/api/versions/values-diff", body).code, 400, "needs a version check")
	e.post("/api/versions/check", map[string]any{"indexes": []int{0}})
	r := e.post("/api/versions/values-diff", body)
	eq(t, r.code, 200, string(r.body))
	d := r.json(t)
	eq(t, d["from"], "1.0.0", "from")
	eq(t, d["to"], "2.1.0", "to")
	eq(t, strs(d["subcharts"]), []string{"cache", "redis"}, "subcharts")
	files := map[string]map[string]any{}
	for _, f := range maps(d["files"]) {
		files[f["file"].(string)] = f
	}
	eq(t, files["base-values/o2.yaml"]["status"], "ok", "ok file")
	eq(t, strs(files["base-values/o2.yaml"]["envs"]), []string{"a-tst", "a-stage"}, "file envs")
	eq(t, files["base-values/o2-secrets.yaml.gotmpl"]["status"], "templated", "templated")
	eq(t, files["cluster-values/none.yaml"]["status"], "missing", "missing")
	var removed []string
	for _, i := range maps(d["removed_overrides"]) {
		removed = append(removed, i["path"].(string))
	}
	eq(t, removed, []string{"auth.legacyMode"}, "removed overrides")
	for _, i := range maps(d["override_changed"]) {
		switch i["path"] {
		case "replicas":
			eq(t, i["redundant"], true, "replicas redundant")
		case "service.type":
			eq(t, maps(i["overrides"])[0]["file"], "tier-values/test/o2.yaml", "service.type file")
		}
	}

	// Chart defaults are cached per (chart, version).
	shows := func() int { return len(e.cli.Calls(func(c []string) bool { return prefix(c, "helm", "show") })) }
	n := shows()
	e.post("/api/versions/values-diff", body)
	eq(t, shows(), n, "cached")
	eq(t, e.post("/api/versions/values-diff", map[string]any{"index": 0, "to": "9.9.9"}).code, 400, "unknown target")
}

// ---- OCI charts ---------------------------------------------------------------
func TestOCIVersionCheckUsesRegistryTags(t *testing.T) {
	e := newEnv(t)
	res := e.post("/api/versions/check", map[string]any{"indexes": []int{3}}).list(t)[0].(map[string]any)
	eq(t, res["kind"], "oci", "kind")
	eq(t, res["status"], "update", "status")
	var newer []string
	for _, v := range maps(res["newer"]) {
		newer = append(newer, v["version"].(string))
	}
	// Paged tag list; non-version and prerelease tags dropped, `_` read back as `+`.
	eq(t, newer, []string{"2.8.0+build1", "2.7.0"}, "newer")
	eq(t, res["latest"], "2.8.0+build1", "latest")
	eq(t, res["current_app_version"], "app-2.6.7", "current app version")
	eq(t, res["latest_app_version"], "app-2.8.0+build1", "latest app version")
	repoWork := e.cli.Calls(func(c []string) bool {
		return prefix(c, "helm", "repo", "update") || prefix(c, "helm", "search", "repo")
	})
	eq(t, len(repoWork), 0, "no helm repo work for OCI")
	r := e.post("/api/versions/apply", change(3, "2.6.7", "2.7.0"))
	eq(t, r.code, 200, string(r.body))
	data, _ := os.ReadFile(e.state.Path())
	if !strings.Contains(string(data), "    version: 2.7.0\n") {
		t.Fatal(string(data))
	}
}

func TestOCIValuesDiff(t *testing.T) {
	e := newEnv(t)
	chart := "oci://ghcr.io/acme/charts/gateway"
	e.cli.chartValues[chartRef{chart, "2.6.7"}] = "replicas: 1\n"
	e.cli.chartValues[chartRef{chart, "2.7.0"}] = "replicas: 2\n"
	e.post("/api/versions/check", map[string]any{"indexes": []int{3}})
	d := e.post("/api/versions/values-diff", map[string]any{"index": 3, "to": "2.7.0"}).json(t)
	eq(t, d["changed_defaults"], []any{map[string]any{"path": "replicas", "old": 1.0, "new": 2.0}}, "changed defaults")
}

func TestOCIPrivateRegistryReportedPerRow(t *testing.T) {
	e := newEnv(t)
	e.reg.status = 403
	res := e.post("/api/versions/check", map[string]any{"indexes": []int{3}}).list(t)[0].(map[string]any)
	eq(t, res["status"], "error", "status")
	if !strings.Contains(res["error"].(string), "private registry") {
		t.Fatal(res["error"])
	}
}

func TestBuildOutputWithOCIPullLinesParses(t *testing.T) {
	out := buildOutput("b-prod")
	lines := strings.SplitAfter(out, "\n")
	mid := len(lines) / 2
	noisy := strings.Join(lines[:mid], "") + "Pulling ghcr.io/acme/charts/gateway:2.7.0\nPulled: ghcr.io/acme/charts/gateway:2.7.0\nDigest: sha256:abc\n" + strings.Join(lines[mid:], "")
	got, err := ParseBuild("b-prod", noisy)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := ParseBuild("b-prod", out)
	a, b := got.releases, want.releases
	eq(t, len(a), len(b), "release count")
	for i := range a {
		eq(t, a[i].Name, b[i].Name, "name")
	}
}

func TestPathProviderSwitchesOnReloadAndKeepsOldOnFailure(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "a", "helmfile.yaml.gotmpl")
	second := filepath.Join(dir, "b", "helmfile.yaml.gotmpl")
	for _, p := range []string{first, second} {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(testHelmfile), 0o644)
	}
	current := first
	state := NewState(first, newFakeCli())
	state.PathProvider = func() string { return current }
	snap, err := state.Load()
	if err != nil || snap.Path != absPath(first) {
		t.Fatal(err, snap)
	}
	current = second
	if snap, err = state.Load(); err != nil || snap.Path != absPath(second) {
		t.Fatal(err)
	}
	current = filepath.Join(dir, "missing.yaml.gotmpl")
	if _, err := state.Load(); err == nil {
		t.Fatal("missing file must fail")
	}
	eq(t, state.Path(), absPath(second), "jobs keep using the file the snapshot came from")
}

func TestStderrWarningsDoNotBreakBuildParsing(t *testing.T) {
	// helmfile prints "WARNING: ... installed: false. ..." on stderr; only stdout is parsed.
	out, err := ParseBuild("b-prod", buildOutput("b-prod"))
	if err != nil || len(out.releases) != 4 || len(out.envs) != 3 {
		t.Fatal(err)
	}
	if _, err := ParseBuild("b-prod", buildOutput("b-prod")+"WARNING: release x needs y, but y is not installed due to installed: false.\n"); err == nil {
		t.Fatal("merged stderr is expected to break YAML; Run must keep it apart")
	}
}

func TestHelmDefaultsKubeContext(t *testing.T) {
	out := "helmDefaults:\n  kubeContext: shared\nreleases:\n  - name: a\n    namespace: x\n    chart: r/a\n  - name: b\n    namespace: x\n    chart: r/b\n    kubeContext: own\n"
	parsed, err := ParseBuild("e", out)
	if err != nil {
		t.Fatal(err)
	}
	rendered := parsed.releases
	eq(t, rendered[0].Context, "shared", "helmDefaults.kubeContext")
	eq(t, rendered[1].Context, "own", "release kubeContext wins")
}

func TestLiveStatusDropsContextsNoLongerUsed(t *testing.T) {
	e := newEnv(t)
	e.cli.mu.Lock()
	e.cli.helmList = map[string][]map[string]any{"c1": {}}
	e.cli.mu.Unlock()
	rep := e.post("/api/live/refresh", map[string]any{}).json(t)
	if _, ok := rep["contexts"].(map[string]any)["c2"]; !ok {
		t.Fatal("c2 should be scanned while b-prod uses it")
	}

	// b-prod moves from c2 to c1: c2 is not used by any release any more.
	e.cli.mu.Lock()
	e.cli.contextMap = map[string]string{"c2": "c1"}
	e.cli.mu.Unlock()
	if r := e.post("/api/reload", map[string]any{}); r.code != 200 {
		t.Fatalf("reload: %d %s", r.code, r.body)
	}
	if _, ok := e.get("/api/live")["contexts"].(map[string]any)["c2"]; ok {
		t.Fatal("report must not show the unused c2 after reload")
	}
	rep = e.post("/api/live/refresh", map[string]any{}).json(t)
	ctxs := rep["contexts"].(map[string]any)
	if _, ok := ctxs["c2"]; ok || len(ctxs) != 1 {
		t.Fatalf("contexts after refresh: %v", ctxs)
	}
}

func TestBrokenEnvironmentDoesNotBlockTheOthers(t *testing.T) {
	e := newEnv(t)
	e.cli.mu.Lock()
	e.cli.buildFail = map[string]bool{"a-stage": true}
	e.cli.mu.Unlock()
	r := e.post("/api/reload", map[string]any{})
	if r.code != 200 {
		t.Fatalf("reload with one broken env: %d %s", r.code, r.body)
	}
	st := r.json(t)
	var names []string
	for _, env := range st["envs"].([]any) {
		names = append(names, env.(map[string]any)["name"].(string))
	}
	eq(t, names, []string{"a-tst", "b-prod"}, "usable envs")
	failed := st["failed_envs"].([]any)
	if len(failed) != 1 || failed[0].(map[string]any)["name"] != "a-stage" ||
		!strings.Contains(failed[0].(map[string]any)["error"].(string), "doc is missing path") {
		t.Fatalf("failed_envs: %v", failed)
	}
	snap, _ := e.state.Current()
	eq(t, snap.Definitions[0].ActiveEnvs, []string{"a-tst"}, "active envs without the broken one")
	if _, _, err := e.state.Target(0, "a-stage"); err == nil {
		t.Fatal("a broken environment must not be runnable")
	}

	// Fixed again: everything is back and no failure is reported.
	e.cli.mu.Lock()
	e.cli.buildFail = nil
	e.cli.mu.Unlock()
	st = e.post("/api/reload", map[string]any{}).json(t)
	if len(st["envs"].([]any)) != 3 || len(st["failed_envs"].([]any)) != 0 {
		t.Fatalf("after fix: %v", st)
	}

	// Nothing renders: that is still an error.
	e.cli.mu.Lock()
	e.cli.buildFail = map[string]bool{"a-tst": true, "a-stage": true, "b-prod": true}
	e.cli.mu.Unlock()
	if r := e.post("/api/reload", map[string]any{}); r.code == 200 {
		t.Fatal("reload must fail when no environment renders")
	}
}
