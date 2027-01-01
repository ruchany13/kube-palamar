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
func loadFiles(t *testing.T, files, build map[string]string) (*HelmfileState, *Snapshot, error) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := NewState(filepath.Join(dir, "helmfile.yaml"), buildCli{build})
	s.Settings = NewSettings(nil, filepath.Join(dir, "hfm.yaml"))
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

// answer saves the page's answers with the hash the page has.
func (e *env) answer(envs map[string]shared.HelmfileEnv) resp {
	sha := e.get("/api/state")["settings"].(map[string]any)["sha"]
	return e.do("PUT", "/api/envs", map[string]any{"sha": sha, "envs": envs})
}

func marksOf(st map[string]any) map[string]string {
	out := map[string]string{}
	for _, v := range st["envs"].([]any) {
		m := v.(map[string]any)
		mark := m["mark"].(map[string]any)
		text := mark["state"].(string)
		if s, ok := mark["suggest"].(string); ok {
			text += "?" + s
		}
		if (text == markTest) == m["prod"].(bool) {
			text += " BUT prod=" + str(m["prod"])
		}
		out[m["name"].(string)] = text
	}
	return out
}

func isTest(contexts ...string) shared.HelmfileEnv {
	return shared.HelmfileEnv{Test: true, Contexts: contexts}
}

func TestEverythingIsProductionUntilChosen(t *testing.T) {
	e := newEnv(t)
	e.settings("test_envs: [b-prod]\n")
	eq(t, marksOf(e.get("/api/state")), map[string]string{"a-tst": "new?helmfile", "a-stage": "new?helmfile", "b-prod": "new?settings"}, "first start")
	snap, _ := e.state.Current()
	for _, d := range snap.Definitions {
		for _, inst := range d.Installations {
			if !inst.Prod {
				t.Errorf("%s is not production", inst.ID)
			}
		}
	}

	eq(t, e.answer(map[string]shared.HelmfileEnv{"a-tst": isTest("c1"), "b-prod": {Contexts: []string{"c2"}}}).code, 200, "save")
	eq(t, marksOf(e.get("/api/state")), map[string]string{"a-tst": "test", "a-stage": "new?helmfile", "b-prod": "prod"}, "chosen")
	raw, _ := os.ReadFile(e.state.Settings.own.Path)
	if want := "environments:\n  a-tst:\n    test: true\n    contexts: [c1]\n  b-prod:\n    test: false\n    contexts: [c2]\n"; !strings.HasSuffix(string(raw), want) {
		t.Fatalf("the answered name leaves test_envs, the file is\n%s", raw)
	}
}

func TestChoiceEndsWhenTheClusterChanges(t *testing.T) {
	e := newEnv(t)
	e.cli.contextMap = map[string]string{"c1": "c9"}
	eq(t, marksOf(e.post("/api/reload", nil).json(t)), map[string]string{"a-tst": "moved", "a-stage": "moved", "b-prod": "new"}, "asked again")
	eq(t, e.answer(map[string]shared.HelmfileEnv{"a-tst": isTest("c1")}).code, 409, "an answer for the old cluster")
	eq(t, e.answer(map[string]shared.HelmfileEnv{"a-tst": isTest("c9")}).code, 200, "save")
	eq(t, marksOf(e.get("/api/state"))["a-tst"], "test", "chosen again")
	eq(t, e.answer(map[string]shared.HelmfileEnv{"nope": isTest("c9")}).code, 400, "unknown environment")

	// Written by hand without the clusters, or for more than it uses: production.
	for _, contexts := range []string{"", ", contexts: []", ", contexts: [c9, c2]"} {
		e.settings("environments: {a-tst: {test: true" + contexts + "}}\n")
		eq(t, marksOf(e.get("/api/state"))["a-tst"], "moved", "contexts "+contexts)
	}
}

