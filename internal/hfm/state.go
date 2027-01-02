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
	"reflect"
	"regexp"
	"slices"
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
	topLevelRE    = regexp.MustCompile(`^(---\s*$|[A-Za-z_][\w-]*:(\s|$))`)
	itemRE        = regexp.MustCompile(`^( *)-( +)\S`)
	releaseKeyRE  = regexp.MustCompile(`^( *(?:- +)?)(name|installed|version):(.*)$`)
	versionLineRE = regexp.MustCompile(`^( *(?:- +)?version:\s*)(["']?)([^"'\s#]+)(["']?)(\s*(#.*)?)$`)
	envSectionRE  = regexp.MustCompile(`(?m)^environments:`)
	basesRE       = regexp.MustCompile(`(?m)^bases:`)
	nameCommentRE = regexp.MustCompile(`\s+#\s?(.*)$`)
	docSplitRE    = regexp.MustCompile(`(?m)^---\s*$`)
	// helm prints OCI pull progress on stderr, and Run merges stderr into the output, so these lines can land
	// anywhere inside YAML that helm/helmfile print.
	pullLinesRE = regexp.MustCompile(`(?m)^(?:Pulling \S+[^\n]*|Pulled: \S+|Digest: \S+)\n?`)
)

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
	absent    bool              // not rendered for this environment (see alignReleases)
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
	Name        string // as written, maybe a template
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
	marks        map[string]Mark // what the user chose for each environment; see IsProd
	choices      Choices         // the ones marks was made with
	tier         map[string]bool // environments with tier: test, which is only a suggestion
	Repositories map[string]string
	Rendered     map[string][]*Rendered
	// Blocks are the release blocks of the file, one per definition. nil: they cannot be told apart
	// (releases from a {{ range }}, for example), so the file is not edited.
	Blocks      []RawBlock
	Definitions []*Definition
	// Failed are environments that cannot be used, see EnvFailure; they are left out of EnvNames so one broken
	// environment does not take the others down.
	Failed []EnvFailure
}

// IsProd: an environment is production unless the user chose test for it.
func (s *Snapshot) IsProd(env string) bool { return s.marks[env].State != markTest }

// with is the snapshot with the user's choices as they are now.
func (s *Snapshot) with(c Choices) *Snapshot {
	next := *s
	next.choices, next.marks = c, map[string]Mark{}
	for _, env := range s.EnvNames {
		next.marks[env] = c.mark(env, contexts(s.Rendered[env]), s.tier[env])
	}
	next.Definitions = make([]*Definition, len(s.Definitions))
	for i, d := range s.Definitions {
		def := *d
		def.Installations = make([]*Installation, len(d.Installations))
		for j, inst := range d.Installations {
			in := *inst
			in.Prod = slices.ContainsFunc(in.Envs, next.IsProd)
			def.Installations[j] = &in
		}
		next.Definitions[i] = &def
	}
	return &next
}

// release is nil when a Reload since the caller's diff dropped the environment or the release.
func (s *Snapshot) release(env string, index int) *Rendered {
	if list := s.Rendered[env]; index >= 0 && index < len(list) {
		return list[index]
	}
	return nil
}

// EnvFailure is an environment that could not be rendered or whose cluster is not known.
type EnvFailure struct {
	Name  string `json:"name"`
	Error string `json:"error"`
	// NoContext: it was rendered, but a release says no kube context.
	NoContext bool `json:"no_context,omitempty"`
}

func now() float64 { return float64(time.Now().UnixNano()) / 1e9 }

