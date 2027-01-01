package hfm

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/run"
)

func eligible(d *Definition) bool {
	return d.Active && (d.Kind == "helm" || d.Kind == "oci") && len(d.Charts) == 1 && len(d.Versions) == 1
}

// VersionResult is one row of the Updates view.
type VersionResult struct {
	Index      int      `json:"index"`
	Label      string   `json:"label"`
	Chart      string   `json:"chart"`
	Kind       string   `json:"kind"`
	ActiveEnvs []string `json:"active_envs"`
	Error      *string  `json:"error,omitempty"`
	VersionSummary
}

type chartKey struct{ what, chart, version string }

// VersionManager checks chart versions and edits version lines in the Helmfile.
type VersionManager struct {
	state    *HelmfileState
	runner   run.Runner
	registry Registry
	mu       sync.Mutex
	results  map[int]*VersionResult
	charts   map[chartKey]map[string]any // a published version never changes
}

func NewVersionManager(state *HelmfileState, r run.Runner, reg Registry) *VersionManager {
	return &VersionManager{state: state, runner: r, registry: reg, results: map[int]*VersionResult{}, charts: map[chartKey]map[string]any{}}
}

func (v *VersionManager) Candidates() []*Definition {
	snap, err := v.state.Current()
	if err != nil {
		return nil
	}
	var out []*Definition
	for _, d := range snap.Definitions {
		if eligible(d) {
			out = append(out, d)
		}
	}
	return out
}

func (v *VersionManager) Results() []*VersionResult {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []*VersionResult{}
	for _, d := range v.Candidates() {
		if r, ok := v.results[d.Index]; ok {
			out = append(out, r)
		}
	}
	return out
}

func (v *VersionManager) result(index int) *VersionResult {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.results[index]
}

