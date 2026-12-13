// Package hfm is a local web UI for an existing Helmfile: release/environment selection, batch diff,
// diff → confirm → apply and chart version updates. It runs only helmfile and helm.
package hfm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/core/server"
)

var (
	releasesRE    = regexp.MustCompile(`^releases:\s*(#.*)?$`)
	versionLineRE = regexp.MustCompile(`^(    version:\s*)(["']?)([^"'\s#]+)(["']?)(\s*(#.*)?)$`)
	installedRE   = regexp.MustCompile(`^    installed:\s*(.*?)\s*$`)
	nameCommentRE = regexp.MustCompile(`\s+#\s?(.*)$`)
	docSplitRE    = regexp.MustCompile(`(?m)^---\s*$`)
	// helm prints OCI pull progress on stderr, and Run merges stderr into the output, so these lines can land
	// anywhere inside YAML that helm/helmfile print.
	pullLinesRE = regexp.MustCompile(`(?m)^(?:Pulling \S+[^\n]*|Pulled: \S+|Digest: \S+)\n?`)
)

const releaseStart = "  - name:"

// StateError is a problem with the Helmfile or its state (HTTP 409).
func StateError(format string, a ...any) error { return server.Conflict(format, a...) }

func stripPullLines(s string) string { return pullLinesRE.ReplaceAllString(s, "") }

// Rendered is one release of one environment, from `helmfile build`.
type Rendered struct {
	Env       string            `json:"env"`
	Index     int               `json:"index"`
	Name      string            `json:"name"`
	Namespace string            `json:"namespace"`
	Chart     string            `json:"chart"`
	Version   *string           `json:"version"`
	Context   string            `json:"context"`
	Installed bool              `json:"installed"`
	Labels    map[string]string `json:"labels"`
	Needs     []string          `json:"needs"`
	Values    []string          `json:"values"`
}

func (r *Rendered) InstallationID() string {
	return fmt.Sprintf("%d:%s/%s/%s", r.Index, r.Context, r.Namespace, r.Name)
}

func (r *Rendered) MarshalJSON() ([]byte, error) {
	type plain Rendered
	return json.Marshal(struct {
		*plain
		InstallationID string `json:"installation_id"`
	}{(*plain)(r), r.InstallationID()})
}

// RawBlock is a release block in the Helmfile text.
type RawBlock struct {
	Start, End  int
	Comment     *string
	Installed   *string
	VersionLine int // -1 when the block has no version line
}

type Installation struct {
	ID        string   `json:"id"`
	Context   string   `json:"context"`
	Namespace string   `json:"namespace"`
	Name      string   `json:"name"`
	Envs      []string `json:"envs"`
	Prod      bool     `json:"prod"`
}

// Definition is a release block across all environments.
type Definition struct {
	Index         int                  `json:"index"`
	Label         string               `json:"label"`
	Names         []string             `json:"names"`
	Comment       *string              `json:"comment"`
	Charts        []string             `json:"charts"`
	Kind          string               `json:"kind"`
	Versions      []string             `json:"versions"`
	InstalledExpr string               `json:"installed_expr"`
	Active        bool                 `json:"active"`
	ActiveEnvs    []string             `json:"active_envs"`
	Installations []*Installation      `json:"installations"`
	Needs         []string             `json:"needs"`
	Targets       map[string]*Rendered `json:"targets"`
}

type Snapshot struct {
	Path         string
	SHA256       string
	LoadedAt     float64
	EnvNames     []string
	Envs         map[string]map[string]any
	Repositories map[string]string
	Rendered     map[string][]*Rendered
	Blocks       []RawBlock
	Definitions  []*Definition
	// Failed are environments whose `helmfile build` failed; they are left out of EnvNames so one broken
	// environment does not take the others down.
	Failed []EnvFailure
}

// EnvFailure is an environment that could not be rendered.
type EnvFailure struct {
	Name  string `json:"name"`
	Error string `json:"error"`
}

func now() float64 { return float64(time.Now().UnixNano()) / 1e9 }

