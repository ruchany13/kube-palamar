package hfm

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/run"
)

var versionRE = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]{0,63}$`)

// PrepareRepos validates repositories, adding missing ones when permitted.
func PrepareRepos(r run.Runner, names []string, urls map[string]string, log func(string), update, allowAdd bool) error {
	set := map[string]bool{}
	for _, n := range names {
		set[n] = true
	}
	names = names[:0:0]
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil
	}
	existing := map[string]string{}
	if res := r.Run([]string{"helm", "repo", "list", "-o", "json"}, "", 30*time.Second); res.Code == 0 {
		var list []map[string]any
		if err := json.Unmarshal([]byte(res.Stdout), &list); err != nil {
			return fmt.Errorf("could not parse helm repo list: %w", err)
		}
		for _, item := range list {
			existing[str(item["name"])] = str(item["url"])
		}
	} else if !strings.Contains(res.Output(), "no repositories to show") {
		return fmt.Errorf("helm repo list failed: %s", strings.TrimSpace(res.Output()))
	}
	for _, name := range names {
		u := urls[name]
		if u == "" {
			return fmt.Errorf("Helm repository URL not found: %s", name)
		}
		have, ok := existing[name]
		if ok && strings.TrimRight(have, "/") == strings.TrimRight(u, "/") {
			continue
		}
		if ok {
			return fmt.Errorf("Local Helm repo '%s' points to a different URL: %s (Helmfile: %s)", name, have, u)
		}
		if !allowAdd {
			return fmt.Errorf("Helm repository %s is missing; run the diff again.", name)
		}
		log(fmt.Sprintf("$ helm repo add %s %s", name, u))
		if res := r.Run([]string{"helm", "repo", "add", name, u}, "", 120*time.Second); res.Code != 0 {
			return fmt.Errorf("helm repo add %s failed: %s", name, strings.TrimSpace(res.Output()))
		}
	}
	if !update {
		return nil
	}
	return updateRepos(r, names, log)
}

func updateRepos(r run.Runner, names []string, log func(string)) error {
	if len(names) == 0 {
		return nil
	}
	log("$ helm repo update " + strings.Join(names, " "))
	res := r.Run(append([]string{"helm", "repo", "update"}, names...), "", 300*time.Second)
	for _, line := range splitLines(res.Output()) {
		log(line)
	}
	// Older Helm versions may report a failed repository download with exit code 0.
	if res.Code != 0 || strings.Contains(res.Output(), "Unable to get an update from the") {
		return fmt.Errorf("helm repo update failed: %s", strings.TrimSpace(res.Output()))
	}
	return nil
}

type repoChart struct {
	chart   string
	version string
}

// ensureRepoCharts refreshes only repositories missing a requested chart/version.
func ensureRepoCharts(r run.Runner, charts []repoChart, log func(string), allowUpdate bool) error {
	missing := map[string]bool{}
	seen := map[repoChart]bool{}
	unique := make([]repoChart, 0, len(charts))
	for _, c := range charts {
		if !seen[c] {
			seen[c] = true
			unique = append(unique, c)
		}
	}
	check := func(c repoChart) (bool, error) {
		cmd := []string{"helm", "search", "repo", c.chart, "--versions", "-o", "json"}
		if c.version != "" {
			cmd = append(cmd, "--version", c.version)
		}
		res := r.Run(cmd, "", 60*time.Second)
		if res.Code != 0 {
			return false, fmt.Errorf("helm search repo %s failed: %s", c.chart, strings.TrimSpace(res.Output()))
		}
		var items []struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal([]byte(res.Stdout), &items); err != nil {
			return false, fmt.Errorf("could not parse helm search output for %s: %w", c.chart, err)
		}
		for _, item := range items {
			if item.Name == c.chart {
				return true, nil
			}
		}
		return false, nil
	}
	for _, c := range unique {
		found, err := check(c)
		if err != nil {
			return err
		}
		if !found {
			if !allowUpdate {
				return fmt.Errorf("Chart %s version %s is missing from the local Helm index; run the diff again.", c.chart, c.version)
			}
			missing[strings.SplitN(c.chart, "/", 2)[0]] = true
		}
	}
	names := make([]string, 0, len(missing))
	for name := range missing {
		names = append(names, name)
	}
	sort.Strings(names)
	if err := updateRepos(r, names, log); err != nil {
		return err
	}
	for _, c := range unique {
		if !missing[strings.SplitN(c.chart, "/", 2)[0]] {
			continue
		}
		found, err := check(c)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("Chart %s version %s not found after Helm repository update.", c.chart, c.version)
		}
	}
	return nil
}

// versionKey orders versions: major, minor, patch, release after prerelease, prerelease text.
type versionKey struct {
	nums   [3]int
	stable int
	pre    string
}

func keyOf(v string) versionKey {
	v = strings.TrimLeft(v, "vV")
	v = strings.SplitN(v, "+", 2)[0]
	main, pre, _ := strings.Cut(v, "-")
	var k versionKey
	for i, p := range strings.Split(main, ".") {
		if i >= 3 {
			break
		}
		if n, err := strconv.Atoi(p); err == nil && isDigits(p) {
			k.nums[i] = n
		}
	}
	k.pre = pre
	if pre == "" {
		k.stable = 1
	}
	return k
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

func (a versionKey) cmp(b versionKey) int {
	for i := 0; i < 3; i++ {
		if a.nums[i] != b.nums[i] {
			if a.nums[i] < b.nums[i] {
				return -1
			}
			return 1
		}
	}
	if a.stable != b.stable {
		if a.stable < b.stable {
			return -1
		}
		return 1
	}
	return strings.Compare(a.pre, b.pre)
}

// CompareVersions returns -1, 0 or 1.
func CompareVersions(a, b string) int { return keyOf(a).cmp(keyOf(b)) }

func isStable(v string) bool { return !strings.Contains(strings.SplitN(v, "+", 2)[0], "-") }

type VersionInfo struct {
	Version    string  `json:"version"`
	AppVersion *string `json:"app_version"`
}

func sortVersionsDesc(vs []VersionInfo) {
	sort.SliceStable(vs, func(i, j int) bool { return CompareVersions(vs[i].Version, vs[j].Version) > 0 })
}

// SearchVersions lists a repo chart's versions, newest first.
func SearchVersions(r run.Runner, chart string) ([]VersionInfo, error) {
	// Keyword search also matches similarly named charts; results are filtered to the exact name.
	res := r.Run([]string{"helm", "search", "repo", chart, "--versions", "-o", "json"}, "", 60*time.Second)
	out := res.Stdout
	if res.Code != 0 {
		msg := strings.TrimSpace(res.Output())
		if msg == "" {
			msg = "helm search repo failed."
		}
		return nil, fmt.Errorf("%s", msg)
	}
	var items []map[string]any
	if strings.TrimSpace(out) != "" {
		if err := json.Unmarshal([]byte(out), &items); err != nil {
			return nil, fmt.Errorf("could not parse helm search output: %v", err)
		}
	}
	var vs []VersionInfo
	for _, i := range items {
		if str(i["name"]) != chart || str(i["version"]) == "" {
			continue
		}
		info := VersionInfo{Version: str(i["version"])}
		if a, ok := i["app_version"].(string); ok {
			info.AppVersion = &a
		}
		vs = append(vs, info)
	}
	sortVersionsDesc(vs)
	return vs, nil
}

// VersionSummary is the result of a version check of one release.
type VersionSummary struct {
	Current           string        `json:"current"`
	CurrentAppVersion *string       `json:"current_app_version"`
	Latest            *string       `json:"latest"`
	LatestAppVersion  *string       `json:"latest_app_version"`
	Newer             []VersionInfo `json:"newer"`
	Major             bool          `json:"major"`
	Status            string        `json:"status"`
}

func SummarizeVersions(current string, available []VersionInfo) VersionSummary {
	s := VersionSummary{Current: current, Newer: []VersionInfo{}, Status: "current"}
	var stable []VersionInfo
	for _, v := range available {
		if isStable(v.Version) {
			stable = append(stable, v)
		}
	}
	for _, v := range stable {
		if CompareVersions(v.Version, current) > 0 && len(s.Newer) < 40 {
			s.Newer = append(s.Newer, v)
		}
	}
	for _, v := range available {
		if v.Version == current {
			s.CurrentAppVersion = v.AppVersion
			break
		}
	}
	if len(stable) > 0 {
		latest := stable[0]
		s.Latest = &latest.Version
		s.LatestAppVersion = latest.AppVersion
		s.Major = keyOf(latest.Version).nums[0] > keyOf(current).nums[0]
	}
	if len(s.Newer) > 0 {
		s.Status = "update"
	}
	return s
}

func show(r run.Runner, what, chart, version string) (map[string]any, error) {
	if !versionRE.MatchString(version) {
		return nil, badRequest("Invalid version: %s", version)
	}
	res := r.Run([]string{"helm", "show", what, chart, "--version", version}, "", 120*time.Second)
	out := res.Stdout
	if res.Code != 0 {
		return nil, fmt.Errorf("helm show %s %s %s failed: %s", what, chart, version, tailStr(strings.TrimSpace(res.Output()), 1000))
	}
	if strings.HasPrefix(chart, "oci://") {
		out = stripPullLines(out)
	}
	var data any
	if err := yaml.Unmarshal([]byte(out), &data); err != nil {
		return nil, fmt.Errorf("%s %s: could not parse %s: %v", chart, version, what, err)
	}
	m, _ := normalize(data).(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

// SubchartKeys are value keys owned by subcharts (dependency alias or name); their defaults are not in
// `helm show values`.
func SubchartKeys(meta map[string]any) []string {
	set := map[string]bool{}
	deps, _ := meta["dependencies"].([]any)
	for _, d := range deps {
		m, ok := d.(map[string]any)
		if !ok || m["name"] == nil || str(m["name"]) == "" {
			continue
		}
		key := str(m["alias"])
		if key == "" {
			key = str(m["name"])
		}
		set[key] = true
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---- OCI registries ---------------------------------------------------------
// `helm search` does not work for OCI, so versions come from the registry's tag list (Docker Registry v2
// API), with the anonymous pull token public registries hand out. Stored helm registry logins are not read.

var (
	ociTagRE    = regexp.MustCompile(`^v?\d+(\.\d+){0,2}([-_][0-9A-Za-z.-]+)?$`)
	challengeRE = regexp.MustCompile(`(\w+)="([^"]*)"`)
	linkNextRE  = regexp.MustCompile(`<([^>]+)>;\s*rel="?next`)
)

