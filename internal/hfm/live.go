package hfm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/run"
)

var chartVersionRE = regexp.MustCompile(`^(.+?)-(v?\d[0-9A-Za-z.+_-]*)$`)

// Worst first: the definition summary takes the first state present among its installations.
var liveSeverity = []string{"error", "unreachable", "missing", "failed", "drift", "pending", "unknown", "ok"}

// SplitChart splits a helm list "chart" column (name-version).
func SplitChart(chart, expected string) (string, string) {
	if expected != "" && strings.HasPrefix(chart, expected+"-") {
		return expected, chart[len(expected)+1:]
	}
	if m := chartVersionRE.FindStringSubmatch(chart); m != nil {
		return m[1], m[2]
	}
	return chart, ""
}

func chartBasename(chart string) string {
	chart = strings.TrimRight(filepath.ToSlash(chart), "/")
	return chart[strings.LastIndex(chart, "/")+1:]
}

func localChartMeta(base, chart string) (string, string) {
	path := chart
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, chart)
	}
	data, err := os.ReadFile(filepath.Join(path, "Chart.yaml"))
	if err != nil {
		return "", ""
	}
	var meta map[string]any
	if yaml.Unmarshal(data, &meta) != nil {
		return "", ""
	}
	version := ""
	if meta["version"] != nil {
		version = str(meta["version"])
	}
	return str(meta["name"]), version
}

type contextScan struct {
	At          float64
	Error       *string
	Unreachable bool // the API server did not answer (as opposed to helm failing on a reachable cluster)
	Releases    map[[2]string]map[string]any
}

// LiveStatus is the read-only cluster status: deployed chart version per installation (helm list).
type LiveStatus struct {
	state    *HelmfileState
	runner   run.Runner
	mu       sync.Mutex
	contexts map[string]*contextScan
}

func NewLiveStatus(state *HelmfileState, r run.Runner) *LiveStatus {
	return &LiveStatus{state: state, runner: r, contexts: map[string]*contextScan{}}
}

