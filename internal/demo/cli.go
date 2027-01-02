package demo

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"text/template"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/keyvault"
	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/hfm"
)

type clusterFile struct {
	Charts   map[string][]chartVersion `yaml:"charts"`
	Contexts map[string]*cluster       `yaml:"contexts"`
}

type chartVersion struct {
	Version    string         `yaml:"version"`
	AppVersion string         `yaml:"app_version"`
	Values     map[string]any `yaml:"values"`
}

type cluster struct {
	Down            bool                    `yaml:"down"`
	Releases        map[string]releaseDrift `yaml:"releases"`      // by namespace/name
	CRDs            map[string]string       `yaml:"crds"`          // name: bundle version
	Vaults          []string                `yaml:"vaults"`        // read through a ClusterSecretStore
	SecretStores    map[string]string       `yaml:"secret_stores"` // namespace: vault
	ExternalSecrets []*externalSecret       `yaml:"external_secrets"`
	Volumes         []volume                `yaml:"volumes"`
	deployed        map[string]*deployment
}

// volume is a PersistentVolume on an Azure disk.
type volume struct {
	Claim     string `yaml:"claim"`
	Namespace string `yaml:"namespace"`
	Phase     string `yaml:"phase"`
	Disk      string `yaml:"disk"`
}

type releaseDrift struct {
	Version    string             `yaml:"version"`
	Status     string             `yaml:"status"`
	Missing    bool               `yaml:"missing"`
	Values     map[string]*string `yaml:"values"`
	ApplyError string             `yaml:"apply_error"`
}

type externalSecret struct {
	Namespace string   `yaml:"namespace"`
	Name      string   `yaml:"name"`
	Target    string   `yaml:"target"`
	Keys      []string `yaml:"keys"`
	Regexp    string   `yaml:"regexp"`
	Error     string   `yaml:"error"`
	Store     string   `yaml:"store"` // the vault of a ClusterSecretStore
	Local     string   `yaml:"local"` // or of a SecretStore
	refreshed time.Time
}

// deployment is a release as a cluster has it, or as the helmfile wants it.
type deployment struct {
	chart, version string
	values         map[string]string
	status         string
	revision       int
	updated        time.Time
}

// cli answers the helmfile, helm and kubectl calls of hfm and kvm (run.Runner) and the tag list of an OCI
// registry (hfm.Registry). An unknown command is an error; nothing is ever executed.
type cli struct {
	dir   string
	delay time.Duration
	mu    sync.Mutex
	file  clusterFile
	repos map[string]string
}

var (
	_ run.Runner   = (*cli)(nil)
	_ hfm.Registry = (*cli)(nil)
)

func newCLI(dir, helmfile string, delay time.Duration) (*cli, error) {
	c := &cli{dir: dir, delay: delay, repos: map[string]string{}}
	if err := load(filepath.Join(dir, "cluster.yaml"), &c.file); err != nil {
		return nil, err
	}
	text, err := os.ReadFile(helmfile)
	if err != nil {
		return nil, err
	}
	envs, err := hfm.EnvironmentNames(string(text))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for _, k := range c.file.Contexts {
		k.deployed = map[string]*deployment{}
		if k.CRDs == nil {
			k.CRDs = map[string]string{}
		}
		for _, es := range k.ExternalSecrets {
			es.refreshed = now.Add(-20 * time.Minute)
		}
	}
	for _, env := range envs {
		_, releases, err := c.render(helmfile, env)
		if err != nil {
			return nil, err
		}
		for _, r := range releases {
			if r.Context == "" {
				continue // hfm says what is missing
			}
			k := c.file.Contexts[r.Context]
			if k == nil {
				return nil, fmt.Errorf("cluster.yaml has no context %q (environment %s)", r.Context, env)
			}
			if !r.Installed {
				continue
			}
			drift := k.Releases[r.key()]
			if drift.Missing {
				continue
			}
			d, err := c.desired(r)
			if err != nil {
				return nil, err
			}
			d.revision, d.updated = 3, now.AddDate(0, 0, -5)
			if drift.Version != "" {
				d.version = drift.Version
			}
			if drift.Status != "" {
				d.status = drift.Status
			}
			for key, v := range drift.Values {
				if v == nil {
					delete(d.values, key)
				} else {
					d.values[key] = *v
				}
			}
			k.deployed[r.key()] = d
		}
	}
	return c, nil
}