func TestUnreadableSettingsProtectEverything(t *testing.T) {
	e := newEnv(t)
	good := "prod_confirmation: false\nenvironments: {a-tst: {test: true, contexts: [c1]}}\n"
	e.settings(good)
	st := e.get("/api/state")
	eq(t, []any{st["prod_confirmation"], marksOf(st)["a-tst"]}, []any{false, "test"}, "readable")
	for _, bad := range []string{good + "concurrency: [x\n", good + "concurrency: many\n", "prod_confirmation: maybe\n"} {
		e.settings(bad)
		st = e.get("/api/state")
		eq(t, []any{st["prod_confirmation"], marksOf(st)["a-tst"]}, []any{true, "new?helmfile"}, bad)
		if st["settings"].(map[string]any)["error"] == nil {
			t.Error("the page must say why")
		}
		eq(t, e.answer(map[string]shared.HelmfileEnv{"a-tst": isTest("c1")}).code, 409, "nothing is written over it")
		raw, _ := os.ReadFile(e.state.Settings.own.Path)
		eq(t, string(raw), bad, "file")
	}
}

func TestProdConfirmationIsTurnedOffOnPurpose(t *testing.T) {
	e := newEnv(t)
	set := func(on bool, headers ...string) resp {
		sha := e.get("/api/state")["settings"].(map[string]any)["sha"]
		return e.do("PUT", "/api/prod-confirmation", map[string]any{"sha": sha, "on": on}, headers...)
	}
	job := e.startDiff([]Target{{Index: 2, Env: "b-prod"}}, "apply")
	body := map[string]any{"diff_job": job["id"], "runs": []any{maps(job["runs"])[0]["id"]}}
	eq(t, e.post("/api/jobs/apply", body).code, 428, "on by default")
	eq(t, set(false).code, 428, "off without confirmation")
	eq(t, e.do("PUT", "/api/prod-confirmation", map[string]any{"sha": "old", "on": false}, "X-HFM-Confirm", "OFF").code, 409, "a changed file")
	eq(t, set(false, "X-HFM-Confirm", "OFF").json(t)["prod_confirmation"], false, "off")

	// The check before each command still runs.
	e.cli.mu.Lock()
	e.cli.replace = map[string]string{"kubeContext: c2\n": "kubeContext: c1\n"}
	e.cli.mu.Unlock()
	got := e.wait(e.post("/api/jobs/apply", body).json(t)["id"].(string))
	if msg, _ := got["error"].(string); !strings.Contains(msg, "Press Reload") {
		t.Fatal(got["error"])
	}
	e.cli.mu.Lock()
	e.cli.replace = nil
	e.cli.mu.Unlock()
	eq(t, e.wait(e.post("/api/jobs/apply", body).json(t)["id"].(string))["status"], "done", "apply without typing")

	eq(t, set(true).json(t)["prod_confirmation"], true, "on again, in one step")
	raw, _ := os.ReadFile(e.state.Settings.own.Path)
	if strings.Contains(string(raw), "prod_confirmation") {
		t.Fatalf("on is the default and is not written:\n%s", raw)
	}
}

func TestMarkedProductionAfterTheDiff(t *testing.T) {
	e := newEnv(t)
	job := e.startDiff([]Target{{Index: 2, Env: "a-tst"}}, "apply")
	body := map[string]any{"diff_job": job["id"], "runs": []any{maps(job["runs"])[0]["id"]}}
	e.settings("") // no Reload
	eq(t, e.post("/api/jobs/apply", body).code, 428, "asks now")
}