func splitLines(text string) []string {
	text = strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// ReleaseBlocks finds the release blocks ("  - name:" under "releases:") in the Helmfile text.
func ReleaseBlocks(text string) ([]RawBlock, error) {
	lines := splitLines(text)
	start := -1
	for i, l := range lines {
		if releasesRE.MatchString(l) {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, StateError("No 'releases:' section found in Helmfile.")
	}
	var starts []int
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], releaseStart) {
			starts = append(starts, i)
		}
	}
	blocks := make([]RawBlock, 0, len(starts))
	for n, s := range starts {
		e := len(lines)
		if n+1 < len(starts) {
			e = starts[n+1]
		}
		b := RawBlock{Start: s, End: e, VersionLine: -1}
		if m := nameCommentRE.FindStringSubmatch(lines[s][len(releaseStart):]); m != nil {
			c := strings.TrimSpace(m[1])
			b.Comment = &c
		}
		for i := s; i < e; i++ {
			if m := installedRE.FindStringSubmatch(lines[i]); m != nil {
				v := m[1]
				b.Installed = &v
			}
			if matchVersionLine(lines[i]) != nil {
				b.VersionLine = i
			}
		}
		blocks = append(blocks, b)
	}
	return blocks, nil
}

// versionLine is a parsed "    version: x" line.
type versionLine struct{ head, quote, value, tail string }

func matchVersionLine(line string) *versionLine {
	m := versionLineRE.FindStringSubmatch(line)
	if m == nil || m[2] != m[4] {
		return nil
	}
	return &versionLine{head: m[1], quote: m[2], value: m[3], tail: m[5]}
}

// EnvironmentNames returns the environments of the first template-free document, in file order.
func EnvironmentNames(text string) ([]string, error) {
	for _, doc := range docSplitRE.Split(text, -1) {
		if !strings.Contains(doc, "environments:") || strings.Contains(doc, "{{") {
			continue
		}
		var root yaml.Node
		if err := yaml.Unmarshal([]byte(doc), &root); err != nil || len(root.Content) == 0 {
			continue
		}
		envs := mapValue(root.Content[0], "environments")
		if envs == nil || envs.Kind != yaml.MappingNode {
			continue
		}
		var names []string
		for i := 0; i+1 < len(envs.Content); i += 2 {
			names = append(names, envs.Content[i].Value)
		}
		if len(names) > 0 {
			return names, nil
		}
	}
	return nil, StateError("No template-free 'environments:' section found.")
}

func mapValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// str converts a YAML scalar to text the way Python's str() would for the common cases.
func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

func mergeEnvValues(raw any) map[string]any {
	out := map[string]any{}
	m, _ := raw.(map[string]any)
	values, _ := m["values"].([]any)
	for _, item := range values {
		if d, ok := item.(map[string]any); ok {
			for k, v := range d {
				out[k] = v
			}
		}
	}
	return out
}

// ParseBuild parses `helmfile build` output of one environment.
func ParseBuild(env, output string) (map[string]any, map[string]string, []*Rendered, error) {
	dec := yaml.NewDecoder(strings.NewReader(stripPullLines(output)))
	envs := map[string]any{}
	repos := map[string]string{}
	var releases []map[string]any
	defaultContext := "" // helmDefaults.kubeContext applies to releases without their own
	docs := 0
	for {
		var doc any
		if err := dec.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, nil, nil, StateError("%s: could not parse helmfile build output: %v", env, err)
		}
		d, ok := normalize(doc).(map[string]any)
		if !ok {
			continue
		}
		docs++
		if e, ok := d["environments"].(map[string]any); ok {
			for k, v := range e {
				envs[k] = v
			}
		}
		if hd, ok := d["helmDefaults"].(map[string]any); ok && str(hd["kubeContext"]) != "" {
			defaultContext = str(hd["kubeContext"])
		}
		if rs, ok := d["repositories"].([]any); ok {
			for _, r := range rs {
				if m, ok := r.(map[string]any); ok && str(m["name"]) != "" {
					repos[str(m["name"])] = str(m["url"])
				}
			}
		}
		if rs, ok := d["releases"].([]any); ok {
			for _, r := range rs {
				if m, ok := r.(map[string]any); ok {
					releases = append(releases, m)
				} else {
					releases = append(releases, map[string]any{})
				}
			}
		}
	}
	if docs == 0 {
		return nil, nil, nil, StateError("%s: helmfile build returned empty output.", env)
	}
	rendered := make([]*Rendered, 0, len(releases))
	for i, r := range releases {
		rel := &Rendered{
			Env: env, Index: i, Name: str(r["name"]), Namespace: str(r["namespace"]), Chart: str(r["chart"]),
			Context: str(r["kubeContext"]), Installed: r["installed"] != false,
			Labels: map[string]string{}, Needs: []string{}, Values: []string{},
		}
		if rel.Context == "" {
			rel.Context = defaultContext
		}
		if v, ok := r["version"]; ok && v != nil {
			s := str(v)
			rel.Version = &s
		}
		if labels, ok := r["labels"].(map[string]any); ok {
			for k, v := range labels {
				rel.Labels[k] = str(v)
			}
		}
		if needs, ok := r["needs"].([]any); ok {
			for _, n := range needs {
				rel.Needs = append(rel.Needs, str(n))
			}
		}
		if values, ok := r["values"].([]any); ok {
			for _, v := range values {
				if s, ok := v.(string); ok {
					rel.Values = append(rel.Values, s)
				}
			}
		}
		rendered = append(rendered, rel)
	}
	return envs, repos, rendered, nil
}

