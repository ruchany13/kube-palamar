package demo

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

type client struct {
	t   *testing.T
	h   http.Handler
	dir string
}

func start(t *testing.T) *client {
	t.Helper()
	t.Setenv("PATH", "") // nothing may be executed
	dir := t.TempDir()
	s, err := New(Options{Dir: dir, Hosts: []string{"127.0.0.1"}})
	if err != nil {
		t.Fatal(err)
	}
	s.Wait(10 * time.Second)
	return &client{t, s, dir}
}

// call sends a request to a tool's API, checks the status and decodes the answer.
func (c *client) call(status int, method, path, body, confirm string, out any) {
	c.t.Helper()
	r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
	for _, tool := range []string{"X-HFM", "X-KVM", "X-BGM"} {
		r.Header.Set(tool, "1")
		if confirm != "" {
			r.Header.Set(tool+"-Confirm", confirm)
		}
	}
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	if w.Code != status {
		c.t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, status, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			c.t.Fatalf("%s %s: %v: %s", method, path, err, w.Body)
		}
	}
}

type job struct {
	ID, Status string
	Error      *string
	Runs       []struct{ ID, Kind, Env, Name, Status string }
}

func (c *client) wait(j job) job {
	c.t.Helper()
	for i := 0; i < 500; i++ {
		c.call(200, "GET", "/hfm/api/jobs/"+j.ID, "", "", &j)
		if j.Status != "pending" && j.Status != "running" {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.t.Fatal("job did not finish")
	return j
}

func (j job) status(env, name, kind string) string {
	for _, r := range j.Runs {
		if r.Env == env && r.Name == name && r.Kind == kind {
			return r.Status
		}
	}
	return "no run"
}

type state struct {
	Envs        []struct{ Name string }
	Definitions []struct {
		Index      int
		Label      string
		Kind       string
		Versions   []string
		ActiveEnvs []string `json:"active_envs"`
	}
}

func TestSettingsAreValid(t *testing.T) {
	var c shared.Config
	if err := load("data/palamar.yaml", &c); err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestHelmfileStates(t *testing.T) {
	c := start(t)
	var st state
	c.call(200, "GET", "/hfm/api/state", "", "", &st)
	if len(st.Envs) != 5 || len(st.Definitions) != 6 {
		t.Fatalf("%d envs, %d definitions", len(st.Envs), len(st.Definitions))
	}
	kinds := map[string]bool{}
	for _, d := range st.Definitions {
		kinds[d.Kind] = true
	}
	for _, k := range []string{"oci", "helm", "local-helm", "kustomize"} {
		if !kinds[k] {
			t.Errorf("no %s release", k)
		}
	}
	var live struct {
		Definitions map[string]struct{ Counts map[string]int }
	}
	c.call(200, "POST", "/hfm/api/live/refresh", "{}", "", &live)
	seen := map[string]bool{}
	for _, d := range live.Definitions {
		for s := range d.Counts {
			seen[s] = true
		}
	}
	for _, s := range []string{"ok", "drift", "missing", "failed", "unreachable"} {
		if !seen[s] {
			t.Errorf("no release is %s: %v", s, seen)
		}
	}
}

func TestDiffApplyDiff(t *testing.T) {
	c := start(t)
	var targets []string
	var st state
	c.call(200, "GET", "/hfm/api/state", "", "", &st)
	for _, d := range st.Definitions {
		for _, env := range d.ActiveEnvs {
			b, _ := json.Marshal(map[string]any{"index": d.Index, "env": env})
			targets = append(targets, string(b))
		}
	}
	diff := func() job {
		var j job
		c.call(200, "POST", "/hfm/api/jobs/diff", `{"targets":[`+strings.Join(targets, ",")+`]}`, "", &j)
		return c.wait(j)
	}
	check := func(j job, env, name, kind, want string) {
		t.Helper()
		if got := j.status(env, name, kind); got != want {
			t.Errorf("%s/%s %s: %s, want %s", env, name, kind, got, want)
		}
	}
	first := diff()
	check(first, "test", "gateway", "", "changes")
	check(first, "test", "gateway", "crds", "changes")
	check(first, "prod", "gateway", "crds", "no_changes")
	check(first, "stage", "gateway", "", "no_changes")
	check(first, "stage", "logs", "", "changes")
	check(first, "prod", "shop-api", "", "changes")
	check(first, "dr", "shop-api", "", "error")

	// metrics in stage fails (cluster.yaml: apply_error), and a failure skips the rest, so it goes alone.
	var ids []string
	broken := ""
	for _, r := range first.Runs {
		switch {
		case r.Env == "stage" && r.Name == "metrics":
			broken = `"` + r.ID + `"`
		case r.Status == "changes":
			ids = append(ids, `"`+r.ID+`"`)
		}
	}
	apply := func(runs string) job {
		var j job
		body := `{"diff_job":"` + first.ID + `","runs":[` + runs + `]}`
		c.call(200, "POST", "/hfm/api/jobs/apply", body, "PROD", &j)
		return c.wait(j)
	}
	all := strings.Join(ids, ",")
	c.call(428, "POST", "/hfm/api/jobs/apply", `{"diff_job":"`+first.ID+`","runs":[`+all+`]}`, "", nil)
	check(apply(all), "test", "gateway", "", "applied")
	check(apply(broken), "stage", "metrics", "", "error")

	second := diff()
	for _, r := range second.Runs {
		want := "no_changes"
		if r.Env == "dr" {
			want = "error"
		} else if r.Env == "stage" && r.Name == "metrics" {
			want = "changes"
		}
		check(second, r.Env, r.Name, r.Kind, want)
	}
}

func TestVersionUpdate(t *testing.T) {
	c := start(t)
	var rows []struct {
		Index                  int
		Chart, Current, Status string
		Latest                 *string
		Error                  *string
	}
	c.call(200, "POST", "/hfm/api/versions/check", "{}", "", &rows)
	latest := map[string]string{}
	index := -1
	for _, r := range rows {
		if r.Error != nil {
			t.Fatalf("%s: %s", r.Chart, *r.Error)
		}
		latest[r.Chart] = *r.Latest
		if r.Chart == "demo/logs" {
			index = r.Index
		}
	}
	if latest["oci://registry.example.com/charts/gateway"] != "2.7.0" || latest["demo/logs"] != "3.0.0" || latest["demo/metrics"] != "5.1.0" {
		t.Fatalf("latest: %v", latest)
	}
	b, _ := json.Marshal(map[string]any{"index": index, "to": "2.1.0"})
	c.call(200, "POST", "/hfm/api/versions/values-diff", string(b), "", nil)
	b, _ = json.Marshal(map[string]any{"changes": []any{map[string]any{"index": index, "from": "2.0.0", "to": "2.1.0"}}})
	c.call(200, "POST", "/hfm/api/versions/apply", string(b), "", nil)
	text, err := os.ReadFile(filepath.Join(c.dir, "helmfile.yaml.gotmpl"))
	if err != nil || !strings.Contains(string(text), "version: 2.1.0") {
		t.Fatalf("working copy not updated: %v", err)
	}
}

func TestVaults(t *testing.T) {
	c := start(t)
	var subs []struct{ ID string }
	c.call(200, "GET", "/kvm/api/subscriptions", "", "", &subs)
	total := 0
	for _, s := range subs {
		var vaults []struct{ Name string }
		c.call(200, "GET", "/kvm/api/subscriptions/"+s.ID+"/vaults", "", "", &vaults)
		total += len(vaults)
	}
	if len(subs) != 2 || total != 5 {
		t.Fatalf("%d subscriptions, %d vaults", len(subs), total)
	}
	test, prod := "/kvm/api/vaults/kv-demo-test-01", "/kvm/api/vaults/kv-demo-prod-01"
	c.call(403, "GET", "/kvm/api/vaults/kv-demo-locked-01/secrets", "", "", nil)
	c.call(409, "GET", "/kvm/api/compare?app=shop&base=test&scope=api", "", "", nil)
	c.call(428, "PUT", test+"/secrets/first", `{"value":"one"}`, "", nil) // nobody has said that it is a test vault
	c.call(200, "PUT", "/kvm/api/vault-marks", `{"vaults":{"kv-demo-test-01":"test","kv-demo-stage-01":"test"}}`, "", nil)
	c.call(403, "GET", test+"/secrets/shop-test--worker--Old--Token/value", "", "", nil)

	// Create, update, read, delete, recover, purge.
	name := "/shop-test--api--New--Key"
	c.call(404, "GET", test+"/secrets"+name, "", "", nil)
	c.call(200, "PUT", test+"/secrets"+name, `{"value":"one"}`, "", nil)
	c.call(200, "PUT", test+"/secrets"+name, `{"value":"two"}`, "", nil)
	var value struct{ Value string }
	c.call(200, "GET", test+"/secrets"+name+"/value", "", "", &value)
	var detail struct{ Versions []struct{ Version string } }
	c.call(200, "GET", test+"/secrets"+name, "", "", &detail)
	if value.Value != "two" || len(detail.Versions) != 2 {
		t.Fatalf("value %q, %d versions", value.Value, len(detail.Versions))
	}
	c.call(200, "GET", test+"/secrets"+name+"/value?version="+detail.Versions[1].Version, "", "", &value)
	if value.Value != "one" {
		t.Fatalf("old version: %q", value.Value)
	}
	c.call(200, "DELETE", test+"/secrets"+name, "", "", nil)
	c.call(409, "PUT", test+"/secrets"+name, `{"value":"three"}`, "", nil)
	c.call(200, "POST", test+"/deleted"+name+"/recover", "", "", nil)
	c.call(200, "DELETE", test+"/secrets"+name, "", "", nil)
	c.call(200, "DELETE", test+"/deleted"+name, "", "", nil)
	c.call(200, "PUT", test+"/secrets"+name, `{"value":"four"}`, "", nil)

	c.call(200, "PUT", "/kvm/api/vaults/kv-demo-stage-01/secrets/shop-stage--api--Stripe--ApiKey", `{"value":"demo"}`, "", nil)

	// Production asks for confirmation, and purge protection holds.
	purge := prod + "/deleted/shop-prod--api--Legacy--Key"
	c.call(428, "DELETE", purge, "", "", nil)
	c.call(403, "DELETE", purge, "", "kv-demo-prod-01", nil)
}

func TestExternalSecrets(t *testing.T) {
	c := start(t)
	var out struct {
		Items []struct{ Name, Ready string }
	}
	c.call(200, "GET", "/kvm/api/vaults/kv-demo-test-01/externalsecrets?name=shop-test--common--Redis--Host", "", "", &out)
	if len(out.Items) != 1 || out.Items[0].Name != "shared" || out.Items[0].Ready != "True" {
		t.Fatalf("%+v", out)
	}
	c.call(200, "GET", "/kvm/api/vaults/kv-demo-stage-01/externalsecrets?name=shop-stage--api--Stripe--ApiKey", "", "", &out)
	if len(out.Items) != 1 || out.Items[0].Ready != "False" {
		t.Fatalf("%+v", out)
	}
	c.call(200, "GET", "/kvm/api/vaults/kv-demo-test-01/externalsecrets?name=mail-sender", "", "", &out)
	if len(out.Items) != 0 { // the cluster reads that name from another vault
		t.Fatalf("%+v", out)
	}
	var clusters struct {
		Vaults      map[string][]struct{ Context string }
		Unreachable []string
	}
	c.call(200, "GET", "/kvm/api/clusters", "", "", &clusters)
	if len(clusters.Vaults) != 5 || len(clusters.Vaults["kv-demo-shared-01"]) != 2 || strings.Join(clusters.Unreachable, ",") != "demo-dr" {
		t.Fatalf("%+v", clusters)
	}
}

func TestEditedFilesAreKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "azure.yaml")
	if err := os.WriteFile(path, []byte("subscriptions: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := unpack(dir); err != nil {
		t.Fatal(err)
	}
	if data, _, err := config.Raw(path); err != nil || string(data) != "subscriptions: []\n" {
		t.Fatalf("overwritten: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "helmfile.yaml.gotmpl")); err != nil {
		t.Fatal(err)
	}
}

func TestBudget(t *testing.T) {
	c := start(t)
	type view struct {
		Loading bool
		Error   string
		Notes   []string
		Months  []struct{ State, Error string }
		Kinds   []struct {
			Key             string
			Count, Unlisted int
			Cost            []float64
		}
		Items []struct{ Name, Kind string }
	}
	read := func(sub string) view {
		var v view
		for i := 0; i < 500; i++ {
			v = view{}
			c.call(200, "GET", "/bgm/api/inventory?subscription="+sub, "", "", &v)
			if !v.Loading {
				return v
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("the inventory did not finish")
		return v
	}
	v := read("00000000-0000-0000-0000-000000000001")
	if v.Error != "" || len(v.Notes) != 0 || len(v.Months) != 7 {
		t.Fatalf("%+v", v)
	}
	// Every amount of budget.yaml is on the page, once.
	b, err := loadBudget("data/budget.yaml", 0)
	if err != nil {
		t.Fatal(err)
	}
	for m := range v.Months {
		want, got := 0.0, 0.0
		for _, r := range append(b.file.Subscriptions[0].Resources, b.file.Subscriptions[0].Charges...) {
			if m < len(r.Cost) {
				want += r.Cost[m]
			}
		}
		for _, k := range v.Kinds {
			got += k.Cost[m]
		}
		if d := want - got; d > 1e-6 || d < -1e-6 {
			t.Errorf("month %d: %v on the page, %v in the file", m, got, want)
		}
	}
	counts := map[string][2]int{}
	for _, k := range v.Kinds {
		counts[k.Key] = [2]int{k.Count, k.Unlisted}
	}
	for key, want := range map[string][2]int{"aks": {1, 0}, "pvc": {4, 2}, "postgresql": {2, 0}, "vnet": {2, 0}, "vm": {0, 1}, "disk": {0, 0}, "reservation": {1, 0}} {
		if counts[key] != want {
			t.Errorf("%s: %v, want %v", key, counts[key], want)
		}
	}
	v = read("00000000-0000-0000-0000-000000000003")
	if len(v.Kinds) != 2 || v.Months[0].State != "error" {
		t.Errorf("without cost access: %+v", v)
	}
}

// The recommendations page of the demo has an example of every rule.
func TestAdvice(t *testing.T) {
	c := start(t)
	subs := "00000000-0000-0000-0000-000000000001,00000000-0000-0000-0000-000000000002,00000000-0000-0000-0000-000000000004"
	var v struct{ Loading bool }
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if c.call(200, "GET", "/bgm/api/inventory?subscription="+subs, "", "", &v); !v.Loading {
			break
		}
		if time.Now().After(end) {
			t.Fatal("still loading")
		}
	}
	var a struct {
		Total float64
		Items []struct {
			Rule, Title string
			Amount      *float64
			Counted     bool
		}
		Gaps []string
	}
	c.call(200, "GET", "/bgm/api/advice?subscription="+subs, "", "", &a)
	sum, rules := 0.0, map[string]bool{}
	for _, r := range a.Items {
		rules[r.Rule] = true
		if r.Counted {
			sum += *r.Amount
		}
	}
	for _, rule := range []string{"unattached-disks", "unused-ips", "stopped", "match-reservation", "node-pool-size", "postgresql-size", "postgresql-ha", "postgresql-storage", "new-reservation", "growth"} {
		if !rules[rule] {
			t.Errorf("no example of %s", rule)
		}
	}
	if d := sum - a.Total; d > 0.01 || d < -0.01 || len(a.Gaps) > 0 {
		t.Errorf("total %v, sum %v, gaps %q", a.Total, sum, a.Gaps)
	}
}
