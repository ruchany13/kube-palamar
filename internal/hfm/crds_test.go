package hfm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testCRDs = `ngf:
  ref: v9.9.9
  sources:
    - https://example.com/acme/gateway/{ref}/deploy/crds.yaml
  extra:
    gateway-api:
      ref: v1.7.0
      sources:
        - https://example.com/gateway-api/{ref}/standard-install.yaml
local-op:
  force_conflicts: true
  sources:
    - crds/local.yaml
`

func writeCRDs(t *testing.T, e *env, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.state.Cwd(), CRDFile), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseCRDSpecs(t *testing.T) {
	specs, err := ParseCRDSpecs([]byte(testCRDs), "/repo/helmfile")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, specs["ngf"].Sources, []string{
		"https://example.com/gateway-api/v1.7.0/standard-install.yaml", // extra first
		"https://example.com/acme/gateway/v9.9.9/deploy/crds.yaml",
	}, "ngf sources")
	eq(t, specs["local-op"].Sources, []string{filepath.FromSlash("/repo/helmfile/crds/local.yaml")}, "relative path")
	eq(t, specs["local-op"].ForceConflicts, true, "force_conflicts")
	eq(t, specs["ngf"].ForceConflicts, false, "no force by default")
	eq(t, crdCommand("c", "apply", []string{"a.yaml"}, true),
		[]string{"kubectl", "--context", "c", "apply", "--server-side", "--force-conflicts", "-f", "a.yaml"}, "forced command")

	_, err = ParseCRDSpecs([]byte("x:\n  sources: [\"https://e.com/{ref}/a.yaml\"]\n"), "/d")
	if err == nil || !strings.Contains(err.Error(), "sets no ref") {
		t.Fatalf("missing ref: %v", err)
	}
	_, err = ParseCRDSpecs([]byte("x:\n  ref: v1\n"), "/d")
	if err == nil || !strings.Contains(err.Error(), "no sources") {
		t.Fatalf("no sources: %v", err)
	}
}

func TestParseKubectlDiff(t *testing.T) {
	digest, summary := ParseKubectlDiff(crdDiffChanged)
	eq(t, summary["changed"], 1, "changed")
	eq(t, summary["added"], 1, "added")
	res := summary["resources"].([]map[string]string)
	eq(t, res[0]["name"], "widgets.example.com", "name")
	eq(t, res[0]["kind"], "CustomResourceDefinition", "kind")
	eq(t, res[1]["action"], "added", "new CRD")

	// The same change on another cluster has other temporary paths but the same digest.
	other := make([]string, len(crdDiffChanged))
	for i, l := range crdDiffChanged {
		other[i] = strings.NewReplacer("LIVE-111", "LIVE-98765", "MERGED-222", "MERGED-4321", "/tmp/", "/var/folders/x/T/").Replace(l)
	}
	d2, _ := ParseKubectlDiff(other)
	eq(t, d2, digest, "digest ignores temp paths")
}