func chartKind(chart string, repos map[string]string, base string) string {
	if strings.HasPrefix(chart, "oci://") {
		return "oci"
	}
	first := strings.SplitN(chart, "/", 2)[0]
	if _, ok := repos[first]; ok && strings.Contains(chart, "/") && !strings.HasPrefix(chart, ".") && !strings.HasPrefix(chart, "/") {
		return "helm"
	}
	path := chart
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, chart)
	}
	if _, err := os.Stat(filepath.Join(path, "Chart.yaml")); err == nil {
		return "local-helm"
	}
	return "kustomize"
}

// selectorFor builds the helmfile -l selector of a release and checks it matches only that release.
func selectorFor(release *Rendered, envReleases []*Rendered) (string, error) {
	labels := release.Labels
	name := labels["name"]
	if name == "" {
		name = release.Name
	}
	parts := []string{"name=" + name}
	wanted := [][2]string{{"name", name}}
	if ns := labels["namespace"]; ns != "" {
		parts = append(parts, "namespace="+ns)
		wanted = append(wanted, [2]string{"namespace", ns})
	}
	if ch := labels["chart"]; ch != "" {
		parts = append(parts, "chart="+ch)
		wanted = append(wanted, [2]string{"chart", ch})
	}
	var matches []*Rendered
	for _, r := range envReleases {
		ok := true
		for _, kv := range wanted {
			v, has := r.Labels[kv[0]]
			if !has {
				v = ""
				if kv[0] == "name" {
					v = r.Name
				}
			}
			if v != kv[1] {
				ok = false
				break
			}
		}
		if ok {
			matches = append(matches, r)
		}
	}
	sel := strings.Join(parts, ",")
	if len(matches) != 1 || matches[0] != release {
		return "", StateError("%s/%s: selector does not match a single release (%s).", release.Env, release.Name, sel)
	}
	return sel, nil
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

// HelmfileState holds the rendered Helmfile; Load re-renders it.
type HelmfileState struct {
	mu   sync.Mutex
	path string
	// PathProvider, when set, is asked for the file on every Load (Reload picks up a changed config).
	PathProvider func() string
	Runner       run.Runner
	// TestEnvs are environments that never need prod confirmation, besides those with tier: test.
	TestEnvs []string
	snap     *Snapshot
}

func NewState(path string, runner run.Runner) *HelmfileState {
	return &HelmfileState{path: absPath(path), Runner: runner}
}

func absPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		p = a
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}

func (s *HelmfileState) Path() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.path
}

func (s *HelmfileState) Cwd() string { return filepath.Dir(s.Path()) }

// IsProdEnv: only explicitly test-tier environments skip production confirmation.
func (s *HelmfileState) IsProdEnv(name string, values map[string]any) bool {
	for _, t := range s.TestEnvs {
		if t == name {
			return false
		}
	}
	return values["tier"] != "test"
}

func (s *HelmfileState) Helmfile(env string, args ...string) []string {
	return append([]string{"helmfile", "--no-color", "-f", s.Path(), "-e", env}, args...)
}

