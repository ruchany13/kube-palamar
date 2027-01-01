package hfm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// buildCli answers `helmfile build` with a text per environment.
type buildCli struct{ out map[string]string }

func (c buildCli) Run(cmd []string, _ string, _ time.Duration) run.Result {
	if out, ok := c.out[argAfter(cmd, "-e")]; ok && has(cmd, "build") {
		return run.Result{Stdout: out}
	}
	return run.Result{Code: 1, Stdout: "unexpected"}
}

func (c buildCli) Stream([]string, string, func(string), func(run.Process)) int { return 1 }

// loadFiles writes files into a directory and loads its helmfile.yaml.
func loadFiles(t *testing.T, files, build map[string]string, rule *TestRule) (*HelmfileState, *Snapshot, error) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := NewState(filepath.Join(dir, "helmfile.yaml"), buildCli{build})
	if rule != nil {
		s.TestRule = func() TestRule { return *rule }
	}
	snap, err := s.Load()
	return s, snap, err
}

func prodOf(snap *Snapshot) map[string]bool {
	out := map[string]bool{}
	for _, n := range snap.EnvNames {
		out[n] = snap.IsProd(n)
	}
	return out
}

const markedEnvs = `environments:
  inline: {values: [{tier: test, stage: nonprod}]}
  file: {values: [marks.yaml]}
  overridden: {values: [{tier: test, stage: nonprod}, {tier: prod, stage: prod}]}
  upper: {values: [{tier: Test, stage: Nonprod}]}
  none: {}
`

func markedBuild(extra string) map[string]string {
	rendered := map[string]string{"inline": "{tier: test, stage: nonprod}", "file": "{tier: test, stage: nonprod}",
		"overridden": "{tier: prod, stage: prod}", "upper": "{tier: Test, stage: Nonprod}", "none": "{}"}
	out := map[string]string{}
	for env, values := range rendered {
		out[env] = markedEnvs + extra + "releases:\n  - {name: a, chart: r/a, kubeContext: c1}\nrenderedvalues: " + values + "\n"
	}
	return out
}

func TestWhichEnvironmentsAreTestOnes(t *testing.T) {
	files := map[string]string{"helmfile.yaml": markedEnvs + "---\nreleases:\n  - name: a\n", "marks.yaml": "tier: test\nstage: nonprod\n"}
	// Nothing set: only `tier: test` written in the Helmfile, as before there were settings.
	before := map[string]bool{"inline": false, "file": true, "overridden": true, "upper": true, "none": true}
	marked := map[string]bool{"inline": false, "file": false, "overridden": true, "upper": true, "none": true}
	all := map[string]bool{"inline": true, "file": true, "overridden": true, "upper": true, "none": true}
	for what, c := range map[string]struct {
		set  shared.Helmfile
		want map[string]bool
	}{
		"nothing set":       {shared.Helmfile{}, before},
		"other key":         {shared.Helmfile{TestKey: "stage", TestValues: []string{"dev", "nonprod"}}, marked},
		"tier written out":  {shared.Helmfile{TestKey: "tier"}, marked},
		"only values":       {shared.Helmfile{TestValues: []string{"test"}}, marked},
		"key without value": {shared.Helmfile{TestKey: "stage"}, all},
		"unknown key":       {shared.Helmfile{TestKey: "stgae", TestValues: []string{"nonprod"}}, all},
		"empty value":       {shared.Helmfile{TestKey: "nothing", TestValues: []string{"", " "}}, all},
		"blank key":         {shared.Helmfile{TestKey: " ", TestValues: []string{""}}, all},
		"empty name":        {shared.Helmfile{TestEnvs: []string{""}}, before},
		"by name":           {shared.Helmfile{TestEnvs: []string{"none"}}, map[string]bool{"inline": false, "file": true, "overridden": true, "upper": true, "none": false}},
	} {
		rule := NewTestRule(c.set)
		_, snap, err := loadFiles(t, files, markedBuild(""), &rule)
		if err != nil {
			t.Fatal(what, err)
		}
		eq(t, prodOf(snap), c.want, what)
	}
	_, snap, err := loadFiles(t, files, markedBuild(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, prodOf(snap), before, "no rule at all")
}

func TestDefaultsOfAllEnvironmentsMarkNone(t *testing.T) {
	// The Helmfile's own `values:` reach every environment; "prod" does not say anything itself.
	envs := "environments:\n  dev: {values: [{stage: nonprod}]}\n  filed: {values: [marks.yaml]}\n  prod: {values: [more.yaml.gotmpl]}\n"
	build := map[string]string{}
	for _, e := range []string{"dev", "filed", "prod"} {
		build[e] = envs + "values: [{stage: nonprod}]\nreleases:\n  - {name: a, chart: r/a, kubeContext: c1}\nrenderedvalues: {stage: nonprod}\n"
	}
	rule := NewTestRule(shared.Helmfile{TestKey: "stage", TestValues: []string{"nonprod"}})
	_, snap, err := loadFiles(t, map[string]string{"helmfile.yaml": envs + "---\nreleases:\n  - name: a\n", "marks.yaml": "stage: nonprod\n"}, build, &rule)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, prodOf(snap), map[string]bool{"dev": false, "filed": false, "prod": true}, "prod")
}