func splitLines(text string) []string {
	text = strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// templateOpen reports whether a template action ({{ … }}) is still open after line.
func templateOpen(open bool, line string) bool {
	from, to := strings.LastIndex(line, "{{"), strings.LastIndex(line, "}}")
	if from < 0 && to < 0 {
		return open
	}
	return from > to
}

// ReleaseBlocks finds the release blocks in the Helmfile text: the items of every `releases:` list, whatever
// their indentation and first key.
func ReleaseBlocks(text string) ([]RawBlock, error) {
	lines := splitLines(text)
	blocks := []RawBlock{}
	found, in, open := false, false, false
	indent := -1 // of the items' dashes in the current list
	end := func(i int) {
		if in && indent >= 0 {
			blocks[len(blocks)-1].End = i
		}
		in, indent = false, -1
	}
	var columns []int // where the keys of each block start
	for i, l := range lines {
		inside := open
		open = templateOpen(open, l)
		if inside {
			continue
		}
		if releasesRE.MatchString(l) {
			end(i)
			found, in = true, true
			continue
		}
		if topLevelRE.MatchString(l) {
			end(i)
			continue
		}
		m := itemRE.FindStringSubmatch(l)
		if !in || m == nil || (indent >= 0 && len(m[1]) != indent) {
			continue
		}
		if indent >= 0 {
			blocks[len(blocks)-1].End = i
		}
		indent = len(m[1])
		blocks = append(blocks, RawBlock{Start: i, End: len(lines), VersionLine: -1})
		columns = append(columns, indent+1+len(m[2]))
	}
	if !found {
		return nil, StateError("No 'releases:' section found in Helmfile.")
	}
	for n := range blocks {
		b := &blocks[n]
		named := false
		for i := b.Start; i < b.End; i++ {
			m := releaseKeyRE.FindStringSubmatch(lines[i])
			if m == nil || len(m[1]) != columns[n] || (i > b.Start && strings.Contains(m[1], "-")) {
				continue
			}
			switch m[2] {
			case "name":
				if named {
					continue
				}
				named = true
				value := m[3]
				if c := nameCommentRE.FindStringSubmatch(value); c != nil {
					comment := strings.TrimSpace(c[1])
					b.Comment = &comment
					value = value[:len(value)-len(c[0])]
				}
				b.Name = strings.Trim(strings.TrimSpace(value), `"'`)
			case "installed":
				v := strings.TrimSpace(m[3])
				b.Installed = &v
			case "version":
				if matchVersionLine(lines[i]) != nil {
					b.VersionLine = i
				}
			}
		}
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

// environmentNames also looks where else helmfile takes environments from: the files under `bases:`. A
// Helmfile without any environments has helmfile's own one, "default".
func environmentNames(path, text string) ([]string, error) {
	names, err := EnvironmentNames(text)
	if err == nil {
		return names, nil
	}
	known := !envSectionRE.MatchString(text) // false: there is a section that could not be read
	for _, doc := range docSplitRE.Split(text, -1) {
		if !basesRE.MatchString(doc) {
			continue
		}
		var d struct {
			Bases []string `yaml:"bases"`
		}
		if strings.Contains(doc, "{{") || yaml.Unmarshal([]byte(doc), &d) != nil {
			known = false
			continue
		}
		for _, base := range d.Bases {
			if !filepath.IsAbs(base) {
				base = filepath.Join(filepath.Dir(path), base)
			}
			data, rerr := os.ReadFile(base)
			if rerr != nil {
				known = false
				continue
			}
			if names, berr := EnvironmentNames(string(data)); berr == nil {
				return names, nil
			}
			if envSectionRE.Match(data) || basesRE.Match(data) {
				known = false
			}
		}
	}
	if known {
		return []string{"default"}, nil
	}
	return nil, err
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

// envBuild is the parsed `helmfile build` output of one environment.
type envBuild struct {
	envs     map[string]any // all environments as the Helmfile has them
	repos    map[string]string
	releases []*Rendered
	// resolved are the values this environment ends up with, files and defaults included. They can hold
	// secrets: they are only looked up for tier: test and never leave this package.
	resolved map[string]any
	defaults bool // the Helmfile has `values:` of its own, the defaults of every environment
}

// ParseBuild parses `helmfile build` output of one environment.
func ParseBuild(env, output string) (*envBuild, error) {
	dec := yaml.NewDecoder(strings.NewReader(stripPullLines(output)))
	out := &envBuild{envs: map[string]any{}, repos: map[string]string{}}
	var releases []map[string]any
	defaultContext := "" // helmDefaults.kubeContext
	docs := 0
	for {
		var doc any
		if err := dec.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, StateError("%s: could not parse helmfile build output: %v", env, err)
		}
		d, ok := normalize(doc).(map[string]any)
		if !ok {
			continue
		}
		docs++
		if e, ok := d["environments"].(map[string]any); ok {
			for k, v := range e {
				out.envs[k] = v
			}
		}
		if values, ok := d["renderedvalues"].(map[string]any); ok {
			if out.resolved == nil {
				out.resolved = map[string]any{}
			}
			for k, v := range values {
				out.resolved[k] = v
			}
		}
		if values, ok := d["values"].([]any); ok && len(values) > 0 {
			out.defaults = true
		}
		if hd, ok := d["helmDefaults"].(map[string]any); ok && str(hd["kubeContext"]) != "" {
			defaultContext = str(hd["kubeContext"])
		}
		if rs, ok := d["repositories"].([]any); ok {
			for _, r := range rs {
				if m, ok := r.(map[string]any); ok && str(m["name"]) != "" {
					out.repos[str(m["name"])] = str(m["url"])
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
		return nil, StateError("%s: helmfile build returned empty output.", env)
	}
	out.releases = make([]*Rendered, 0, len(releases))
	for i, r := range releases {
		rel := &Rendered{
			Env: env, Index: i, Name: str(r["name"]), Namespace: str(r["namespace"]), Chart: str(r["chart"]),
			Context: str(r["kubeContext"]), Installed: r["installed"] != false,
			Labels: map[string]string{}, Needs: []string{}, Values: []string{},
		}
		// helmfile writes the context it would use into each release. In case one does not: its order.
		if rel.Context == "" {
			e, _ := out.envs[env].(map[string]any)
			rel.Context = str(e["kubeContext"])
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
		out.releases = append(out.releases, rel)
	}
	return out, nil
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
		ok := !r.absent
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
	// PathFixed: the path comes from --file or HFM_FILE, so the one in the settings is not used.
	PathFixed bool
	Runner    run.Runner
	// Settings has the user's choices. nil: every environment is production.
	Settings *Settings
	snap     *Snapshot
	problem  error // why there is no snapshot yet
}

func NewState(path string, runner run.Runner) *HelmfileState {
	return &HelmfileState{path: absPath(path), Runner: runner}
}

func absPath(p string) string {
	if p == "" {
		return ""
	}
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

func (s *HelmfileState) Helmfile(env string, args ...string) []string {
	return append([]string{"helmfile", "--no-color", "-f", s.Path(), "-e", env}, args...)
}

func (s *HelmfileState) Load() (*Snapshot, error) {
	snap, err := s.loadNext()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.problem = nil
	if s.snap == nil {
		s.problem = err
	}
	return snap, err
}

func (s *HelmfileState) loadNext() (*Snapshot, error) {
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
				if s.snap != nil {
					s.path = old // keep serving the file the current snapshot came from
				}
				s.mu.Unlock()
			}
			return snap, err
		}
	}
	return s.load()
}

// build renders one environment as the files are now.
func (s *HelmfileState) build(env string) (*envBuild, error) {
	res := s.Runner.Run(s.Helmfile(env, "build"), s.Cwd(), 120*time.Second)
	if res.Code != 0 {
		return nil, StateError("%s: helmfile build failed:\n%s", env, tailStr(strings.TrimSpace(res.Output()), 4000))
	}
	return ParseBuild(env, res.Stdout)
}

// contextsOf are the kube contexts of the installed releases with this name and namespace, sorted. Helmfile
// allows the same release on several clusters.
func contextsOf(releases []*Rendered, name, namespace string) []string {
	out := []string{}
	for _, r := range releases {
		if r.Installed && r.Name == name && r.Namespace == namespace {
			out = append(out, r.Context)
		}
	}
	slices.Sort(out)
	return out
}

// unchanged is an error when a run would not do what the page shows, because the Helmfile, a values file or
// a variable changed since it was loaded: b (the environment as it is now) has the release on another kube
// context or on none, no longer has it, or is production now and was not. Versions and values may differ.
func (s *Snapshot) unchanged(r *Run, b *envBuild) error {
	rel := s.release(r.Env, r.Index)
	same := rel != nil && rel.Name == r.Name && rel.Context == r.Context &&
		slices.Equal(contextsOf(b.releases, rel.Name, rel.Namespace), contextsOf(s.Rendered[r.Env], rel.Name, rel.Namespace)) &&
		(s.choices.mark(r.Env, contexts(b.releases), false).State != markTest) == s.IsProd(r.Env)
	if !same {
		return StateError("%s/%s: the Helmfile or its values changed since they were loaded. Press Reload, then run the diff again.", r.Env, r.Name)
	}
	return nil
}

func (s *HelmfileState) load() (*Snapshot, error) {
	path := s.Path()
	if path == "" {
		return nil, StateError("hfm does not know your Helmfile yet.")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, StateError("Helmfile not found: %s", path)
	}
	text := string(data)
	names, err := environmentNames(path, text)
	if err != nil {
		return nil, err
	}
	blocks, err := ReleaseBlocks(text)
	if err != nil {
		return nil, err
	}
	type result struct {
		*envBuild
		err error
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
			results[i].envBuild, results[i].err = s.build(env)
		}(i, env)
	}
	wg.Wait()
	snap := &Snapshot{Path: path, LoadedAt: now(), Envs: map[string]map[string]any{}, tier: map[string]bool{},
		Repositories: map[string]string{}, Rendered: map[string][]*Rendered{}, Blocks: blocks}
	sum := sha256.Sum256(data)
	snap.SHA256 = hex.EncodeToString(sum[:])
	var firstErr error
	var missing []string
	for i, env := range names {
		r := results[i]
		if r.err == nil {
			if where := withoutContext(env, r.releases); where != "" {
				missing = append(missing, where)
				snap.Failed = append(snap.Failed, EnvFailure{Name: env, Error: noContextError(where).Error(), NoContext: true})
				continue
			}
		}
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
		// The Helmfile's own `values:` are defaults of every environment, production ones too.
		snap.tier[env] = snap.Envs[env]["tier"] == "test" || (!r.defaults && r.resolved["tier"] == "test")
	}
	s.mu.Lock()
	loaded := s.snap != nil
	s.mu.Unlock()
	switch {
	case len(snap.EnvNames) > 0:
		if snap.Definitions, err = s.buildDefinitions(snap); err != nil {
			return nil, err
		}
	case len(missing) == 0:
		return nil, firstErr
	case !loaded:
		return nil, noContextError(strings.Join(missing, "; "))
	default:
		// On Reload the old releases must go: helmfile reads the new file and would run them without a
		// context. The page shows the failed environments until the file is fixed.
		snap.Definitions = []*Definition{}
	}
	snap = snap.with(s.Settings.choices())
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

// alignReleases gives every environment the same list of releases when {{ if }} leaves some of them out: a
// release has one index everywhere. Releases are told apart by name, and by order among equal names; where
// one is missing stands an absent one that is not installed.
func alignReleases(snap *Snapshot) (aligned bool) {
	same := true
	for _, env := range snap.EnvNames {
		same = same && len(snap.Rendered[env]) == len(snap.Rendered[snap.EnvNames[0]])
	}
	if same {
		return false
	}
	type key struct {
		name string
		nth  int
	}
	var order []key
	byEnv := map[string]map[key]*Rendered{}
	for _, env := range snap.EnvNames {
		count, at := map[string]int{}, 0
		byEnv[env] = map[key]*Rendered{}
		for _, r := range snap.Rendered[env] {
			k := key{r.Name, count[r.Name]}
			count[r.Name]++
			byEnv[env][k] = r
			if i := slices.Index(order, k); i >= 0 {
				at = i + 1
				continue
			}
			order = slices.Insert(order, at, k)
			at++
		}
	}
	for _, env := range snap.EnvNames {
		list := make([]*Rendered, len(order))
		for i, k := range order {
			r := byEnv[env][k]
			if r == nil {
				r = &Rendered{Env: env, Name: k.name, Labels: map[string]string{}, Needs: []string{}, Values: []string{}, absent: true}
			}
			r.Index = i
			list[i] = r
		}
		snap.Rendered[env] = list
	}
	return true
}

// blocksMatch: block i of the file is release i. After alignReleases the order is a guess, so every block
// must then have the release's name, and no two the same one.
func blocksMatch(snap *Snapshot, aligned bool) bool {
	first := snap.Rendered[snap.EnvNames[0]]
	if len(first) != len(snap.Blocks) {
		return false
	}
	seen := map[string]bool{}
	for i, b := range snap.Blocks {
		if aligned && (b.Name != first[i].Name || seen[b.Name]) {
			return false
		}
		seen[b.Name] = true
	}
	return true
}

func (s *HelmfileState) buildDefinitions(snap *Snapshot) ([]*Definition, error) {
	if aligned := alignReleases(snap); !blocksMatch(snap, aligned) {
		snap.Blocks = nil
	}
	count := len(snap.Rendered[snap.EnvNames[0]])
	base := filepath.Dir(snap.Path)
	defs := make([]*Definition, 0, count)
	for i := 0; i < count; i++ {
		var perEnv, active []*Rendered
		for _, env := range snap.EnvNames {
			r := snap.Rendered[env][i]
			if !r.absent {
				perEnv = append(perEnv, r)
			}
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
			d.ActiveEnvs = append(d.ActiveEnvs, r.Env)
			for _, n := range r.Needs {
				d.Needs = appendUnique(d.Needs, n)
			}
		}
		for _, env := range snap.EnvNames {
			d.Targets[env] = snap.Rendered[env][i]
		}
		d.Label = strings.Join(d.Names, " / ")
		if snap.Blocks != nil {
			block := snap.Blocks[i]
			d.Comment = block.Comment
			d.InstalledExpr = "true"
			if block.Installed != nil {
				d.InstalledExpr = *block.Installed
			}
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
	snap, problem := s.snap, s.problem
	s.mu.Unlock()
	if problem != nil {
		return nil, problem // until Reload
	}
	if snap == nil {
		return s.Load()
	}
	c := s.Settings.choices()
	if reflect.DeepEqual(c, snap.choices) {
		return snap, nil
	}
	next := snap.with(c)
	s.mu.Lock()
	if s.snap == snap {
		s.snap = next
	}
	s.mu.Unlock()
	return next, nil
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
	settings := s.Settings.public()
	settings["fixed"] = s.PathFixed
	out := map[string]any{"settings": settings, "prod_confirmation": s.Settings.prodConfirmation(), "problem": nil}
	snap, err := s.Current()
	if err != nil { // the page shows why, and asks for the file
		out["problem"], out["file"], out["loaded_at"] = err.Error(), s.Path(), nil
		out["envs"], out["definitions"], out["failed_envs"] = []any{}, []any{}, []any{}
		return out, nil
	}
	envs := make([]map[string]any, 0, len(snap.EnvNames))
	for _, n := range snap.EnvNames {
		e := map[string]any{}
		for k, v := range snap.Envs[n] {
			e[k] = v
		}
		// An environment's own values may have these names too. The page groups by contexts.
		e["name"], e["prod"], e["contexts"], e["mark"] = n, snap.IsProd(n), contexts(snap.Rendered[n]), snap.marks[n]
		envs = append(envs, e)
	}
	failed := snap.Failed
	if failed == nil {
		failed = []EnvFailure{}
	}
	out["file"], out["loaded_at"], out["envs"], out["definitions"], out["failed_envs"] = snap.Path, snap.LoadedAt, envs, snap.Definitions, failed
	return out, nil
}

// contexts are the kube contexts the installed releases go to, sorted.
func contexts(releases []*Rendered) []string {
	out := []string{}
	for _, r := range releases {
		if r.Installed {
			out = appendUnique(out, r.Context)
		}
	}
	slices.Sort(out)
	return out
}

// withoutContext names the installed releases that say no kube context: "dev (shop/api, web)", or "".
func withoutContext(env string, releases []*Rendered) string {
	var names []string
	for _, r := range releases {
		if r.Installed && r.Context == "" {
			name := r.Name
			if r.Namespace != "" {
				name = r.Namespace + "/" + name
			}
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return fmt.Sprintf("%s (%s)", env, strings.Join(names, ", "))
}

// noContextError: helm and helmfile would silently take the context that kubectl has selected at that moment.
func noContextError(where string) error {
	return StateError("kube context not found. Add kubeContext to the release, to the environment or to helmDefaults in the Helmfile; hfm does not use the context selected in kubectl. Missing for: %s", where)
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
