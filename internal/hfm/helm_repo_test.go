package hfm

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/run"
)

type repoRunner struct {
	calls [][]string
	reply func([]string) run.Result
}

func (r *repoRunner) Run(cmd []string, _ string, _ time.Duration) run.Result {
	r.calls = append(r.calls, append([]string(nil), cmd...))
	return r.reply(cmd)
}

func (*repoRunner) Stream([]string, string, func(string), func(run.Process)) int {
	panic("unexpected stream")
}

func TestEnsureRepoCharts(t *testing.T) {
	tests := []struct {
		name        string
		results     []run.Result
		allowUpdate bool
		wantUpdates int
		wantError   string
	}{
		{"cached version", []run.Result{{Stdout: `[{"name":"r/chart"}]`}}, true, 0, ""},
		{"refresh missing version", []run.Result{{Stdout: `[]`}, {Stdout: "updated"}, {Stdout: `[{"name":"r/chart"}]`}}, true, 1, ""},
		{"still missing", []run.Result{{Stdout: `[]`}, {Stdout: "updated"}, {Stdout: `[]`}}, true, 1, "not found after"},
		{"apply must not refresh", []run.Result{{Stdout: `[]`}}, false, 0, "run the diff again"},
		{"search fails", []run.Result{{Code: 1, Stderr: "search failed"}}, true, 0, "search failed"},
		{"update fails", []run.Result{{Stdout: `[]`}, {Code: 1, Stderr: "network failure"}}, true, 1, "network failure"},
		{"update reports failure with success exit", []run.Result{{Stdout: `[]`}, {Stdout: `...Unable to get an update from the "r" chart repository`}}, true, 1, "Unable to get an update"},
		{"similarly named chart", []run.Result{{Stdout: `[{"name":"r/chart-extra"}]`}}, false, 0, "run the diff again"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &repoRunner{}
			r.reply = func(_ []string) run.Result {
				i := len(r.calls) - 1
				if i >= len(tt.results) {
					t.Fatal("unexpected command", r.calls[i])
				}
				return tt.results[i]
			}
			err := ensureRepoCharts(r, []repoChart{{chart: "r/chart", version: "1.0.0"}}, func(string) {}, tt.allowUpdate)
			if (err == nil) != (tt.wantError == "") || err != nil && !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("error = %v, want %q", err, tt.wantError)
			}
			updates := 0
			for _, c := range r.calls {
				if prefix(c, "helm", "repo", "update") {
					updates++
				}
				if prefix(c, "helm", "search", "repo") && !reflect.DeepEqual(c[len(c)-2:], []string{"--version", "1.0.0"}) {
					t.Fatalf("version missing from search: %v", c)
				}
			}
			if updates != tt.wantUpdates {
				t.Fatalf("got %d updates, want %d", updates, tt.wantUpdates)
			}
		})
	}
}

func TestPrepareReposErrors(t *testing.T) {
	for _, tt := range []struct {
		name, output, want string
		code               int
	}{
		{"different URL", `[{"name":"r","url":"https://other.example"}]`, "different URL", 0},
		{"invalid list", `invalid`, "could not parse", 0},
		{"list failed", "permission denied", "permission denied", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := &repoRunner{reply: func([]string) run.Result { return run.Result{Code: tt.code, Stdout: tt.output} }}
			err := PrepareRepos(r, []string{"r"}, map[string]string{"r": "https://example.com"}, func(string) {}, false, true)
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(r.calls) != 1 {
				t.Fatalf("error %v, calls %v", err, r.calls)
			}
		})
	}
}

func TestHelmRepoCacheLocally(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	var requests atomic.Int32
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if fail.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path != "/index.yaml" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "apiVersion: v1\nentries:\n  chart:\n  - apiVersion: v2\n    name: chart\n    version: 1.0.0\n    urls: [chart-1.0.0.tgz]\n")
	}))
	defer srv.Close()
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	r := run.New(map[string]string{
		"HELM_REPOSITORY_CONFIG": filepath.Join(dir, "repositories.yaml"),
		"HELM_REPOSITORY_CACHE":  cache,
		"HELM_CONFIG_HOME":       filepath.Join(dir, "config"),
		"HELM_CACHE_HOME":        filepath.Join(dir, "helm-cache"),
		"HELM_DATA_HOME":         filepath.Join(dir, "data"),
	})
	log := func(string) {}
	urls := map[string]string{"r": srv.URL}
	charts := []repoChart{{chart: "r/chart", version: "1.0.0"}}
	if err := PrepareRepos(r, []string{"r"}, urls, log, false, true); err != nil {
		t.Fatal(err)
	}
	if err := ensureRepoCharts(r, charts, log, true); err != nil {
		t.Fatal(err)
	}
	first := requests.Load()
	if first != 1 {
		t.Fatalf("repo add should fetch index once, got %d", first)
	}
	if err := ensureRepoCharts(r, charts, log, true); err != nil || requests.Load() != first {
		t.Fatalf("cached chart: %v, requests %d", err, requests.Load())
	}
	if err := os.Remove(filepath.Join(cache, "r-index.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := ensureRepoCharts(r, charts, log, false); err == nil || requests.Load() != first {
		t.Fatalf("apply should fail without refreshing: %v, requests %d", err, requests.Load())
	}
	if err := ensureRepoCharts(r, charts, log, true); err != nil || requests.Load() != first+1 {
		t.Fatalf("missing index refresh: %v, requests %d", err, requests.Load())
	}
	if err := PrepareRepos(r, []string{"r"}, urls, log, true, true); err != nil || requests.Load() != first+2 {
		t.Fatalf("version check refresh: %v, requests %d", err, requests.Load())
	}
	fail.Store(true)
	if err := PrepareRepos(r, []string{"r"}, urls, log, true, true); err == nil {
		t.Fatal("repository update failure was ignored")
	}
}