func TestValuesThatAreNotText(t *testing.T) {
	r := NewTestRule(shared.Helmfile{TestKey: "k", TestValues: []string{"true", "1", ""}})
	for _, v := range []any{true, int64(1), "true"} {
		if !r.matches(v) {
			t.Errorf("%v must match", v)
		}
	}
	for _, v := range []any{nil, "", " ", false, map[string]any{}, []any{"true"}} {
		if r.matches(v) {
			t.Errorf("%#v must not match", v)
		}
	}
}

func TestSettingsOrder(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PALAMAR_CONFIG_DIR", dir)
	store := shared.NewStore(filepath.Join(dir, "palamar.yaml"))
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tool := Setup(store)
	check := func(what, key, values, envs string, parallel int) {
		t.Helper()
		r := NewTestRule(tool.settings()...)
		eq(t, []string{r.Key, strings.Join(r.Values, ","), strings.Join(r.Envs, ",")}, []string{key, values, envs}, what)
		eq(t, tool.Parallel(), parallel, what+": concurrency")
	}
	check("no files", "tier", "test", "", 8)
	write("hfm.yaml", "test_envs: [dev]\nconcurrency: 3\n")
	check("an hfm.yaml from before", "tier", "test", "dev", 3)
	write("palamar.yaml", "helmfile: {file: ~/x.yaml}\n")
	check("palamar.yaml without them", "tier", "test", "dev", 3)
	write("hfm.yaml", "test_key: kind\ntest_values: [lab]\ntest_envs: [dev]\nconcurrency: 3\n")
	check("hfm.yaml", "kind", "lab", "dev", 3)
	write("palamar.yaml", "helmfile: {test_key: stage, concurrency: 5}\n")
	check("the key does not meet another file's values", "stage", "test", "dev", 5)
	write("palamar.yaml", "helmfile: {test_key: stage, test_values: [nonprod, dev], test_envs: [box], concurrency: 5}\n")
	check("palamar.yaml wins", "stage", "nonprod,dev", "box", 5)
	tool.Concurrency = 2
	check("--concurrency wins", "stage", "nonprod,dev", "box", 2)
	tool.Concurrency = 0

	if err := os.Remove(store.File()); err != nil {
		t.Fatal(err)
	}
	write("hfm.yaml", "test_key: stage\ntest_values: nonprod\n") // not a list
	check("a broken hfm.yaml", "tier", "test", "", 8)
}