func TestChoicesAreKeptInOneFile(t *testing.T) {
	dir := t.TempDir()
	own, common := filepath.Join(dir, "hfm.yaml"), filepath.Join(dir, "palamar.yaml")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := NewSettings(shared.NewStore(common), own)
	put := func(h *shared.Helmfile) { h.Environments = map[string]shared.HelmfileEnv{"dev": isTest("c1")} }
	sha := func() string { return s.public()["sha"].(string) }
	if err := s.save("", put); err != nil { // there is no file at all
		t.Fatal(err)
	}
	before := "port: 9000\nhosts: [hfm.example.internal]\nconcurrency: 3\ntest_key: stage\ntest_values: [x]\ntest_envs: [lab]\nprod_confirmation: false\n"
	write(own, before)
	if err := s.save(sha(), put); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(own)
	for _, want := range []string{"port: 9000", "hfm.example.internal", "concurrency: 3", "test_envs: [lab]", "dev:"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("hfm.yaml lost %q:\n%s", want, raw)
		}
	}
	if strings.Contains(string(raw), "test_key") || strings.Contains(string(raw), "test_values") {
		t.Errorf("settings that no longer exist stay:\n%s", raw)
	}
	bak, _ := os.ReadFile(own + ".bak")
	eq(t, string(bak), before, "backup")

	// palamar.yaml exists now: it alone counts, except for the suggestions.
	write(common, "port: 8760\nhelmfile: {file: ~/x.yaml, test_key: stage}\n")
	eq(t, []any{len(s.choices().Envs), s.choices().Hints, s.prodConfirmation()}, []any{0, []string{"lab"}, true}, "palamar.yaml")
	if err := s.save(sha(), put); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(common)
	if !strings.HasSuffix(string(raw), "helmfile:\n  file: ~/x.yaml\n  environments:\n    dev:\n      test: true\n      contexts: [c1]\n") || !strings.Contains(string(raw), "port: 8760") {
		t.Fatalf("palamar.yaml:\n%s", raw)
	}
}

func TestParallelOrder(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PALAMAR_CONFIG_DIR", dir)
	tool := Setup(shared.NewStore(filepath.Join(dir, "palamar.yaml")))
	eq(t, tool.Parallel(), 8, "default")
	for _, f := range []struct {
		name, text string
		want       int
	}{{"hfm.yaml", "concurrency: 3\n", 3}, {"palamar.yaml", "helmfile: {file: ~/x.yaml}\n", 3}, {"palamar.yaml", "helmfile: {concurrency: 15}\n", 15}} {
		if err := os.WriteFile(filepath.Join(dir, f.name), []byte(f.text), 0o600); err != nil {
			t.Fatal(err)
		}
		eq(t, tool.Parallel(), f.want, f.text)
	}
	tool.Concurrency = 2
	eq(t, tool.Parallel(), 2, "--concurrency")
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
		_, snap, err := loadFiles(t, c.files, build)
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
	s, snap, err := loadFiles(t, map[string]string{"helmfile.yaml": file}, map[string]string{"dev": rels("a", "c"), "live": rels("a", "b", "c")})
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
	if _, snap, err = loadFiles(t, map[string]string{"helmfile.yaml": file}, map[string]string{"dev": rels("a"), "live": rels("a", "a")}); err != nil || snap.Blocks != nil {
		t.Fatal(snap, err)
	}
}

func TestReleasesFromALoopAreShownButNotWritten(t *testing.T) {
	file := twoEnvs + "releases:\n{{ range list 1 2 }}\n- name: a{{ . }}\n  version: 1.0.0\n{{ end }}\n"
	s, snap, err := loadFiles(t, map[string]string{"helmfile.yaml": file}, map[string]string{"dev": rels("a1", "a2"), "live": rels("a1", "a2")})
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
		map[string]string{"dev": envs + rels("a"), "live": envs + rels("a")})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := s.Public()
	if err != nil {
		t.Fatal(err)
	}
	eq(t, pub["envs"], []map[string]any{{"name": "dev", "prod": true, "contexts": []string{"c1"}, "mark": Mark{State: markNew}},
		{"name": "live", "prod": true, "cluster": "own", "contexts": []string{"c1"}, "mark": Mark{State: markNew}}}, "envs; a value called cluster means nothing")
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
	s, snap, err := loadFiles(t, files, map[string]string{"dev": good, "live": bad})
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
	_, _, err = loadFiles(t, files, map[string]string{"dev": bad, "live": bad})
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
		"the environment uses another cluster too": {"- chart: oci://ghcr.io/acme/charts/gateway\n      installed: true\n      kubeContext: c1\n": "- chart: oci://ghcr.io/acme/charts/gateway\n      installed: true\n      kubeContext: c2\n"},
		"not installed": {"installed: true\n": "installed: false\n"},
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