func (s *HelmfileState) Load() (*Snapshot, error) {
	if s.PathProvider != nil {
		next := absPath(s.PathProvider())
		s.mu.Lock()
		old := s.path
		s.path = next
		s.mu.Unlock()
		if next != old {
			snap, err := s.load()
			if err != nil {
				s.mu.Lock()
				s.path = old // keep serving the file the current snapshot came from
				s.mu.Unlock()
			}
			return snap, err
		}
	}
	return s.load()
}

func (s *HelmfileState) load() (*Snapshot, error) {
	path := s.Path()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, StateError("Helmfile not found: %s", path)
	}
	text := string(data)
	names, err := EnvironmentNames(text)
	if err != nil {
		return nil, err
	}
	blocks, err := ReleaseBlocks(text)
	if err != nil {
		return nil, err
	}
	type result struct {
		envs     map[string]any
		repos    map[string]string
		releases []*Rendered
		err      error
	}
	results := make([]result, len(names))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, env := range names {
		wg.Add(1)
		go func(i int, env string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			res := s.Runner.Run(s.Helmfile(env, "build"), filepath.Dir(path), 120*time.Second)
			if res.Code != 0 {
				results[i].err = StateError("%s: helmfile build failed:\n%s", env, tailStr(strings.TrimSpace(res.Output()), 4000))
				return
			}
			r := &results[i]
			r.envs, r.repos, r.releases, r.err = ParseBuild(env, res.Stdout)
		}(i, env)
	}
	wg.Wait()
	snap := &Snapshot{Path: path, LoadedAt: now(), Envs: map[string]map[string]any{},
		Repositories: map[string]string{}, Rendered: map[string][]*Rendered{}, Blocks: blocks}
	sum := sha256.Sum256(data)
	snap.SHA256 = hex.EncodeToString(sum[:])
	var firstErr error
	for i, env := range names {
		r := results[i]
		if r.err != nil {
			if firstErr == nil {
				firstErr = r.err
			}
			snap.Failed = append(snap.Failed, EnvFailure{Name: env, Error: r.err.Error()})
			continue
		}
		for k, v := range r.repos {
			snap.Repositories[k] = v
		}
		snap.Rendered[env] = r.releases
		if len(snap.EnvNames) == 0 { // every build carries the values of all environments
			for _, n := range names {
				snap.Envs[n] = mergeEnvValues(r.envs[n])
			}
		}
		snap.EnvNames = append(snap.EnvNames, env)
	}
	if len(snap.EnvNames) == 0 {
		return nil, firstErr
	}
	defs, err := s.buildDefinitions(snap)
	if err != nil {
		return nil, err
	}
	snap.Definitions = defs
	s.mu.Lock()
	s.snap = snap
	s.mu.Unlock()
	return snap, nil
}