func TestReloadAppliesTheRuleAndOldDiffsAskAgain(t *testing.T) {
	e := newEnv(t)
	set := shared.Helmfile{TestEnvs: []string{"b-prod"}}
	e.state.TestRule = func() TestRule { return NewTestRule(set) }
	eq(t, e.post("/api/reload", nil).code, 200, "reload")
	job := e.wait(e.post("/api/jobs/diff", map[string]any{"targets": []Target{{Index: 2, Env: "b-prod"}}}).json(t)["id"].(string))
	runs := job["runs"].([]any)
	body := map[string]any{"diff_job": job["id"], "runs": []any{runs[0].(map[string]any)["id"]}}
	set = shared.Helmfile{}
	eq(t, e.post("/api/reload", nil).code, 200, "reload")
	eq(t, e.post("/api/jobs/apply", body).code, 428, "the environment is production now")
}

// ---- Helmfiles written another way ------------------------------------------------
func TestReleaseBlocksInAnyStyle(t *testing.T) {
	text := `environments:
  dev: {}
---
releases:
# - name: old
- name: a # first
  chart: r/a
  version: 1.0.0
  values:
  - x.yaml
  - version: 9.9.9
- <<: *shared
  name: b
  installed: false
  version: "2.0.0" # pinned
  {{/*
repositories:
  */}}
  dependencies:
  - chart: r/dep
    version: 3.0.0
-   version: 4.0.0
    name: 'c'
repositories:
- name: r
  url: https://charts.example.com
`
	blocks, err := ReleaseBlocks(text)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(text, "\n")
	var got [][2]string
	for _, b := range blocks {
		got = append(got, [2]string{b.Name, strings.TrimSpace(lines[b.VersionLine])})
	}
	eq(t, got, [][2]string{{"a", "version: 1.0.0"}, {"b", `version: "2.0.0" # pinned`}, {"c", "-   version: 4.0.0"}}, "blocks")
	eq(t, *blocks[0].Comment, "first", "comment")
	eq(t, *blocks[1].Installed, "false", "installed")
	eq(t, lines[blocks[2].End], "repositories:", "end of the list")
}

func TestEnvironmentsFromBasesOrNone(t *testing.T) {
	release := "releases:\n- name: a\n"
	for what, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"bases":           {map[string]string{"helmfile.yaml": "bases:\n- envs.yaml\n---\n" + release, "envs.yaml": "environments:\n  zeta: {}\n  alpha: {}\n"}, "zeta,alpha"},
		"none":            {map[string]string{"helmfile.yaml": release}, "default"},
		"templated":       {map[string]string{"helmfile.yaml": "environments:\n  {{ x }}: {}\n---\n" + release}, ""},
		"missing base":    {map[string]string{"helmfile.yaml": "bases: [gone.yaml]\n---\n" + release}, ""},
		"templated bases": {map[string]string{"helmfile.yaml": "bases:\n- {{ x }}.yaml\n---\n" + release}, ""},
		"base of a base":  {map[string]string{"helmfile.yaml": "bases: [b.yaml]\n---\n" + release, "b.yaml": "bases: [c.yaml]\n"}, ""},
	} {
		build := map[string]string{}
		for _, n := range strings.Split(c.want, ",") {
			build[n] = "releases:\n  - {name: a, chart: r/a, kubeContext: c1}\n"
		}
		_, snap, err := loadFiles(t, c.files, build, nil)
		if c.want == "" {
			if err == nil {
				t.Errorf("%s: expected an error", what)
			}
			continue
		}
		if err != nil {
			t.Fatal(what, err)
		}
		eq(t, strings.Join(snap.EnvNames, ","), c.want, what)
		for _, n := range snap.EnvNames {
			if !snap.IsProd(n) {
				t.Errorf("%s: %s must be production", what, n)
			}
		}
	}
}

const twoEnvs = "environments:\n  dev: {}\n  live: {}\n---\n"