// GNU diff on Windows paths; a path with a space is quoted, with its backslashes doubled.
func TestParseKubectlDiffWindowsPaths(t *testing.T) {
	const file = "/apiextensions.k8s.io.v1.CustomResourceDefinition..widgets.example.com"
	diff := func(live, merged string) []string {
		return []string{"diff -u -N " + live + " " + merged, "--- " + live + "\t2026-01-01", "+++ " + merged + "\t2026-01-01",
			"@@ -1 +1 @@", "-a", "+b"}
	}
	for _, f := range []func(n string) string{
		func(n string) string { return `C:\Users\ali\Temp\` + n + file },
		func(n string) string { return `"C:\\Users\\Ali Veli\\Temp\\` + n + file + `"` },
	} {
		digest, summary := ParseKubectlDiff(diff(f("LIVE-11"), f("MERGED-22")))
		res := summary["resources"].([]map[string]string)
		eq(t, len(res), 1, "resources")
		eq(t, res[0]["name"], "widgets.example.com", "name")
		eq(t, res[0]["kind"], "CustomResourceDefinition", "kind")
		again, _ := ParseKubectlDiff(diff(f("LIVE-333"), f("MERGED-4444")))
		eq(t, again, digest, "digest ignores temp paths")
	}
}

func TestCRDRunsOncePerClusterAndApplyFirst(t *testing.T) {
	e := newEnv(t)
	writeCRDs(t, e, testCRDs)
	// ngf (index 3) in a-tst and a-stage, both on cluster c1: one CRD run for c1.
	job := e.startDiff([]Target{{3, "a-tst"}, {3, "a-stage"}}, "apply")
	eq(t, job["status"], "done", "status")
	var crds []map[string]any
	for _, r := range maps(job["runs"]) {
		if r["kind"] == "crds" {
			crds = append(crds, r)
		}
	}
	eq(t, len(crds), 1, "one CRD run per cluster")
	eq(t, crds[0]["context"], "c1", "context")
	eq(t, crds[0]["status"], "changes", "crd status")
	diff := e.cli.Calls(func(c []string) bool { return prefix(c, "kubectl", "--context", "c1", "diff") })
	eq(t, len(diff), 1, "kubectl diff calls")
	eq(t, diff[0], []string{"kubectl", "--context", "c1", "diff", "--server-side",
		"-f", "https://example.com/gateway-api/v1.7.0/standard-install.yaml",
		"-f", "https://example.com/acme/gateway/v9.9.9/deploy/crds.yaml"}, "diff command")

	var crdGroup map[string]any
	var runs []any
	for _, g := range maps(job["groups"]) {
		if g["kind"] == "crds" {
			crdGroup = g
		}
		runs = append(runs, g["runs"].([]any)...)
	}
	if crdGroup == nil || !strings.Contains(strs(crdGroup["targets"])[0], "CRDs of ngf") {
		t.Fatalf("crd group: %v", crdGroup)
	}

	// crds.yaml changes after the diff: apply still uses what was diffed.
	writeCRDs(t, e, strings.ReplaceAll(testCRDs, "v9.9.9", "v0.0.1"))
	// Select the release first: the CRDs still apply before it.
	for i, j := 0, len(runs)-1; i < j; i, j = i+1, j-1 {
		runs[i], runs[j] = runs[j], runs[i]
	}
	r := e.post("/api/jobs/apply", map[string]any{"diff_job": job["id"], "runs": runs})
	eq(t, r.code, 200, string(r.body))
	applied := e.wait(r.json(t)["id"].(string))
	eq(t, applied["status"], "done", "apply status")
	calls := applyCalls(e.cli)
	eq(t, len(calls), 2, "apply calls")
	if !prefix(calls[0], "kubectl", "--context", "c1", "apply", "--server-side") || has(calls[0], "--force-conflicts") {
		t.Fatal(calls[0])
	}
	if !has(calls[0], "https://example.com/acme/gateway/v9.9.9/deploy/crds.yaml") {
		t.Fatalf("apply must use the diffed sources: %v", calls[0])
	}
	if calls[1][0] != "helmfile" {
		t.Fatalf("release after CRDs: %v", calls[1])
	}
}

func TestCRDRunProdWhenAnyEnvOnClusterIsProd(t *testing.T) {
	e := newEnv(t)
	writeCRDs(t, e, testCRDs)
	job := e.startDiff([]Target{{3, "b-prod"}}, "")
	var crd map[string]any
	for _, g := range maps(job["groups"]) {
		if g["kind"] == "crds" {
			crd = g
		}
	}
	eq(t, crd["prod"], true, "prod")
	body := map[string]any{"diff_job": job["id"], "runs": crd["runs"]}
	eq(t, e.post("/api/jobs/apply", body).code, 428, "needs confirm")
	eq(t, len(applyCalls(e.cli)), 0, "no apply")
}

func TestCRDWithoutChangesAndFailedCRDApply(t *testing.T) {
	e := newEnv(t)
	writeCRDs(t, e, testCRDs)
	e.cli.crdDiff = map[string][]string{"c1": {}}
	job := e.startDiff([]Target{{3, "a-tst"}}, "")
	for _, r := range maps(job["runs"]) {
		if r["kind"] == "crds" {
			eq(t, r["status"], "no_changes", "no CRD changes")
		}
	}

	e.cli.crdDiff = nil
	e.cli.crdCode = 1
	job = e.startDiff([]Target{{3, "a-tst"}}, "")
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
	eq(t, statuses, []string{"error", "skipped"}, "release skipped after failed CRDs")
}

func TestScanAndMissingFileAddNoCRDRuns(t *testing.T) {
	e := newEnv(t)
	job := e.startDiff([]Target{{3, "a-tst"}}, "")
	eq(t, len(maps(job["runs"])), 1, "no crds.yaml: no CRD run")

	writeCRDs(t, e, testCRDs)
	jm := NewJobManager(e.state, e.cli, func() int { return 1 })
	scan, err := jm.StartDiff([]Target{{3, "a-tst"}}, "scan")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, len(scan.Runs), 1, "scan: no CRD run")

	writeCRDs(t, e, "ngf: [broken")
	r := e.post("/api/jobs/diff", map[string]any{"targets": []Target{{3, "a-tst"}}})
	if r.code < 400 || !strings.Contains(string(r.body), CRDFile) {
		t.Fatalf("broken crds.yaml: %d %s", r.code, r.body)
	}
}

func TestExampleCRDFileParses(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "examples", CRDFile))
	if err != nil {
		t.Fatal(err)
	}
	specs, err := ParseCRDSpecs(data, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, len(specs["gateway"].Sources), 2, "gateway sources")
	eq(t, specs["gateway"].ForceConflicts, true, "gateway force")
	eq(t, specs["db-operator"].Sources[1], filepath.FromSlash("/repo/crds/acme.io_backups.yaml"), "relative source")
}