func tailStr(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func (s *HelmfileState) buildDefinitions(snap *Snapshot) ([]*Definition, error) {
	count := -1
	for _, env := range snap.EnvNames {
		n := len(snap.Rendered[env])
		if count >= 0 && n != count {
			return nil, StateError("Environments rendered different release counts; definitions cannot be matched.")
		}
		count = n
	}
	if count != len(snap.Blocks) {
		return nil, StateError("Rendered release count (%d) does not match release blocks in the file (%d).", count, len(snap.Blocks))
	}
	base := filepath.Dir(snap.Path)
	defs := make([]*Definition, 0, count)
	for i := 0; i < count; i++ {
		var perEnv, active []*Rendered
		for _, env := range snap.EnvNames {
			r := snap.Rendered[env][i]
			perEnv = append(perEnv, r)
			if r.Installed {
				active = append(active, r)
			}
		}
		shown := active
		if len(shown) == 0 {
			shown = perEnv
		}
		d := &Definition{Index: i, Names: []string{}, Charts: []string{}, Versions: []string{}, ActiveEnvs: []string{},
			Installations: []*Installation{}, Needs: []string{}, Targets: map[string]*Rendered{}, Active: len(active) > 0}
		for _, r := range shown {
			d.Names = appendUnique(d.Names, r.Name)
			d.Charts = appendUnique(d.Charts, r.Chart)
			if r.Version != nil && *r.Version != "" {
				d.Versions = appendUnique(d.Versions, *r.Version)
			}
		}
		insts := map[string]*Installation{}
		for _, r := range active {
			id := r.InstallationID()
			inst := insts[id]
			if inst == nil {
				inst = &Installation{ID: id, Context: r.Context, Namespace: r.Namespace, Name: r.Name, Envs: []string{}}
				insts[id] = inst
				d.Installations = append(d.Installations, inst)
			}
			inst.Envs = append(inst.Envs, r.Env)
			inst.Prod = inst.Prod || s.IsProdEnv(r.Env, snap.Envs[r.Env])
			d.ActiveEnvs = append(d.ActiveEnvs, r.Env)
			for _, n := range r.Needs {
				d.Needs = appendUnique(d.Needs, n)
			}
		}
		for _, r := range perEnv {
			d.Targets[r.Env] = r
		}
		d.Label = strings.Join(d.Names, " / ")
		block := snap.Blocks[i]
		d.Comment = block.Comment
		d.InstalledExpr = "true"
		if block.Installed != nil {
			d.InstalledExpr = *block.Installed
		}
		d.Kind = "unknown"
		if len(d.Charts) > 0 {
			d.Kind = chartKind(d.Charts[0], snap.Repositories, base)
		}
		defs = append(defs, d)
	}
	return defs, nil
}

func (s *HelmfileState) Current() (*Snapshot, error) {
	s.mu.Lock()
	snap := s.snap
	s.mu.Unlock()
	if snap == nil {
		return s.Load()
	}
	return snap, nil
}

// Target returns the release of one env and its selector; it must be installed there.
func (s *HelmfileState) Target(index int, env string) (*Rendered, string, error) {
	snap, err := s.Current()
	if err != nil {
		return nil, "", err
	}
	releases, ok := snap.Rendered[env]
	if !ok {
		return nil, "", StateError("Unknown environment: %s", env)
	}
	if index < 0 || index >= len(releases) {
		return nil, "", StateError("Unknown release: %d", index)
	}
	r := releases[index]
	if !r.Installed {
		return nil, "", StateError("%s/%s: installed=false, cannot run.", env, r.Name)
	}
	sel, err := selectorFor(r, releases)
	return r, sel, err
}

// VerifySelector checks with `helmfile list` that the selector picks exactly this installed release.
func (s *HelmfileState) VerifySelector(r *Rendered, selector string) error {
	res := s.Runner.Run(s.Helmfile(r.Env, "-l", selector, "list", "--skip-charts", "--output", "json"), s.Cwd(), 120*time.Second)
	out := res.Stdout
	if res.Code != 0 {
		return StateError("Selector verification failed: %s", tailStr(strings.TrimSpace(res.Output()), 2000))
	}
	var matches []map[string]any
	if start := strings.Index(out, "["); start >= 0 {
		if err := json.Unmarshal([]byte(out[start:]), &matches); err != nil {
			return StateError("Could not parse helmfile list output.")
		}
	}
	ok := len(matches) == 1 && matches[0]["installed"] == true && matches[0]["name"] == r.Name && str(matches[0]["namespace"]) == r.Namespace
	if !ok {
		return StateError("Selector does not match exactly one installed release: %s", selector)
	}
	return nil
}

func (s *HelmfileState) Public() (map[string]any, error) {
	snap, err := s.Current()
	if err != nil {
		return nil, err
	}
	envs := make([]map[string]any, 0, len(snap.EnvNames))
	for _, n := range snap.EnvNames {
		e := map[string]any{"name": n}
		for k, v := range snap.Envs[n] {
			e[k] = v
		}
		e["prod"] = s.IsProdEnv(n, snap.Envs[n])
		envs = append(envs, e)
	}
	failed := snap.Failed
	if failed == nil {
		failed = []EnvFailure{}
	}
	return map[string]any{"file": snap.Path, "loaded_at": snap.LoadedAt, "envs": envs, "definitions": snap.Definitions,
		"failed_envs": failed}, nil
}

// normalize turns decoded YAML into JSON-friendly values: maps with string keys, []any, int64/float64.
func normalize(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalize(val)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[fmt.Sprint(k)] = normalize(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = normalize(val)
		}
		return out
	case int:
		return int64(x)
	case uint64:
		return float64(x)
	default:
		return v
	}
}