// ---- helmfile -------------------------------------------------------------------

type release struct {
	Name      string            `yaml:"name"`
	Namespace string            `yaml:"namespace"`
	Chart     string            `yaml:"chart"`
	Version   string            `yaml:"version,omitempty"`
	Installed bool              `yaml:"installed"`
	Context   string            `yaml:"kubeContext"`
	Labels    map[string]string `yaml:"labels"`
	Needs     []string          `yaml:"needs,omitempty"`
	Values    []string          `yaml:"values,omitempty"`
}

func (r *release) key() string { return r.Namespace + "/" + r.Name }

var docSplit = regexp.MustCompile(`(?m)^---\s*$`)

// render is a small `helmfile build`: the environments are the first document, the rest is a Go template
// with .Environment.Name and .Environment.Values.
func (c *cli) render(path, env string) (map[string]any, []*release, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	docs := docSplit.Split(string(data), 2)
	if len(docs) != 2 {
		return nil, nil, fmt.Errorf("the demo helmfile needs an environments document and a releases document")
	}
	var head struct {
		Environments map[string]struct {
			Values []map[string]any `yaml:"values"`
		} `yaml:"environments"`
	}
	if err := yaml.Unmarshal([]byte(docs[0]), &head); err != nil {
		return nil, nil, err
	}
	e, ok := head.Environments[env]
	if !ok {
		return nil, nil, fmt.Errorf("environment %q is not defined", env)
	}
	values := map[string]any{}
	for _, m := range e.Values {
		for k, v := range m {
			values[k] = v
		}
	}
	tmpl, err := template.New(filepath.Base(path)).Option("missingkey=error").Parse(docs[1])
	if err != nil {
		return nil, nil, err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, map[string]any{"Environment": map[string]any{"Name": env, "Values": values}}); err != nil {
		return nil, nil, err
	}
	var body struct {
		Repositories []map[string]string `yaml:"repositories"`
		HelmDefaults struct {
			KubeContext string `yaml:"kubeContext"`
		} `yaml:"helmDefaults"`
		Releases []yaml.Node `yaml:"releases"`
	}
	if err := yaml.Unmarshal(buf.Bytes(), &body); err != nil {
		return nil, nil, err
	}
	releases := []*release{}
	for i := range body.Releases {
		r := &release{Installed: true, Context: body.HelmDefaults.KubeContext}
		if err := body.Releases[i].Decode(r); err != nil {
			return nil, nil, err
		}
		r.Labels = map[string]string{"name": r.Name, "namespace": r.Namespace, "chart": base(r.Chart)}
		releases = append(releases, r)
	}
	return map[string]any{"environments": head.Environments, "repositories": body.Repositories, "releases": releases}, releases, nil
}

func base(chart string) string { return chart[strings.LastIndex(chart, "/")+1:] }

// desired is the release as the helmfile and its values files want it.
func (c *cli) desired(r *release) (*deployment, error) {
	d := &deployment{chart: base(r.Chart), version: r.Version, status: "deployed", values: map[string]string{}}
	if d.version == "" { // a local chart, or a kustomization that helmfile turns into a chart
		meta := struct {
			Version string `yaml:"version"`
		}{Version: "0.1.0"}
		path := filepath.Join(c.dir, r.Chart, "Chart.yaml")
		if _, err := os.Stat(path); err == nil {
			if err := load(path, &meta); err != nil {
				return nil, err
			}
		}
		d.version = meta.Version
	}
	for _, f := range r.Values {
		var values map[string]any
		if err := load(filepath.Join(c.dir, f), &values); err != nil {
			return nil, err
		}
		flatten("", values, d.values)
	}
	return d, nil
}