func rels(names ...string) string {
	out := "releases:\n"
	for _, n := range names {
		out += "  - {name: " + n + ", chart: r/" + n + ", version: 1.0.0, kubeContext: c1, labels: {name: " + n + ", namespace: '', chart: " + n + "}}\n"
	}
	return out
}

func TestReleasesLeftOutOfAnEnvironment(t *testing.T) {
	file := twoEnvs + "releases:\n- name: a\n  version: 1.0.0\n{{- if x }}\n- name: b\n  version: 1.0.0\n{{- end }}\n- name: c\n  version: 1.0.0\n"
	s, snap, err := loadFiles(t, map[string]string{"helmfile.yaml": file}, map[string]string{"dev": rels("a", "c"), "live": rels("a", "b", "c")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range snap.Definitions {
		names = append(names, d.Label+":"+strings.Join(d.ActiveEnvs, "+"))
	}
	eq(t, names, []string{"a:dev+live", "b:live", "c:dev+live"}, "definitions")
	eq(t, len(snap.Blocks), 3, "the blocks carry the same names, so versions can be written")
	r, sel, err := s.Target(2, "dev")
	if err != nil || r.Name != "c" || sel != "name=c,chart=c" {
		t.Fatal(r, sel, err)
	}
	if _, _, err := s.Target(1, "dev"); err == nil {
		t.Fatal("b does not exist in dev")
	}

	// The same name twice: which block is which is a guess, so the file is not edited.
	file = twoEnvs + "releases:\n{{ if x }}\n- name: a\n{{ end }}\n- name: a\n"
	if _, snap, err = loadFiles(t, map[string]string{"helmfile.yaml": file}, map[string]string{"dev": rels("a"), "live": rels("a", "a")}, nil); err != nil || snap.Blocks != nil {
		t.Fatal(snap, err)
	}
}

func TestReleasesFromALoopAreShownButNotWritten(t *testing.T) {
	file := twoEnvs + "releases:\n{{ range list 1 2 }}\n- name: a{{ . }}\n  version: 1.0.0\n{{ end }}\n"
	s, snap, err := loadFiles(t, map[string]string{"helmfile.yaml": file}, map[string]string{"dev": rels("a1", "a2"), "live": rels("a1", "a2")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, len(snap.Definitions), 2, "definitions")
	v := NewVersionManager(s, s.Runner, nil)
	if _, err := v.Apply([]VersionChange{{Index: 0, From: "1.0.0", To: "1.1.0"}}); err == nil || !strings.Contains(err.Error(), "by hand") {
		t.Fatal(err)
	}
}

func TestEnvironmentValuesDoNotReplaceItsName(t *testing.T) {
	envs := "environments:\n  dev: {values: [{name: shop, prod: false, contexts: [x]}]}\n  live: {values: [{cluster: own}]}\n"
	s, _, err := loadFiles(t, map[string]string{"helmfile.yaml": envs + "---\nreleases:\n- name: a\n"},
		map[string]string{"dev": envs + rels("a"), "live": envs + rels("a")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := s.Public()
	if err != nil {
		t.Fatal(err)
	}
	eq(t, pub["envs"], []map[string]any{{"name": "dev", "prod": true, "contexts": []string{"c1"}},
		{"name": "live", "prod": true, "cluster": "own", "contexts": []string{"c1"}}}, "envs; a value called cluster means nothing")
}

func TestManifestCalledCRDsIsNotTheList(t *testing.T) {
	specs, err := ParseCRDSpecs([]byte("apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: widgets.example.com}\n"), ".")
	if err != nil || len(specs) != 0 {
		t.Fatal(specs, err)
	}
	if _, err := ParseCRDSpecs([]byte("gateway: [broken]\n"), "."); err == nil {
		t.Fatal("a broken list is still an error")
	}
}

// ---- kube contexts ----------------------------------------------------------------
func TestKubeContextFromReleaseEnvironmentOrDefaults(t *testing.T) {
	// As helmfile 1.9 prints it, and a build that leaves the release without one.
	for what, c := range map[string]struct{ build, want string }{
		"release":      {"environments: {dev: {kubeContext: e}}\nhelmDefaults: {kubeContext: d}\nreleases: [{name: a, kubeContext: r}]\n", "r"},
		"environment":  {"environments: {dev: {kubeContext: e}, live: {kubeContext: other}}\nhelmDefaults: {kubeContext: d}\nreleases: [{name: a}]\n", "e"},
		"helmDefaults": {"environments: {dev: {}, live: {kubeContext: other}}\nhelmDefaults: {kubeContext: d}\nreleases: [{name: a}]\n", "d"},
		"none":         {"environments: {dev: {}, live: {kubeContext: other}}\nreleases: [{name: a}]\n", ""},
	} {
		b, err := ParseBuild("dev", c.build)
		if err != nil {
			t.Fatal(what, err)
		}
		eq(t, b.releases[0].Context, c.want, what)
	}
}

func TestEnvironmentWithoutKubeContextIsLeftOut(t *testing.T) {
	files := map[string]string{"helmfile.yaml": twoEnvs + "releases:\n- name: a\n- name: b\n- name: c\n"}
	release := func(name, rest string) string { return "  - {name: " + name + ", chart: r/x" + rest + "}\n" }
	good := "releases:\n" + release("a", ", kubeContext: c2") + release("b", ", kubeContext: c1") + release("c", ", installed: false")
	bad := "releases:\n" + release("a", ", namespace: shop") + release("b", ", kubeContext: c1") + release("c", "")
	s, snap, err := loadFiles(t, files, map[string]string{"dev": good, "live": bad}, nil)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, snap.EnvNames, []string{"dev"}, "usable; a release that is not installed needs no context")
	eq(t, len(snap.Failed), 1, "failed")
	if f := snap.Failed[0]; f.Name != "live" || !f.NoContext || !strings.Contains(f.Error, "Missing for: live (shop/a, c)") || !strings.Contains(f.Error, "helmDefaults") {
		t.Fatalf("%+v", f)
	}
	pub, _ := s.Public()
	eq(t, pub["envs"].([]map[string]any)[0]["contexts"], []string{"c1", "c2"}, "every context")
	jobs := NewJobManager(s, s.Runner, func() int { return 1 })
	if _, err := jobs.StartDiff([]Target{{Index: 0, Env: "live"}}, "diff"); err == nil {
		t.Fatal("a diff must not start there")
	}

	// None at all: an error that names everything.
	_, _, err = loadFiles(t, files, map[string]string{"dev": bad, "live": bad}, nil)
	if err == nil || !strings.Contains(err.Error(), "Missing for: dev (shop/a, c); live (shop/a, c)") {
		t.Fatal(err)
	}
}

func TestReloadWithoutKubeContextsStopsOldDiffs(t *testing.T) {
	e := newEnv(t)
	diff := func() map[string]any {
		job := e.wait(e.post("/api/jobs/diff", map[string]any{"targets": []Target{{Index: 2, Env: "a-tst"}}}).json(t)["id"].(string))
		return map[string]any{"diff_job": job["id"], "runs": []any{job["runs"].([]any)[0].(map[string]any)["id"]}}
	}
	applies := func() int {
		return len(e.cli.Calls(func(c []string) bool { return c[0] == "helmfile" && has(c, "apply") }))
	}
	old := diff()
	e.cli.contextMap = map[string]string{"c1": `""`} // the test cluster's environments lose theirs
	st := e.post("/api/reload", nil).json(t)
	eq(t, []int{len(st["envs"].([]any)), len(st["failed_envs"].([]any))}, []int{1, 2}, "envs and failed ones")
	eq(t, e.post("/api/jobs/apply", old).code, 409, "apply of the old diff")

	e.cli.contextMap = map[string]string{"c1": `""`, "c2": `""`}
	st = e.post("/api/reload", nil).json(t)
	eq(t, []int{len(st["envs"].([]any)), len(st["definitions"].([]any)), len(st["failed_envs"].([]any))}, []int{0, 0, 3}, "nothing is left")
	eq(t, e.post("/api/jobs/diff", map[string]any{"targets": []Target{{Index: 2, Env: "b-prod"}}}).code, 409, "diff")
	eq(t, e.do("POST", "/api/jobs/apply", old, "X-HFM-Confirm", "PROD").code, 409, "apply")
	eq(t, applies(), 0, "applies run")

	e.cli.contextMap = nil
	eq(t, len(e.post("/api/reload", nil).json(t)["envs"].([]any)), 3, "fixed")
	eq(t, e.post("/api/jobs/apply", diff()).code, 200, "apply")
}

// The files change after they were loaded, without a Reload. Nothing may run on what the page does not show.
func TestChangedHelmfileStopsDiffAndApply(t *testing.T) {
	commands := func(e *env, verb string) int {
		return len(e.cli.Calls(func(c []string) bool { return (c[0] == "helmfile" || c[0] == "kubectl") && has(c, verb) }))
	}
	targets := []Target{{Index: 2, Env: "a-tst"}}
	for what, change := range map[string]map[string]string{
		"another context": {"kubeContext: c1\n": "kubeContext: c2\n"},
		"no context":      {"kubeContext: c1\n": "kubeContext: \"\"\n"},
		"namespace":       {"namespace: monitoring\n": "namespace: other\n"},
		"name":            {"name: redis-insight\n": "name: redis-other\n"},
		"not installed":   {"installed: true\n": "installed: false\n"},
		"production now":  {"tier: test\n": "tier: prod\n"},
	} {
		t.Run(what, func(t *testing.T) {
			e := newEnv(t)
			if err := os.WriteFile(filepath.Join(e.state.Cwd(), CRDFile), []byte("redis-insight: {sources: [crd.yaml]}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			job := e.startDiff(targets, "apply")
			var all, release []any
			for _, r := range job["runs"].([]any) {
				m := r.(map[string]any)
				all = append(all, m["id"])
				if m["kind"] != crdKind {
					release = append(release, m["id"])
				}
			}
			eq(t, []int{len(all), len(release)}, []int{2, 1}, "runs")
			diffs := commands(e, "diff")
			e.cli.mu.Lock()
			e.cli.replace = change
			e.cli.mu.Unlock()
			for _, ids := range [][]any{all, release} { // the CRDs first, and the release alone
				got := e.wait(e.post("/api/jobs/apply", map[string]any{"diff_job": job["id"], "runs": ids}).json(t)["id"].(string))
				if msg, _ := got["error"].(string); got["status"] != "error" || !strings.Contains(msg, "Press Reload") {
					t.Fatalf("apply: %v %v", got["status"], got["error"])
				}
			}
			eq(t, commands(e, "apply"), 0, "applies")
			for _, intent := range []string{"diff", "apply"} {
				got := e.startDiff(targets, intent)
				if msg, _ := got["error"].(string); !strings.Contains(msg, "Press Reload") {
					t.Fatalf("diff: %v", got["error"])
				}
			}
			eq(t, commands(e, "diff"), diffs, "no further diff")
		})
	}
}

func TestChangedVersionsAndValuesStillRun(t *testing.T) {
	e := newEnv(t)
	e.cli.replace = map[string]string{"version: 2.6.7\n": "version: 2.7.0\n"}
	job := e.startDiff([]Target{{Index: 2, Env: "a-tst"}, {Index: 2, Env: "a-stage"}, {Index: 3, Env: "a-tst"}}, "diff")
	if job["error"] != nil {
		t.Fatal(job["error"])
	}
	builds := len(e.cli.Calls(func(c []string) bool { return has(c, "build") }))
	eq(t, builds, len(testEnvs)+2, "one build for each environment of the diff")
}