// AllContexts are the kube contexts of all installations; "" means the current kube context.
func (l *LiveStatus) AllContexts() []string {
	snap, err := l.state.Current()
	if err != nil {
		return nil
	}
	set := map[string]bool{}
	for _, d := range snap.Definitions {
		for _, i := range d.Installations {
			set[i.Context] = true
		}
	}
	out := make([]string, 0, len(set))
	for c := range set {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

func (l *LiveStatus) fetch(context string) *contextScan {
	fail := func(msg string, unreachable bool) *contextScan {
		return &contextScan{At: now(), Error: &msg, Unreachable: unreachable, Releases: map[[2]string]map[string]any{}}
	}
	// helm list has no request timeout of its own and hangs for a minute on a cluster that is down.
	if why := probeContext(l.runner, context); why != "" {
		return fail(unreachableMessage(context)+": "+firstLine(why), true)
	}
	cmd := []string{"helm", "list", "-A"}
	if context != "" {
		cmd = append(cmd, "--kube-context", context)
	}
	cmd = append(cmd, "--max", "5000", "-o", "json")
	res := l.runner.Run(cmd, "", 60*time.Second)
	code, out := res.Code, res.Stdout
	if code != 0 {
		msg := tailStr(strings.TrimSpace(res.Output()), 500)
		if msg == "" {
			msg = "helm list failed."
		}
		return fail(msg, code == 124 || looksUnreachable(msg))
	}
	var items []map[string]any
	if i := strings.Index(out, "["); i >= 0 {
		if err := json.Unmarshal([]byte(out[i:]), &items); err != nil {
			return fail("Could not parse helm list output.", false)
		}
	}
	scan := &contextScan{At: now(), Releases: map[[2]string]map[string]any{}}
	for _, item := range items {
		scan.Releases[[2]string{str(item["namespace"]), str(item["name"])}] = item
	}
	return scan
}

func (l *LiveStatus) Refresh(contexts []string) map[string]any {
	known := l.AllContexts()
	wanted := []string{}
	if len(contexts) == 0 {
		wanted = known
	} else {
		for _, c := range contexts {
			for _, k := range known {
				if c == k {
					wanted = append(wanted, c)
					break
				}
			}
		}
	}
	results := make([]*contextScan, len(wanted))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, c := range wanted {
		wg.Add(1)
		go func(i int, c string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = l.fetch(c)
		}(i, c)
	}
	wg.Wait()
	inUse := map[string]bool{}
	for _, c := range known {
		inUse[c] = true
	}
	l.mu.Lock()
	for i, c := range wanted {
		l.contexts[c] = results[i]
	}
	// Drop contexts no release uses any more (changed kubeContext, removed environment).
	for c := range l.contexts {
		if !inUse[c] {
			delete(l.contexts, c)
		}
	}
	l.mu.Unlock()
	return l.Report()
}

func (l *LiveStatus) Report() map[string]any {
	snap, err := l.state.Current()
	if err != nil {
		return map[string]any{"contexts": map[string]any{}, "definitions": map[string]any{}}
	}
	base := filepath.Dir(snap.Path)
	l.mu.Lock()
	contexts := make(map[string]*contextScan, len(l.contexts))
	for _, d := range snap.Definitions {
		for _, inst := range d.Installations {
			if v, ok := l.contexts[inst.Context]; ok {
				contexts[inst.Context] = v // only contexts the current Helmfile uses
			}
		}
	}
	l.mu.Unlock()
	defs := map[int]any{}
	for _, d := range snap.Definitions {
		if len(d.Installations) == 0 {
			continue
		}
		rows := make([]map[string]any, 0, len(d.Installations))
		counts := map[string]int{}
		deployed := map[string]bool{}
		for _, inst := range d.Installations {
			row := installationRow(d, inst, contexts[inst.Context], base)
			rows = append(rows, row)
			counts[row["state"].(string)]++
			if v, ok := row["deployed"].(string); ok && v != "" {
				deployed[v] = true
			}
		}
		state := "ok"
		for _, s := range liveSeverity {
			if counts[s] > 0 {
				state = s
				break
			}
		}
		defs[d.Index] = map[string]any{"state": state, "counts": counts, "deployed_versions": sortedKeys(deployed), "installations": rows}
	}
	ctxOut := map[string]any{}
	for c, v := range contexts {
		ctxOut[c] = map[string]any{"at": v.At, "error": v.Error, "unreachable": v.Unreachable}
	}
	return map[string]any{"contexts": ctxOut, "definitions": defs}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func installationRow(d *Definition, inst *Installation, ctx *contextScan, base string) map[string]any {
	expected := ""
	desired := map[string]bool{}
	for _, env := range inst.Envs {
		t := d.Targets[env]
		switch d.Kind {
		case "local-helm":
			name, version := localChartMeta(base, t.Chart)
			if expected == "" {
				expected = name
			}
			if version != "" {
				desired[version] = true
			}
		case "helm", "oci":
			expected = chartBasename(t.Chart)
			if t.Version != nil && *t.Version != "" {
				desired[*t.Version] = true
			}
		}
	}
	row := map[string]any{"id": inst.ID, "context": inst.Context, "namespace": inst.Namespace, "name": inst.Name,
		"envs": inst.Envs, "desired": sortedKeys(desired), "deployed": nil, "chart": nil, "app_version": nil,
		"status": nil, "revision": nil, "updated": nil, "error": nil}
	if ctx == nil {
		row["state"] = "pending"
		return row
	}
	if ctx.Error != nil {
		row["state"], row["error"] = "error", *ctx.Error
		if ctx.Unreachable {
			row["state"] = "unreachable"
		}
		return row
	}
	item := ctx.Releases[[2]string{inst.Namespace, inst.Name}]
	if item == nil && inst.Namespace == "" {
		var same []map[string]any
		for k, v := range ctx.Releases {
			if k[1] == inst.Name {
				same = append(same, v)
			}
		}
		if len(same) == 1 {
			item = same[0]
		}
	}
	if item == nil {
		row["state"] = "missing"
		return row
	}
	chart := str(item["chart"])
	_, version := SplitChart(chart, expected)
	row["chart"], row["status"], row["revision"], row["updated"] = chart, item["status"], item["revision"], item["updated"]
	if a := str(item["app_version"]); a != "" {
		row["app_version"] = a
	}
	if d.Kind != "kustomize" && version != "" {
		row["deployed"] = version
	}
	switch {
	case item["status"] != "deployed":
		row["state"] = "failed"
	case d.Kind == "kustomize" || len(desired) == 0 || version == "":
		row["state"] = "unknown"
	case desired[version]:
		row["state"] = "ok"
	default:
		row["state"] = "drift"
	}
	return row
}