// Check looks up newer versions of the given definitions (all candidates when indexes is nil).
func (v *VersionManager) Check(indexes []int) ([]*VersionResult, error) {
	defs := v.Candidates()
	if indexes != nil {
		want := map[int]bool{}
		for _, i := range indexes {
			want[i] = true
		}
		var picked []*Definition
		for _, d := range defs {
			if want[d.Index] {
				picked = append(picked, d)
			}
		}
		defs = picked
	}
	snap, err := v.state.Current()
	if err != nil {
		return nil, err
	}
	var repos []string
	for _, d := range defs {
		if d.Kind == "helm" {
			repos = append(repos, strings.SplitN(d.Charts[0], "/", 2)[0])
		}
	}
	repoLock.Lock()
	err = PrepareRepos(v.runner, repos, snap.Repositories, func(string) {}, true, true)
	repoLock.Unlock()
	if err != nil {
		return nil, err
	}
	results := make([]*VersionResult, len(defs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, d := range defs {
		wg.Add(1)
		go func(i int, d *Definition) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = v.checkOne(d)
		}(i, d)
	}
	wg.Wait()
	v.mu.Lock()
	for _, r := range results {
		v.results[r.Index] = r
	}
	v.mu.Unlock()
	return results, nil
}

func (v *VersionManager) checkOne(d *Definition) *VersionResult {
	chart := d.Charts[0]
	res := &VersionResult{Index: d.Index, Label: d.Label, Chart: chart, Kind: d.Kind, ActiveEnvs: d.ActiveEnvs}
	fail := func(msg string) *VersionResult {
		res.Status, res.Error, res.Current, res.Newer = "error", &msg, d.Versions[0], []VersionInfo{}
		return res
	}
	var found []VersionInfo
	var err error
	if d.Kind == "oci" {
		var tags []string
		if tags, err = OCITags(v.registry, chart); err == nil {
			found = OCIVersions(tags)
		}
	} else {
		found, err = SearchVersions(v.runner, chart)
	}
	if err != nil {
		return fail(err.Error())
	}
	if len(found) == 0 {
		return fail("Chart not found in repo.")
	}
	res.VersionSummary = SummarizeVersions(d.Versions[0], found)
	if d.Kind == "oci" {
		// Tag lists carry no app version; read it from the two charts shown in the row.
		appVersion := func(version *string) *string {
			if version == nil {
				return nil
			}
			meta, err := v.cached("chart", chart, *version)
			if err != nil || meta["appVersion"] == nil {
				return nil
			}
			return sptr(str(meta["appVersion"]))
		}
		res.CurrentAppVersion = appVersion(&res.Current)
		res.LatestAppVersion = appVersion(res.Latest)
	}
	return res
}

func (v *VersionManager) cached(what, chart, version string) (map[string]any, error) {
	key := chartKey{what, chart, version}
	v.mu.Lock()
	if m, ok := v.charts[key]; ok {
		v.mu.Unlock()
		return m, nil
	}
	v.mu.Unlock()
	m, err := show(v.runner, what, chart, version)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	v.charts[key] = m
	v.mu.Unlock()
	return m, nil
}

type chartInfo struct {
	values    map[string]any
	subcharts []string
}

func (v *VersionManager) chartInfo(chart, version string) (chartInfo, error) {
	values, err := v.cached("values", chart, version)
	if err != nil {
		return chartInfo{}, err
	}
	meta, err := v.cached("chart", chart, version)
	if err != nil {
		return chartInfo{}, err
	}
	return chartInfo{values, SubchartKeys(meta)}, nil
}

// sources are the values files of the release in Helmfile order, each with the active envs that use it.
func (v *VersionManager) sources(d *Definition, base string) ([]Source, []map[string]any) {
	envsByFile := map[string][]string{}
	var files []string
	for _, env := range d.ActiveEnvs {
		for _, f := range d.Targets[env].Values {
			if _, ok := envsByFile[f]; !ok {
				files = append(files, f)
			}
			envsByFile[f] = append(envsByFile[f], env)
		}
	}
	var sources []Source
	entries := []map[string]any{}
	for _, f := range files {
		entry := map[string]any{"file": f, "envs": envsByFile[f], "status": "ok"}
		p := f
		if !filepath.IsAbs(p) {
			p = filepath.Join(base, f)
		}
		info, statErr := os.Stat(p)
		switch {
		case strings.HasSuffix(f, ".gotmpl"):
			entry["status"] = "templated" // needs helmfile to render; usually secrets
		case statErr != nil || !info.Mode().IsRegular():
			entry["status"] = "missing" // missingFileHandler: Warn
		default:
			data, err := os.ReadFile(p)
			var parsed any
			if err == nil {
				err = yaml.Unmarshal(data, &parsed)
			}
			parsed = normalize(parsed)
			m, isMap := parsed.(map[string]any)
			if err == nil && parsed != nil && !isMap {
				err = badRequest("not a YAML map")
			}
			if err != nil {
				msg := err.Error()
				if len(msg) > 300 {
					msg = msg[:300]
				}
				entry["status"], entry["error"] = "error", msg
			} else {
				if m == nil {
					m = map[string]any{}
				}
				sources = append(sources, Source{File: f, Envs: envsByFile[f], Values: m})
			}
		}
		entries = append(entries, entry)
	}
	return sources, entries
}

func (v *VersionManager) checkedFor(index int, current, to string) bool {
	r := v.result(index)
	if r == nil || r.Current != current {
		return false
	}
	for _, n := range r.Newer {
		if n.Version == to {
			return true
		}
	}
	return false
}

func (v *VersionManager) definition(index int) (*Snapshot, *Definition, error) {
	snap, err := v.state.Current()
	if err != nil {
		return nil, nil, err
	}
	if index < 0 || index >= len(snap.Definitions) || !eligible(snap.Definitions[index]) {
		return snap, nil, nil
	}
	return snap, snap.Definitions[index], nil
}

// ValuesDiff compares chart defaults of the current and target version with the release values.
func (v *VersionManager) ValuesDiff(index int, to string) (map[string]any, error) {
	snap, d, err := v.definition(index)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, badRequest("Release has no comparable chart version: %d", index)
	}
	current := d.Versions[0]
	if !v.checkedFor(index, current, to) {
		return nil, badRequest("%s: no recent version check for %s.", d.Label, to)
	}
	chart := d.Charts[0]
	var oldInfo, newInfo chartInfo
	var oldErr, newErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); oldInfo, oldErr = v.chartInfo(chart, current) }()
	go func() { defer wg.Done(); newInfo, newErr = v.chartInfo(chart, to) }()
	wg.Wait()
	if oldErr != nil {
		return nil, oldErr
	}
	if newErr != nil {
		return nil, newErr
	}
	sources, files := v.sources(d, filepath.Dir(snap.Path))
	set := map[string]bool{}
	for _, s := range append(append([]string{}, oldInfo.subcharts...), newInfo.subcharts...) {
		set[s] = true
	}
	subcharts := sortedKeys(set)
	out := map[string]any{"index": index, "label": d.Label, "chart": chart, "from": current, "to": to,
		"envs": d.ActiveEnvs, "files": files, "subcharts": subcharts}
	for k, val := range Classify(oldInfo.values, newInfo.values, sources, subcharts) {
		out[k] = val
	}
	return out, nil
}