func flatten(prefix string, v any, out map[string]string) {
	if m, ok := v.(map[string]any); ok {
		for k, x := range m {
			flatten(strings.TrimPrefix(prefix+"."+k, "."), x, out)
		}
		return
	}
	out[prefix] = fmt.Sprint(v)
}

// selected is the release a `-e env -l selector` command is about.
func (c *cli) selected(cmd []string) (*release, error) {
	_, releases, err := c.render(after(cmd, "-f"), after(cmd, "-e"))
	if err != nil {
		return nil, err
	}
	var found []*release
	for _, r := range releases {
		ok := r.Installed
		for _, p := range strings.Split(after(cmd, "-l"), ",") {
			k, v, _ := strings.Cut(p, "=")
			ok = ok && r.Labels[k] == v
		}
		if ok {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		return nil, fmt.Errorf("err: no releases found that matches specified selector(%s)", after(cmd, "-l"))
	}
	return found[0], nil
}

// diffLines is helm-diff output for one release; no lines means no changes.
func diffLines(r *release, have, want *deployment) []string {
	verb := "changed"
	if have == nil {
		have, verb = &deployment{values: map[string]string{}}, "been added"
	}
	var out []string
	section := func(kind string, lines []string) {
		if len(lines) > 0 {
			out = append(append(out, fmt.Sprintf("%s, %s, %s has %s:", r.Namespace, r.Name, kind, verb)), lines...)
		}
	}
	if have.version != want.version {
		lines := []string{"  kind: Deployment"}
		if have.version != "" {
			lines = append(lines, fmt.Sprintf("-     helm.sh/chart: %s-%s", want.chart, have.version))
		}
		section("Deployment (apps)", append(lines, fmt.Sprintf("+     helm.sh/chart: %s-%s", want.chart, want.version)))
	}
	keys := map[string]bool{}
	for _, m := range []map[string]string{have.values, want.values} {
		for k := range m {
			keys[k] = true
		}
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	var lines []string
	changed := false
	for _, k := range sorted {
		old, had := have.values[k]
		now, has := want.values[k]
		if had && has && old == now {
			lines = append(lines, fmt.Sprintf("    %s: %s", k, now))
			continue
		}
		changed = true
		if had {
			lines = append(lines, fmt.Sprintf("-   %s: %s", k, old))
		}
		if has {
			lines = append(lines, fmt.Sprintf("+   %s: %s", k, now))
		}
	}
	if changed {
		section("ConfigMap (v1)", lines)
	}
	return out
}

func (c *cli) helmfile(cmd []string, onLine func(string)) int {
	fail := func(err error) int { onLine("Error: " + err.Error()); return 1 }
	r, err := c.selected(cmd)
	if err != nil {
		return fail(err)
	}
	want, err := c.desired(r)
	if err != nil {
		return fail(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	k, err := c.context(r.Context)
	if err != nil {
		return fail(err)
	}
	have := k.deployed[r.key()]
	lines := diffLines(r, have, want)
	if has(cmd, "diff") {
		onLine(fmt.Sprintf("Comparing release=%s, chart=%s, namespace=%s", r.Name, r.Chart, r.Namespace))
		if len(lines) == 0 {
			onLine("No affected releases")
			return 0
		}
		for _, l := range lines {
			onLine(l)
		}
		onLine("")
		onLine("Affected releases are:")
		onLine(fmt.Sprintf("  %s (%s) UPDATED", r.Name, r.Chart))
		return 2
	}
	want.revision, want.updated = 1, time.Now()
	if have != nil {
		want.revision = have.revision + 1
	}
	onLine(fmt.Sprintf("Upgrading release=%s, chart=%s, namespace=%s", r.Name, r.Chart, r.Namespace))
	if msg := k.Releases[r.key()].ApplyError; msg != "" {
		if have != nil {
			have.status, have.revision, have.updated = "failed", want.revision, want.updated
		}
		onLine("Error: " + msg)
		return 1
	}
	k.deployed[r.key()] = want
	onLine("UPDATED RELEASES:")
	onLine("NAME   NAMESPACE   CHART   VERSION")
	onLine(fmt.Sprintf("%s   %s   %s   %s", r.Name, r.Namespace, r.Chart, want.version))
	return 0
}

// ---- run.Runner -----------------------------------------------------------------

func has(cmd []string, s string) bool {
	for _, a := range cmd {
		if a == s {
			return true
		}
	}
	return false
}

func after(cmd []string, flag string) string {
	for i, a := range cmd {
		if a == flag && i+1 < len(cmd) {
			return cmd[i+1]
		}
	}
	return ""
}

// context returns a reachable cluster; mu must be held.
func (c *cli) context(name string) (*cluster, error) {
	k := c.file.Contexts[name]
	if k == nil {
		return nil, fmt.Errorf("context %q does not exist", name)
	}
	if k.Down {
		return nil, fmt.Errorf("Unable to connect to the server: dial tcp 192.0.2.10:6443: i/o timeout")
	}
	return k, nil
}

func (c *cli) Run(cmd []string, _ string, _ time.Duration) run.Result {
	out, err := c.answer(cmd)
	if err != nil {
		return run.Result{Code: 1, Stderr: err.Error()}
	}
	if s, ok := out.(string); ok {
		return run.Result{Stdout: s}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return run.Result{Code: 1, Stderr: err.Error()}
	}
	return run.Result{Stdout: string(b)}
}

// answer returns text, or a value to print as JSON.
func (c *cli) answer(cmd []string) (any, error) {
	unknown := fmt.Errorf("palamar-demo does not know this command: %s", run.CommandText(cmd))
	if len(cmd) < 2 {
		return nil, unknown
	}
	if cmd[0] == "helmfile" {
		switch {
		case has(cmd, "build"):
			doc, _, err := c.render(after(cmd, "-f"), after(cmd, "-e"))
			if err != nil {
				return nil, err
			}
			out, err := yaml.Marshal(doc)
			return string(out), err
		case has(cmd, "list"):
			r, err := c.selected(cmd)
			if err != nil {
				return nil, err
			}
			return []map[string]any{{"name": r.Name, "namespace": r.Namespace, "installed": true}}, nil
		}
		return nil, unknown
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch cmd[0] {
	case "helm":
		return c.helm(cmd, unknown)
	case "kubectl":
		return c.kubectl(cmd, unknown)
	}
	return nil, unknown
}

func (c *cli) helm(cmd []string, unknown error) (any, error) {
	switch cmd[1] {
	case "list":
		k, err := c.context(after(cmd, "--kube-context"))
		if err != nil {
			return nil, fmt.Errorf("Error: Kubernetes cluster unreachable: %w", err)
		}
		out := []map[string]any{}
		for key, d := range k.deployed {
			ns, name, _ := strings.Cut(key, "/")
			out = append(out, map[string]any{"name": name, "namespace": ns, "revision": fmt.Sprint(d.revision), "status": d.status,
				"chart": d.chart + "-" + d.version, "app_version": "", "updated": d.updated.UTC().Format("2006-01-02 15:04:05 -0700 MST")})
		}
		return out, nil
	case "repo":
		switch {
		case has(cmd, "list"):
			out := []map[string]string{}
			for name, url := range c.repos {
				out = append(out, map[string]string{"name": name, "url": url})
			}
			return out, nil
		case has(cmd, "add") && len(cmd) == 5:
			c.repos[cmd[3]] = cmd[4]
			return "added", nil
		case has(cmd, "update"):
			return "Update Complete.", nil
		}
	case "search":
		if len(cmd) < 4 {
			return nil, unknown
		}
		out := []map[string]string{}
		for _, v := range c.file.Charts[cmd[3]] {
			if want := after(cmd, "--version"); want == "" || want == v.Version {
				out = append(out, map[string]string{"name": cmd[3], "version": v.Version, "app_version": v.AppVersion})
			}
		}
		return out, nil
	case "show":
		if len(cmd) < 4 {
			return nil, unknown
		}
		for _, v := range c.file.Charts[cmd[3]] {
			if v.Version != after(cmd, "--version") {
				continue
			}
			var doc any = map[string]any{"name": base(cmd[3]), "version": v.Version, "appVersion": v.AppVersion}
			if cmd[2] == "values" {
				doc = v.Values
			}
			out, err := yaml.Marshal(doc)
			return string(out), err
		}
		return nil, fmt.Errorf("Error: chart %q version %q not found", cmd[3], after(cmd, "--version"))
	}
	return nil, unknown
}

func (c *cli) kubectl(cmd []string, unknown error) (any, error) {
	if has(cmd, "get-contexts") {
		var names []string
		for name := range c.file.Contexts {
			names = append(names, name)
		}
		sort.Strings(names)
		return strings.Join(names, "\n") + "\n", nil
	}
	k, err := c.context(after(cmd, "--context"))
	if err != nil {
		return nil, err
	}
	find := func(kind string) (*externalSecret, error) {
		for _, es := range k.ExternalSecrets {
			if es.Name == after(cmd, kind) && es.Namespace == after(cmd, "-n") {
				return es, nil
			}
		}
		return nil, fmt.Errorf("Error from server (NotFound): externalsecrets %q not found", after(cmd, kind))
	}
	switch {
	case has(cmd, "version"):
		return "Server Version: v1.34.0\n", nil
	case has(cmd, "clustersecretstore"):
		items := []any{}
		for _, v := range k.Vaults {
			items = append(items, secretStore("", v))
		}
		return map[string]any{"items": items}, nil
	case has(cmd, "secretstore"):
		items := []any{}
		for ns, v := range k.SecretStores {
			items = append(items, secretStore(ns, v))
		}
		return map[string]any{"items": items}, nil
	case has(cmd, "get") && has(cmd, "pv"):
		items := []any{}
		for _, v := range k.Volumes {
			items = append(items, map[string]any{"status": map[string]any{"phase": v.Phase}, "spec": map[string]any{
				"csi":      map[string]any{"driver": "disk.csi.azure.com", "volumeHandle": v.Disk},
				"claimRef": map[string]any{"name": v.Claim, "namespace": v.Namespace}}})
		}
		return map[string]any{"items": items}, nil
	case has(cmd, "annotate"):
		es, err := find("externalsecret")
		if err != nil {
			return nil, err
		}
		es.refreshed = time.Now()
		return "annotated", nil
	case has(cmd, "get") && after(cmd, "externalsecret") != "-A" && after(cmd, "externalsecret") != "-n":
		es, err := find("externalsecret")
		if err != nil {
			return nil, err
		}
		return es.object(), nil
	case has(cmd, "get") && has(cmd, "externalsecret"):
		items := []any{}
		for _, es := range k.ExternalSecrets {
			if has(cmd, "-A") || es.Namespace == after(cmd, "-n") {
				items = append(items, es.object())
			}
		}
		return map[string]any{"items": items}, nil
	}
	return nil, unknown
}

// secretStore is a store that reads a vault; it has the vault's name.
func secretStore(namespace, vault string) map[string]any {
	return map[string]any{"metadata": map[string]any{"name": vault, "namespace": namespace}, "spec": map[string]any{
		"provider": map[string]any{"azurekv": map[string]any{"vaultUrl": keyvault.URI(vault)}}}}
}

func (es *externalSecret) object() map[string]any {
	ready := map[string]any{"type": "Ready", "status": "True", "reason": "SecretSynced", "message": "secret synced"}
	if es.Error != "" {
		ready = map[string]any{"type": "Ready", "status": "False", "reason": "SecretSyncedError", "message": es.Error}
	}
	store := map[string]any{"kind": "ClusterSecretStore", "name": es.Store}
	if es.Local != "" {
		store = map[string]any{"name": es.Local} // the kind left out is SecretStore
	}
	spec := map[string]any{"target": map[string]any{"name": es.Target}, "secretStoreRef": store}
	data := []any{}
	for _, key := range es.Keys {
		data = append(data, map[string]any{"remoteRef": map[string]any{"key": key}})
	}
	spec["data"] = data
	if es.Regexp != "" {
		spec["dataFrom"] = []any{map[string]any{"find": map[string]any{"name": map[string]any{"regexp": es.Regexp}}}}
	}
	return map[string]any{"metadata": map[string]any{"name": es.Name, "namespace": es.Namespace}, "spec": spec,
		"status": map[string]any{"refreshTime": es.refreshed.UTC().Format(time.RFC3339), "conditions": []any{ready}}}
}

type process struct {
	once sync.Once
	stop chan struct{}
}

func (p *process) Terminate() { p.once.Do(func() { close(p.stop) }) }

func (c *cli) Stream(cmd []string, _ string, onLine func(string), onStart func(run.Process)) int {
	p := &process{stop: make(chan struct{})}
	if onStart != nil {
		onStart(p)
	}
	select {
	case <-p.stop:
		return -1
	case <-time.After(c.delay):
	}
	switch {
	case cmd[0] == "helmfile" && (has(cmd, "diff") || has(cmd, "apply")):
		return c.helmfile(cmd, onLine)
	case cmd[0] == "kubectl" && (has(cmd, "diff") || has(cmd, "apply")):
		return c.crds(cmd, onLine)
	}
	onLine("Error: palamar-demo does not know this command: " + run.CommandText(cmd))
	return 127
}

// crds is `kubectl diff|apply --server-side -f file...` for CRD manifests; only their bundle version counts.
func (c *cli) crds(cmd []string, onLine func(string)) int {
	fail := func(err error) int { onLine("error: " + err.Error()); return 2 }
	c.mu.Lock()
	defer c.mu.Unlock()
	k, err := c.context(after(cmd, "--context"))
	if err != nil {
		return fail(err)
	}
	const annotation = "demo.example.com/bundle-version"
	code := 0
	for i, a := range cmd {
		if a != "-f" || i+1 == len(cmd) {
			continue
		}
		data, err := os.ReadFile(cmd[i+1])
		if err != nil {
			return fail(err)
		}
		for _, doc := range docSplit.Split(string(data), -1) {
			var crd struct {
				Metadata struct {
					Name        string            `yaml:"name"`
					Annotations map[string]string `yaml:"annotations"`
				} `yaml:"metadata"`
			}
			if err := yaml.Unmarshal([]byte(doc), &crd); err != nil {
				return fail(err)
			}
			name, want := crd.Metadata.Name, crd.Metadata.Annotations[annotation]
			have, exists := k.CRDs[name]
			if has(cmd, "apply") {
				k.CRDs[name] = want
				onLine("customresourcedefinition.apiextensions.k8s.io/" + name + " serverside-applied")
				continue
			}
			if exists && have == want {
				continue
			}
			code = 1
			object := "apiextensions.k8s.io.v1.CustomResourceDefinition.." + name
			onLine(fmt.Sprintf("diff -u -N /tmp/LIVE-1/%s /tmp/MERGED-1/%s", object, object))
			onLine("--- /tmp/LIVE-1/" + object)
			onLine("+++ /tmp/MERGED-1/" + object)
			if exists {
				onLine("@@ -3,3 +3,3 @@")
				onLine("-    " + annotation + ": " + have)
				onLine("+    " + annotation + ": " + want)
				continue
			}
			lines := strings.Split(strings.TrimSpace(doc), "\n")
			onLine(fmt.Sprintf("@@ -0,0 +1,%d @@", len(lines)))
			for _, l := range lines {
				onLine("+" + l)
			}
		}
	}
	return code
}

// ---- hfm.Registry ---------------------------------------------------------------

// Get answers https://<host>/v2/<repo>/tags/list from the oci:// charts of cluster.yaml.
func (c *cli) Get(url, _ string, _ time.Duration) (int, http.Header, []byte, error) {
	ref, _, _ := strings.Cut(strings.TrimPrefix(url, "https://"), "/tags/list")
	versions, ok := c.file.Charts["oci://"+strings.Replace(ref, "/v2/", "/", 1)]
	if !ok {
		return http.StatusNotFound, http.Header{}, []byte("{}"), nil
	}
	tags := []string{}
	for _, v := range versions {
		tags = append(tags, strings.ReplaceAll(v.Version, "+", "_"))
	}
	body, err := json.Marshal(map[string]any{"tags": tags})
	return http.StatusOK, http.Header{}, body, err
}