const maxTagPages = 20

// Registry does an HTTP GET for the tag list and token endpoints.
type Registry interface {
	Get(url, token string, timeout time.Duration) (status int, header http.Header, body []byte, err error)
}

// HTTPRegistry is the real Registry.
type HTTPRegistry struct{ Client *http.Client }

func (h HTTPRegistry) Get(u, token string, timeout time.Duration) (int, http.Header, []byte, error) {
	client := h.Client
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("Registry not reachable: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	return resp.StatusCode, resp.Header, body, err
}

func jsonMap(body []byte) (map[string]any, error) {
	if len(strings.TrimSpace(string(body))) == 0 {
		return map[string]any{}, nil
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, fmt.Errorf("Registry returned invalid JSON.")
	}
	m, _ := v.(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func anonymousToken(reg Registry, challenge, repo string, timeout time.Duration) (string, error) {
	if !strings.HasPrefix(strings.ToLower(challenge), "bearer ") {
		return "", fmt.Errorf("Registry requires login (private registry, not supported).")
	}
	params := url.Values{}
	realm := ""
	for _, m := range challengeRE.FindAllStringSubmatch(challenge, -1) {
		if m[1] == "realm" {
			realm = m[2]
		} else {
			params.Set(m[1], m[2])
		}
	}
	if !strings.HasPrefix(realm, "https://") {
		if realm == "" {
			realm = "-"
		}
		return "", fmt.Errorf("Unsupported registry auth realm: %s", realm)
	}
	if params.Get("scope") == "" {
		params.Set("scope", "repository:"+repo+":pull")
	}
	status, _, body, err := reg.Get(realm+"?"+params.Encode(), "", timeout)
	if err != nil {
		return "", err
	}
	data := map[string]any{}
	if status == 200 {
		if data, err = jsonMap(body); err != nil {
			return "", err
		}
	}
	token := str(data["token"])
	if token == "" {
		token = str(data["access_token"])
	}
	if token == "" {
		return "", fmt.Errorf("No anonymous registry token (HTTP %d); private registry is not supported.", status)
	}
	return token, nil
}

// OCITags returns every tag of an oci:// chart.
func OCITags(reg Registry, chart string) ([]string, error) {
	const timeout = 20 * time.Second
	ref := strings.TrimPrefix(chart, "oci://")
	host, repo, _ := strings.Cut(ref, "/")
	if host == "" || repo == "" {
		return nil, badRequest("Invalid OCI chart: %s", chart)
	}
	apiHost := host
	if host == "docker.io" {
		apiHost = "registry-1.docker.io"
	}
	base, _ := url.Parse("https://" + apiHost + "/")
	next := fmt.Sprintf("https://%s/v2/%s/tags/list?n=1000", apiHost, repo)
	token := ""
	var tags []string
	for page := 0; page < maxTagPages && next != ""; page++ {
		status, header, body, err := reg.Get(next, token, timeout)
		if err != nil {
			return nil, err
		}
		if status == 401 && token == "" {
			if token, err = anonymousToken(reg, header.Get("Www-Authenticate"), repo, timeout); err != nil {
				return nil, err
			}
			page--
			continue
		}
		switch {
		case status == 401 || status == 403:
			return nil, fmt.Errorf("Registry denied access (private registry, not supported).")
		case status == 404:
			return nil, fmt.Errorf("Chart not found in registry.")
		case status != 200:
			return nil, fmt.Errorf("Registry tag list failed: HTTP %d", status)
		}
		data, err := jsonMap(body)
		if err != nil {
			return nil, err
		}
		if list, ok := data["tags"].([]any); ok {
			for _, t := range list {
				tags = append(tags, str(t))
			}
		}
		next = ""
		if m := linkNextRE.FindStringSubmatch(header.Get("Link")); m != nil {
			if u, err := base.Parse(m[1]); err == nil {
				next = u.String()
			}
		}
	}
	return tags, nil
}

// OCIVersions are chart versions from OCI tags (helm stores `+` as `_`); tags such as `latest` are dropped.
func OCIVersions(tags []string) []VersionInfo {
	seen := map[string]bool{}
	var vs []VersionInfo
	for _, t := range tags {
		if !ociTagRE.MatchString(t) {
			continue
		}
		v := strings.ReplaceAll(t, "_", "+")
		if !seen[v] {
			seen[v] = true
			vs = append(vs, VersionInfo{Version: v})
		}
	}
	sortVersionsDesc(vs)
	return vs
}