// VersionChange is one version edit.
type VersionChange struct {
	Index int    `json:"index"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// Apply rewrites version lines in the Helmfile (quotes and comments kept), then reloads it; on a failed
// reload the old content is written back.
func (v *VersionManager) Apply(changes []VersionChange) ([]int, error) {
	snap, err := v.state.Current()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(snap.Path)
	if err != nil {
		return nil, StateError("Could not read Helmfile: %v", err)
	}
	text := string(data)
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != snap.SHA256 {
		return nil, StateError("Helmfile changed on disk; press Reload first.")
	}
	lines := strings.SplitAfter(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	blocks := snap.Blocks // the file is still the one they were read from
	if blocks == nil {
		return nil, StateError("The release blocks in the file cannot be matched with the rendered releases, so hfm does not edit this Helmfile. Change the version by hand.")
	}
	changed := []int{}
	for _, c := range changes {
		if !versionRE.MatchString(c.To) {
			return nil, badRequest("Invalid version: %s", c.To)
		}
		_, d, _ := v.definition(c.Index)
		if d == nil {
			return nil, badRequest("Release version cannot be updated: %d", c.Index)
		}
		if !v.checkedFor(c.Index, c.From, c.To) {
			return nil, badRequest("%s: no recent version check for %s.", d.Label, c.To)
		}
		lineNo := blocks[c.Index].VersionLine
		if lineNo < 0 {
			return nil, StateError("%s: version line not found.", d.Label)
		}
		raw := lines[lineNo]
		ending := raw[len(strings.TrimRight(raw, "\r\n")):]
		m := matchVersionLine(strings.TrimRight(raw, "\r\n"))
		if m == nil || m.value != c.From {
			return nil, StateError("%s: version in file is not the expected value (%s).", d.Label, c.From)
		}
		lines[lineNo] = m.head + m.quote + c.To + m.quote + m.tail + ending
		changed = append(changed, c.Index)
	}
	if len(changed) == 0 {
		return nil, badRequest("No changes selected.")
	}
	if err := writeAtomic(snap.Path, strings.Join(lines, "")); err != nil {
		return nil, err
	}
	if _, err := v.state.Load(); err != nil {
		_ = writeAtomic(snap.Path, text)
		_, _ = v.state.Load()
		return nil, err
	}
	v.mu.Lock()
	for _, i := range changed {
		delete(v.results, i)
	}
	v.mu.Unlock()
	return changed, nil
}

func writeAtomic(path, content string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.WriteString(content)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, info.Mode().Perm())
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}
