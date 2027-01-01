package hfm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// toolPage is hfm as palamar runs it, in a directory of its own. Nothing is installed: PATH is empty.
func toolPage(t *testing.T, palamarYAML, hfmYAML string) (*env, *Tool, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PALAMAR_CONFIG_DIR", dir)
	t.Setenv("HFM_FILE", "")
	t.Setenv("PATH", "")
	t.Chdir(dir)
	for name, text := range map[string]string{"palamar.yaml": palamarYAML, "hfm.yaml": hfmYAML} {
		if text != "" {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	tool := Setup(shared.NewStore(filepath.Join(dir, "palamar.yaml")))
	h, err := tool.Build([]string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, h: h}, tool, dir
}

// A new user opens hfm before it knows a Helmfile: the page is there and the path is entered on it.
func TestPageOpensWithoutAHelmfile(t *testing.T) {
	for _, useShared := range []bool{true, false} {
		e, tool, dir := toolPage(t, map[bool]string{true: "tools: [hfm]\n"}[useShared], "")
		st := e.get("/api/state")
		eq(t, st["problem"], any("hfm does not know your Helmfile yet."), "problem")
		eq(t, st["file"], any(""), "file")
		eq(t, e.do("GET", "/api/live", nil).code, 200, "live")

		save := func(path string) resp {
			sha := e.get("/api/state")["settings"].(map[string]any)["sha"]
			return e.do("PUT", "/api/settings", map[string]any{"sha": sha, "helmfile": path, "concurrency": 3})
		}
		for path, why := range map[string]string{"helmfile.yaml": "whole path", dir: "no file at", filepath.Join(dir, "none.yaml"): "no file at"} {
			if r := save(path); r.code != 400 || !strings.Contains(string(r.body), why) {
				t.Errorf("%s: %d %s", path, r.code, r.body)
			}
		}
		file := filepath.Join(dir, "my-helmfile.yaml")
		if err := os.WriteFile(file, []byte(testHelmfile), 0o600); err != nil {
			t.Fatal(err)
		}
		eq(t, save(file).code, 200, "saved")
		got, _, err := tool.HelmfilePath()
		if err != nil || got != file || tool.Parallel() != 3 {
			t.Errorf("%q %v %d", got, err, tool.Parallel())
		}
		// Reload tries the new file; without helmfile on PATH it cannot be read, and the page says so.
		eq(t, e.do("POST", "/api/reload", map[string]any{}).code, 200, "reload")
		if p := e.get("/api/state")["problem"].(string); !strings.Contains(p, "helmfile build failed") {
			t.Errorf("problem: %s", p)
		}
	}
}

func TestPathOfTheCommandLineIsNotAskedFor(t *testing.T) {
	_, tool, dir := toolPage(t, "", "")
	tool.File = filepath.Join(dir, "typo.yaml")
	if _, err := tool.Build(nil); err == nil || !strings.Contains(err.Error(), "typo.yaml") {
		t.Errorf("%v", err)
	}
}

// Saving the panel changes its two fields and nothing else; an empty field leaves it to hfm.yaml.
func TestSettingsPanelKeepsTheRest(t *testing.T) {
	const rest = `products:
  shop:
    environments:
      live: {vault: kv-shop-01, kube_context: c1, namespace: shop, prod: true, postgres: s1}
pgp: {servers: {s1: {admin_host: pg.example.internal, app_host: pg.example.internal, app_port: 5432}}}
`
	e, tool, _ := toolPage(t, rest+"helmfile: {file: /x/helmfile.yaml, concurrency: 4, prod_confirmation: false, test_envs: [lab], environments: {dev: {test: true, contexts: [c1]}}}\n",
		"file: /own/helmfile.yaml\nconcurrency: 2\n")
	set := e.get("/api/state")["settings"].(map[string]any)
	eq(t, set["helmfile"], any("/x/helmfile.yaml"), "path")
	eq(t, set["hfm_yaml"], any(map[string]any{"helmfile": "/own/helmfile.yaml", "concurrency": 2.0}), "hfm.yaml")
	before, _ := tool.Shared.Get()
	put := func(body map[string]any) int {
		body["sha"] = set["sha"]
		return e.do("PUT", "/api/settings", body).code
	}
	eq(t, put(map[string]any{"helmfile": "", "concurrency": 101}), 409, "too many")
	eq(t, put(map[string]any{"helmfile": "", "concurrency": 0}), 200, "emptied")
	after, _ := tool.Shared.Get()
	before.Helmfile.File, before.Helmfile.Concurrency = "", 0
	eq(t, after, before, "the rest of the file")
	path, _, _ := tool.HelmfilePath()
	eq(t, path, "/own/helmfile.yaml", "hfm.yaml's path")
	eq(t, tool.Parallel(), 2, "hfm.yaml's number")
	eq(t, put(map[string]any{"helmfile": ""}), 409, "the file changed since")
}
