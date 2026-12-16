package hfm

import (
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/run"
)

func kubectlCalls(f *fakeCli) [][]string {
	return f.Calls(func(c []string) bool { return prefix(c, "kubectl") })
}

func runsByEnv(job map[string]any) map[string][]map[string]any {
	out := map[string][]map[string]any{}
	for _, r := range maps(job["runs"]) {
		out[r["env"].(string)] = append(out[r["env"].(string)], r)
	}
	return out
}

func (e *env) output(job, run string) []string {
	return strs(e.get("/api/jobs/" + job + "/runs/" + run)["lines"])
}

func TestDiffSkipsUnreachableCluster(t *testing.T) {
	e := newEnv(t)
	e.cli.down["c2"] = true
	targets := []Target{{0, "a-tst"}, {0, "a-stage"}, {1, "b-prod"}, {2, "a-tst"}, {2, "b-prod"}, {3, "b-prod"}}
	job := e.startDiff(targets, "")
	eq(t, job["status"], "done", "job status")

	// One check per distinct context, not per installation.
	var probed []string
	for _, c := range kubectlCalls(e.cli) {
		probed = append(probed, argAfter(c, "--context"))
		if !has(c, "--request-timeout") {
			t.Fatal("probe without a timeout:", c)
		}
	}
	sort.Strings(probed)
	eq(t, probed, []string{"c1", "c2"}, "probes")
	diffed := envsOf(diffCalls(e.cli))
	sort.Strings(diffed)
	eq(t, diffed, []string{"a-stage", "a-tst", "a-tst"}, "only reachable clusters diffed")

	byEnv := runsByEnv(job)
	for _, r := range byEnv["b-prod"] {
		eq(t, r["status"], "error", "unreachable run")
		lines := e.output(job["id"].(string), r["id"].(string))
		if len(lines) == 0 || lines[0] != "Error: cluster unreachable: c2" {
			t.Fatal("output:", lines)
		}
	}
	for _, r := range byEnv["a-tst"] {
		eq(t, r["status"], "changes", "reachable run")
	}
	if !strings.Contains(strings.Join(strs(job["log"]), "\n"), "cluster unreachable: c2") {
		t.Fatal("job log:", job["log"])
	}

	// The result belongs to that job: once the cluster answers again, the next job diffs it.
	e.cli.mu.Lock()
	delete(e.cli.down, "c2")
	e.cli.mu.Unlock()
	before := len(diffCalls(e.cli))
	again := e.startDiff([]Target{{1, "b-prod"}}, "")
	eq(t, len(diffCalls(e.cli))-before, 1, "c2 diffed again")
	eq(t, maps(again["runs"])[0]["status"], "changes", "c2 back")
}

func TestScanMarksUnreachableClusterAsError(t *testing.T) {
	e := newEnv(t)
	e.cli.helmList = map[string][]map[string]any{"c1": {}, "c2": {}}
	e.cli.diffByEnv = map[string][]string{"a-tst": noChanges, "a-stage": noChanges}
	e.cli.down["c2"] = true
	live := e.scan(map[string]any{})
	eq(t, syncOf(live, "1:c2/logs/o2")["status"], "error", "c2 sync")
	eq(t, syncOf(live, "0:c1/logs/o2")["status"], "no_changes", "c1 sync")
	for _, c := range diffCalls(e.cli) {
		if argAfter(c, "-e") == "b-prod" {
			t.Fatal("diffed an unreachable cluster:", c)
		}
	}
	defs := defsOf(t, live)
	eq(t, defs["1"]["state"], "unreachable", "live state c2")
	if len(e.cli.Calls(func(c []string) bool { return prefix(c, "helm", "list") && argAfter(c, "--kube-context") == "c2" })) != 0 {
		t.Fatal("helm list ran against an unreachable cluster")
	}
	ctx := live["contexts"].(map[string]any)["c2"].(map[string]any)
	eq(t, ctx["unreachable"], true, "context flag")
	if !strings.HasPrefix(ctx["error"].(string), "cluster unreachable: c2") {
		t.Fatal(ctx["error"])
	}
}

func TestApplySkipsUnreachableClusterAndRunsTheRest(t *testing.T) {
	e := newEnv(t)
	job := e.startDiff([]Target{{2, "a-tst"}, {2, "b-prod"}, {0, "a-tst"}}, "")
	var ids []any
	for _, r := range maps(job["runs"]) {
		ids = append(ids, r["id"])
	}
	e.cli.mu.Lock()
	e.cli.down["c2"] = true
	e.cli.mu.Unlock()
	r := e.do("POST", "/api/jobs/apply", map[string]any{"diff_job": job["id"], "runs": ids}, "X-HFM-Confirm", "PROD")
	eq(t, r.code, 200, string(r.body))
	applied := e.wait(r.json(t)["id"].(string))
	eq(t, applied["status"], "error", "job status")
	var statuses []string
	for _, x := range maps(applied["runs"]) {
		statuses = append(statuses, x["env"].(string)+":"+x["status"].(string))
	}
	eq(t, statuses, []string{"a-tst:applied", "b-prod:error", "a-tst:applied"}, "run statuses, in order")
	eq(t, envsOf(applyCalls(e.cli)), []string{"a-tst", "a-tst"}, "apply calls")
	if !strings.Contains(applied["error"].(string), "b-prod/redis-insight") {
		t.Fatal(applied["error"])
	}
}

type stubRunner struct {
	run.Runner
	res run.Result
	cmd []string
}

func (s *stubRunner) Run(cmd []string, cwd string, timeout time.Duration) run.Result {
	s.cmd = cmd
	return s.res
}

func TestProbeContext(t *testing.T) {
	cases := []struct {
		res  run.Result
		down bool
	}{
		{run.Result{Code: 0}, false},
		{run.Result{Code: 127, Stderr: "kubectl not found."}, false}, // cannot tell; helmfile reports it
		{run.Result{Code: 1, Stderr: "error: You must be logged in to the server (Unauthorized)"}, false},
		{run.Result{Code: 1, Stderr: dialTimeout}, true},
		{run.Result{Code: 1, Stderr: "Unable to connect to the server: net/http: request canceled (Client.Timeout exceeded)"}, true},
		{run.Result{Code: 124, Stderr: "Timed out (8s): kubectl version"}, true},
	}
	for _, c := range cases {
		s := &stubRunner{res: c.res}
		eq(t, probeContext(s, "c1") != "", c.down, c.res.Output())
	}
	s := &stubRunner{}
	probeContext(s, "")
	eq(t, s.cmd, []string{"kubectl", "version", "--request-timeout", "5s"}, "current context")
	eq(t, unreachableMessage(""), "cluster unreachable: (current context)", "message")
}

func TestProbeErrorDropsClientVersion(t *testing.T) {
	out := "Client Version: v1.33.9\nKustomize Version: v5.6.0\nUnable to connect to the server: dial tcp 10.0.0.1:6443: i/o timeout\n"
	if got := probeError(out); got != "Unable to connect to the server: dial tcp 10.0.0.1:6443: i/o timeout" {
		t.Fatalf("got %q", got)
	}
}
