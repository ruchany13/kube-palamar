package kvm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/core/server"
)

// ---- eso ----------------------------------------------------------------------

func TestParseAppCommonAndService(t *testing.T) {
	p := eso.Default().Parse("lumo-test--common--Cache--Password")
	if p.Kind != "app" || *p.Prefix != "lumo-test" || *p.Scope != "common" || *p.DotnetKey != "Cache__Password" ||
		*p.K8sSecret != "shared-secrets" {
		t.Fatalf("unexpected parse: %+v", p)
	}
	p = eso.Default().Parse("lumo-test--billing-api--ConnectionStrings--DefaultConnection")
	if *p.Scope != "billing-api" || *p.K8sSecret != "billing-api-secrets" {
		t.Fatalf("unexpected parse: %+v", p)
	}
}

func TestParsePlatformAndOther(t *testing.T) {
	p := eso.Default().Parse("platform--otel--Collector--Token")
	if p.Kind != "platform" || *p.Scope != "otel" {
		t.Fatalf("unexpected parse: %+v", p)
	}
	if eso.Default().Parse("legacy-secret").Kind != "other" {
		t.Fatal("legacy-secret should be other")
	}
}

func TestDiscoverPresets(t *testing.T) {
	names := []string{"platform--a--b", "lumo-test--web--X", "lumo-stage--common--Y", "lumo-test--common--Z", "odd"}
	byID := map[string]Preset{}
	for _, p := range DiscoverPresets(eso.Default(), names) {
		byID[p.ID] = p
	}
	if byID["platform"].Label != "Infra" || byID["platform"].Count != 1 {
		t.Fatalf("platform preset: %+v", byID["platform"])
	}
	if byID["lumo-test"].Count != 2 || *byID["lumo-test"].Regex != `^lumo-test--` {
		t.Fatalf("lumo-test preset: %+v %s", byID["lumo-test"], *byID["lumo-test"].Regex)
	}
	if byID["other"].Count != 1 {
		t.Fatalf("other preset: %+v", byID["other"])
	}
}

func TestIsProdVault(t *testing.T) {
	if !IsProdVault(eso.Default(), "kv-mon-prod-01", nil) {
		t.Fatal("prod in name")
	}
	if !IsProdVault(eso.Default(), "kv-core-01", []string{"lumo-prod--common--A"}) {
		t.Fatal("prod secret names")
	}
	if !IsProdVault(eso.Default(), "kv-unknown-01", nil) {
		t.Fatal("unknown vaults count as prod")
	}
	if IsProdVault(eso.Default(), "kv-core-tst-01", []string{"lumo-test--common--A", "lumo-stage--x--B"}) {
		t.Fatal("tst vault is not prod")
	}
}

func TestBuildNameNormalizes(t *testing.T) {
	if n, _ := eso.AppSecret("lumo", "test", "web", "ConnectionStrings:DefaultConnection"); n != "lumo-test--web--ConnectionStrings--DefaultConnection" {
		t.Fatal(n)
	}
	if n, _ := eso.AppSecret("lumo", "test", "common", "A__B"); n != "lumo-test--common--A--B" {
		t.Fatal(n)
	}
	if _, err := eso.AppSecret("lumo", "test", "web", "bad.key"); err == nil {
		t.Fatal("bad.key should fail")
	}
}

func TestRelatedOverride(t *testing.T) {
	names := map[string]bool{"lumo-test--common--Db--Pwd": true, "lumo-test--web--Db--Pwd": true, "lumo-stage--web--Db--Pwd": true}
	if r := Related(eso.Default(), "lumo-test--web--Db--Pwd", names); r["overrides"] != "lumo-test--common--Db--Pwd" {
		t.Fatalf("%v", r)
	}
	if r := Related(eso.Default(), "lumo-test--common--Db--Pwd", names); !reflect.DeepEqual(r["overridden_by"], []string{"lumo-test--web--Db--Pwd"}) {
		t.Fatalf("%v", r)
	}
}

func TestESMatches(t *testing.T) {
	var es externalSecret
	raw := `{"spec": {"dataFrom": [{"find": {"name": {"regexp": "^lumo-test--web--"}}}, {"find": {"name": {"regexp": "(?<=bad)"}}}],
	          "data": [{"remoteRef": {"key": "platform--gateway--AdminKey"}}]}}`
	if err := json.Unmarshal([]byte(raw), &es); err != nil {
		t.Fatal(err)
	}
	if !es.Matches("lumo-test--web--A") || !es.Matches("platform--gateway--AdminKey") || es.Matches("lumo-test--common--A") {
		t.Fatal("unexpected match result")
	}
}

// ---- api ------------------------------------------------------------------------

type fakeBackend struct {
	mu       sync.Mutex
	items    map[string]SecretProps
	vaults   map[string][]string // per-vault names for comparisons; nil value = listing fails
	disabled map[string]bool
	listed   []string
	calls    []string
}

func bp(b bool) *bool { return &b }

func newFake(names ...string) *fakeBackend {
	b := &fakeBackend{items: map[string]SecretProps{}, disabled: map[string]bool{}}
	for _, n := range names {
		b.items[n] = SecretProps{Name: n, Enabled: bp(true), Tags: map[string]string{}}
	}
	return b
}

func (b *fakeBackend) call(s string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, s)
}

func (b *fakeBackend) ListSubscriptions() ([]Subscription, error) { return []Subscription{}, nil }
func (b *fakeBackend) ListVaults(string) ([]VaultInfo, error)     { return []VaultInfo{}, nil }
func (b *fakeBackend) VaultInfo(v string) VaultInfo {
	return VaultInfo{Name: v, URI: "https://" + v + ".vault.azure.net/"}
}
func (b *fakeBackend) ListSecrets(vault string, _ bool) (float64, []SecretProps, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.listed = append(b.listed, vault)
	out := []SecretProps{}
	if b.vaults != nil {
		names, ok := b.vaults[vault]
		if ok && names == nil {
			return 0, nil, errors.New("Forbidden: no list permission")
		}
		for _, n := range names {
			out = append(out, SecretProps{Name: n, Enabled: bp(!b.disabled[n])})
		}
		return 1, out, nil
	}
	for _, s := range b.items {
		out = append(out, s)
	}
	sortByName(out)
	return 1, out, nil
}
func (b *fakeBackend) CachedNames(string) map[string]bool {
	out := map[string]bool{}
	for n := range b.items {
		out[n] = true
	}
	return out
}
func (b *fakeBackend) GetSecretProps(_, name string) (SecretProps, error) {
	p, ok := b.items[name]
	if !ok {
		return p, fmt.Errorf("Secret metadata not found: %s: %w", name, ErrNotFound)
	}
	return p, nil
}
func (b *fakeBackend) ListVersions(_, name string) ([]SecretProps, error) {
	p, err := b.GetSecretProps("", name)
	return []SecretProps{p}, err
}
func (b *fakeBackend) GetValue(string, string, string) (string, error) { return "v", nil }
func (b *fakeBackend) SetSecret(_, name, value string, ct *string, tags map[string]string) (SecretProps, error) {
	b.call("set " + name + "=" + value)
	p := SecretProps{Name: name, Enabled: bp(true), ContentType: ct, Tags: tags}
	b.items[name] = p
	return p, nil
}
func (b *fakeBackend) SetEnabled(_, name string, on bool) (SecretProps, error) {
	b.call(fmt.Sprintf("enabled %s=%v", name, on))
	return b.items[name], nil
}
func (b *fakeBackend) Delete(_, name string) error { b.call("delete " + name); return nil }
func (b *fakeBackend) Bulk(_, action string, names []string) []BulkResult {
	b.call(action + " " + strings.Join(names, ","))
	out := []BulkResult{}
	for _, n := range names {
		out = append(out, BulkResult{Name: n, OK: true})
	}
	return out
}
func (b *fakeBackend) ListDeleted(string) ([]DeletedProps, error) { return []DeletedProps{}, nil }
func (b *fakeBackend) Recover(_, name string) (SecretProps, error) {
	b.call("recover " + name)
	return SecretProps{Name: name}, nil
}
func (b *fakeBackend) Purge(_, name string) error { b.call("purge " + name); return nil }

type fakeKube struct {
	matches []map[string]any
	calls   []string
}

func (k *fakeKube) Available() bool { return true }
func (k *fakeKube) ContextsFor(string, string, bool) ([]string, error) {
	return []string{"prod-context"}, nil
}
func (k *fakeKube) Find(string, string) ([]map[string]any, error) { return k.matches, nil }
func (k *fakeKube) ForceSync(c, ns, name string) (map[string]any, error) {
	k.calls = append(k.calls, c+"/"+ns+"/"+name)
	return map[string]any{"context": c, "namespace": ns, "name": name, "ready": "True"}, nil
}

type client struct {
	t   *testing.T
	h   http.Handler
	cfg Config
}

func newClient(t *testing.T, b Backend, k Kube, cfg Config) *client {
	c := &client{t: t, cfg: cfg}
	var kube Kube
	if k != nil {
		kube = k
	}
	c.h = NewServer(b, kube, func() Config { return c.cfg }, server.AllowedHosts("KVM_TEST_HOSTS", nil), nil)
	return c
}

type resp struct {
	code int
	body []byte
}

func (r resp) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("bad json %q: %v", r.body, err)
	}
}

func (c *client) req(method, url string, body any, headers map[string]string) resp {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	if !strings.HasPrefix(url, "http") {
		url = "http://127.0.0.1" + url
	}
	r := httptest.NewRequest(method, url, &buf)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	return resp{w.Code, w.Body.Bytes()}
}

var hd = map[string]string{"X-KVM": "1"}

func with(extra map[string]string) map[string]string {
	out := map[string]string{"X-KVM": "1"}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func TestCrossSiteBlockedAndLocalHosts(t *testing.T) {
	c := newClient(t, newFake(), nil, Config{})
	if r := c.req("GET", "/api/vaults/kv-a/secrets", nil, nil); r.code != 403 {
		t.Fatalf("no header: %d", r.code)
	}
	if r := c.req("GET", "/api/vaults/kv-a/secrets", nil, with(map[string]string{"Origin": "https://evil.example"})); r.code != 403 {
		t.Fatalf("cross origin: %d", r.code)
	}
	if r := c.req("GET", "/api/vaults/kv-a/secrets", nil, hd); r.code != 200 {
		t.Fatalf("local: %d %s", r.code, r.body)
	}
	alias := "http://kvm.workstation.internal:8765"
	if r := c.req("GET", alias+"/api/vaults/kv-a/secrets", nil, with(map[string]string{"Origin": alias})); r.code != 200 {
		t.Fatalf("internal alias: %d %s", r.code, r.body)
	}
	if r := c.req("GET", "http://evil.example/api/vaults/kv-a/secrets", nil, hd); r.code != 400 {
		t.Fatalf("evil host: %d", r.code)
	}
}

func TestUIIsServed(t *testing.T) {
	c := newClient(t, newFake(), nil, Config{})
	for _, p := range []string{"/", "/static/app.js", "/kit/base.css"} {
		if r := c.req("GET", p, nil, nil); r.code != 200 {
			t.Fatalf("%s: %d", p, r.code)
		}
	}
	if r := c.req("GET", "/api/nope", nil, hd); r.code != 404 {
		t.Fatalf("unknown api: %d", r.code)
	}
}

func TestSecretsResponseHasPresetsAndProdFlag(t *testing.T) {
	c := newClient(t, newFake("lumo-prod--common--A", "platform--x--Y"), nil, Config{})
	var r struct {
		Prod    bool     `json:"prod"`
		Presets []Preset `json:"presets"`
		Secrets []struct {
			Name string  `json:"name"`
			ESO  ESOName `json:"eso"`
		} `json:"secrets"`
	}
	c.req("GET", "/api/vaults/kv-core-01/secrets", nil, hd).json(t, &r)
	ids := []string{}
	for _, p := range r.Presets {
		ids = append(ids, p.ID)
	}
	if !r.Prod || !reflect.DeepEqual(ids, []string{"platform", "lumo-prod"}) {
		t.Fatalf("prod=%v presets=%v", r.Prod, ids)
	}
	if len(r.Secrets) != 2 || r.Secrets[0].ESO.Kind == "" {
		t.Fatalf("secrets: %+v", r.Secrets)
	}
}

func TestWriteStatusDoesNotExposeSecretValues(t *testing.T) {
	c := newClient(t, newFake("lumo-test--web--A"), nil, Config{NonProdVaults: []string{"kv-t"}})
	r := c.req("GET", "/api/vaults/kv-t/write-status", nil, hd)
	var got map[string]any
	r.json(t, &got)
	if r.code != 200 || !reflect.DeepEqual(got, map[string]any{"vault": "kv-t", "prod": false}) {
		t.Fatalf("%d %v", r.code, got)
	}
}

func TestProdMutationRequiresConfirmHeader(t *testing.T) {
	b := newFake("lumo-prod--common--A")
	c := newClient(t, b, nil, Config{})
	body := map[string]any{"action": "disable", "names": []string{"lumo-prod--common--A"}}
	if r := c.req("POST", "/api/vaults/kv-core-01/bulk", body, hd); r.code != 428 {
		t.Fatalf("unconfirmed: %d", r.code)
	}
	if r := c.req("POST", "/api/vaults/kv-core-01/bulk", body, with(map[string]string{"X-KVM-Confirm": "kv-other"})); r.code != 428 {
		t.Fatalf("wrong vault confirmed: %d", r.code)
	}
	r := c.req("POST", "/api/vaults/kv-core-01/bulk", body, with(map[string]string{"x-kvm-confirm": "kv-core-01"}))
	var got struct{ OK int }
	r.json(t, &got)
	if r.code != 200 || got.OK != 1 || !reflect.DeepEqual(b.calls, []string{"disable lumo-prod--common--A"}) {
		t.Fatalf("%d %s %v", r.code, r.body, b.calls)
	}
}

func TestProdGuardOnEveryMutation(t *testing.T) {
	b := newFake("lumo-prod--common--A")
	c := newClient(t, b, nil, Config{ProdVaults: []string{"kv-safe-tst-01"}})
	v := "/api/vaults/kv-safe-tst-01"
	cases := []struct {
		method, path string
		body         any
	}{
		{"PUT", v + "/secrets/lumo-prod--common--A", map[string]string{"value": "x"}},
		{"PATCH", v + "/secrets/lumo-prod--common--A", map[string]bool{"enabled": false}},
		{"DELETE", v + "/secrets/lumo-prod--common--A", nil},
		{"POST", v + "/deleted/lumo-prod--common--A/recover", nil},
		{"DELETE", v + "/deleted/lumo-prod--common--A", nil},
	}
	for _, tc := range cases {
		if r := c.req(tc.method, tc.path, tc.body, hd); r.code != 428 {
			t.Fatalf("%s %s: %d", tc.method, tc.path, r.code)
		}
	}
	if len(b.calls) != 0 {
		t.Fatalf("backend was called: %v", b.calls)
	}
	ok := with(map[string]string{"X-KVM-Confirm": "kv-safe-tst-01"})
	for _, tc := range cases {
		if r := c.req(tc.method, tc.path, tc.body, ok); r.code != 200 {
			t.Fatalf("confirmed %s %s: %d %s", tc.method, tc.path, r.code, r.body)
		}
	}
}

func TestNonProdBulkAndValidation(t *testing.T) {
	c := newClient(t, newFake("lumo-test--web--A"), nil, Config{NonProdVaults: []string{"kv-t"}})
	if r := c.req("POST", "/api/vaults/kv-t/bulk", map[string]any{"action": "delete", "names": []string{"lumo-test--web--A"}}, hd); r.code != 200 {
		t.Fatalf("delete: %d %s", r.code, r.body)
	}
	if r := c.req("POST", "/api/vaults/kv-t/bulk", map[string]any{"action": "purge", "names": []string{"x"}}, hd); r.code != 422 {
		t.Fatalf("bad action: %d", r.code)
	}
	if r := c.req("POST", "/api/vaults/kv-t/bulk", map[string]any{"action": "delete", "names": []string{"bad.name"}}, hd); r.code != 400 {
		t.Fatalf("bad name: %d", r.code)
	}
	if r := c.req("POST", "/api/vaults/kv-t/bulk", map[string]any{"action": "delete", "names": []string{}}, hd); r.code != 422 {
		t.Fatalf("empty names: %d", r.code)
	}
	if r := c.req("GET", "/api/vaults/kv-t/secrets/bad.name", nil, hd); r.code != 400 {
		t.Fatalf("bad detail name: %d", r.code)
	}
	if r := c.req("GET", "/api/vaults/kv-t/secrets/lumo-test--web--Missing", nil, hd); r.code != 404 {
		t.Fatalf("missing secret: %d", r.code)
	}
	if r := c.req("PUT", "/api/vaults/kv-t/secrets/lumo-test--web--A", map[string]string{"value": ""}, hd); r.code != 422 {
		t.Fatalf("empty value: %d", r.code)
	}
}

func TestUnknownVaultRequiresProdConfirmation(t *testing.T) {
	b := newFake("lumo-test--web--A")
	c := newClient(t, b, nil, Config{})
	if r := c.req("POST", "/api/vaults/kv-unknown/bulk", map[string]any{"action": "disable", "names": []string{"lumo-test--web--A"}}, hd); r.code != 428 {
		t.Fatalf("%d", r.code)
	}
	if len(b.calls) != 0 {
		t.Fatalf("calls: %v", b.calls)
	}
}

func TestForceSyncRequiresProdConfirmationAndMatchingExternalSecret(t *testing.T) {
	secret := "lumo-prod--common--A"
	es := map[string]any{"namespace": "apps", "name": "sync-a"}
	kube := &fakeKube{matches: []map[string]any{es}}
	c := newClient(t, newFake(secret), kube, Config{})
	body := map[string]string{"context": "prod-context", "namespace": "apps", "name": "sync-a", "secret": secret}
	if r := c.req("POST", "/api/vaults/kv-core-01/force-sync", body, hd); r.code != 428 || len(kube.calls) != 0 {
		t.Fatalf("unconfirmed: %d %v", r.code, kube.calls)
	}
	confirmed := with(map[string]string{"X-KVM-Confirm": "kv-core-01"})
	kube.matches = nil
	unmatched := map[string]string{"context": "prod-context", "namespace": "apps", "name": "sync-a", "secret": "lumo-prod--common--Other"}
	if r := c.req("POST", "/api/vaults/kv-core-01/force-sync", unmatched, confirmed); r.code != 400 || len(kube.calls) != 0 {
		t.Fatalf("unmatched: %d %v", r.code, kube.calls)
	}
	wrongCtx := map[string]string{"context": "other", "namespace": "apps", "name": "sync-a", "secret": secret}
	if r := c.req("POST", "/api/vaults/kv-core-01/force-sync", wrongCtx, confirmed); r.code != 400 {
		t.Fatalf("wrong context: %d", r.code)
	}
	kube.matches = []map[string]any{es}
	if r := c.req("POST", "/api/vaults/kv-core-01/force-sync", body, confirmed); r.code != 200 ||
		!reflect.DeepEqual(kube.calls, []string{"prod-context/apps/sync-a"}) {
		t.Fatalf("confirmed: %d %s %v", r.code, r.body, kube.calls)
	}
}

func TestExternalSecretsWithoutKubectl(t *testing.T) {
	c := newClient(t, newFake(), nil, Config{})
	if r := c.req("GET", "/api/vaults/kv-t/externalsecrets?name=lumo-test--web--A", nil, hd); r.code != 503 {
		t.Fatalf("%d", r.code)
	}
}

func TestSetSecretKeepsContentType(t *testing.T) {
	b := newFake("lumo-test--web--A")
	p := b.items["lumo-test--web--A"]
	ct := "text/plain"
	p.ContentType, p.Tags = &ct, map[string]string{"owner": "team-a"}
	b.items["lumo-test--web--A"] = p
	c := newClient(t, b, nil, Config{NonProdVaults: []string{"kv-t"}})
	r := c.req("PUT", "/api/vaults/kv-t/secrets/lumo-test--web--A", map[string]string{"value": "v2"}, hd)
	var got SecretProps
	r.json(t, &got)
	if r.code != 200 || got.ContentType == nil || *got.ContentType != "text/plain" || got.Tags["owner"] != "team-a" {
		t.Fatalf("%d %s", r.code, r.body)
	}
}

func TestBuildNameEndpoint(t *testing.T) {
	c := newClient(t, newFake(), nil, Config{})
	build := func(scope, key string) []builtName {
		r := c.req("POST", "/api/build-name", map[string]any{"scope": scope, "key": key,
			"targets": []map[string]string{{"app": "lumo", "env": "test"}, {"group": "platform"}, {"group": "nope"}}}, hd)
		var got struct{ Names []builtName }
		r.json(t, &got)
		if r.code != 200 || len(got.Names) != 3 || got.Names[2].Error == "" {
			t.Fatalf("%d %s", r.code, r.body)
		}
		return got.Names
	}
	n := build("web", "A:B")
	if n[0].Name != "lumo-test--web--A--B" || *n[0].ESO.K8sSecret != "web-secrets" || n[1].Name != "platform--web--A--B" {
		t.Fatalf("%+v", n)
	}
	for _, bad := range [][2]string{{"web", "a.b"}, {"web", ""}, {"", "a"}, {"Web_x", "a"}} {
		if n := build(bad[0], bad[1]); n[0].Error == "" || n[0].Name != "" || n[1].Error == "" {
			t.Errorf("%v: %+v", bad, n)
		}
	}
}

// ---- Azure backend logic (fake data plane) ----------------------------------------

type fakeSecrets struct {
	versions   func(name string) ([]SecretProps, error)
	valueCalls int
	recovered  []string
}

func (f *fakeSecrets) List(context.Context) ([]SecretProps, error) {
	return []SecretProps{{Name: "b"}, {Name: "a"}}, nil
}
func (f *fakeSecrets) Versions(_ context.Context, name string) ([]SecretProps, error) {
	return f.versions(name)
}
func (f *fakeSecrets) Value(context.Context, string, string) (string, error) {
	f.valueCalls++
	return "", errors.New("must not read a secret value")
}
func (f *fakeSecrets) Set(_ context.Context, name, _ string, ct *string, tags map[string]string) (SecretProps, error) {
	return SecretProps{Name: name, ContentType: ct, Tags: tags}, nil
}
func (f *fakeSecrets) SetEnabled(_ context.Context, name string, on bool) (SecretProps, error) {
	if name == "broken" {
		return SecretProps{}, errors.New("Forbidden\nmore lines")
	}
	return SecretProps{Name: name, Enabled: &on}, nil
}
func (f *fakeSecrets) Delete(context.Context, string) error            { return nil }
func (f *fakeSecrets) Deleted(context.Context) ([]DeletedProps, error) { return nil, nil }
func (f *fakeSecrets) Recover(_ context.Context, name string) error {
	f.recovered = append(f.recovered, name)
	return nil
}
func (f *fakeSecrets) Purge(context.Context, string) error { return nil }

func fakeAzure(f *fakeSecrets) *AzureBackend {
	b := newBackend(nil, func(string) (secretsAPI, error) { return f, nil })
	b.sleep = func(time.Duration) {}
	return b
}

func TestDisabledSecretMetadataDoesNotReadValue(t *testing.T) {
	old, now := time.Unix(100, 0), time.Unix(200, 0)
	f := &fakeSecrets{versions: func(string) ([]SecretProps, error) {
		return []SecretProps{{Name: "temporary", Version: "v1", CreatedOn: &old}, {Name: "temporary", Version: "v2", Enabled: bp(false), CreatedOn: &now}}, nil
	}}
	p, err := fakeAzure(f).GetSecretProps("vault", "temporary")
	if err != nil || p.Version != "v2" || *p.Enabled || f.valueCalls != 0 {
		t.Fatalf("%+v %v calls=%d", p, err, f.valueCalls)
	}
}

func TestRecoverDisabledSecretWaitsForMetadata(t *testing.T) {
	calls := 0
	f := &fakeSecrets{versions: func(string) ([]SecretProps, error) {
		calls++
		if calls == 1 {
			return nil, nil // not visible yet
		}
		return []SecretProps{{Name: "temporary", Enabled: bp(false)}}, nil
	}}
	p, err := fakeAzure(f).Recover("vault", "temporary")
	if err != nil || p.Name != "temporary" || calls != 2 || f.valueCalls != 0 || len(f.recovered) != 1 {
		t.Fatalf("%+v %v calls=%d", p, err, calls)
	}
}

func TestRecoverTimeoutIsExplicit(t *testing.T) {
	f := &fakeSecrets{versions: func(string) ([]SecretProps, error) { return nil, nil }}
	_, err := fakeAzure(f).Recover("vault", "temporary")
	if err == nil || !strings.Contains(err.Error(), "Recovery accepted") {
		t.Fatalf("%v", err)
	}
}

func TestCacheFollowsMutationsAndBulkReportsErrors(t *testing.T) {
	f := &fakeSecrets{versions: func(string) ([]SecretProps, error) { return nil, nil }}
	b := fakeAzure(f)
	_, items, _ := b.ListSecrets("vault", false)
	if items[0].Name != "a" || items[1].Name != "b" {
		t.Fatalf("not sorted: %v", items)
	}
	if _, err := b.SetSecret("vault", "c", "x", nil, nil); err != nil {
		t.Fatal(err)
	}
	_ = b.Delete("vault", "a")
	names := sortedKeys(b.CachedNames("vault"))
	if !reflect.DeepEqual(names, []string{"b", "c"}) {
		t.Fatalf("cache: %v", names)
	}
	res := b.Bulk("vault", "disable", []string{"b", "broken"})
	if !res[0].OK || res[1].OK || res[1].Error != "Forbidden" {
		t.Fatalf("bulk: %+v", res)
	}
	if err := HTTPError(fmt.Errorf("x: %w", ErrNotFound)); server.StatusOf(err, 0) != 404 {
		t.Fatalf("not found mapping: %v", err)
	}
	if err := HTTPError(errors.New("boom")); server.StatusOf(err, 0) != 502 {
		t.Fatalf("fallback mapping: %v", err)
	}
}

// ---- env comparison ----------------------------------------------------------------

var apps = Apps{{Name: "lumo", Envs: []EnvVault{{"test", "kv-tst"}, {"stage", "kv-tst"}, {"prod", "kv-prd"}}}}

var tst = []string{"lumo-test--common--Db--Pwd", "lumo-test--web--Api--Key", "lumo-test--web--Only--Test",
	"lumo-stage--common--Db--Pwd", "lumo-stage--web--Api--Key", "lumo-stage--web--Stage--Extra",
	"platform--otel--Token", "lumo-testx--common--Db--Pwd"}
var prd = []string{"lumo-prod--common--Db--Pwd", "lumo-prod--web--Api--Key", "nimbus-prod--common--Db--Pwd",
	"lumo-prod--auth--Jwt--Key"}

func vaultsFake(vaults map[string][]string) *fakeBackend {
	b := newFake()
	b.vaults = vaults
	b.disabled = map[string]bool{"lumo-prod--web--Api--Key": true}
	return b
}

type cmpReport struct {
	Rows []struct {
		Key, Scope, Path string
		Cells            map[string]string
	}
	Extra []struct {
		Key   string
		Cells map[string]string
	}
	Scopes []string
	Envs   []struct {
		Env               string
		Base              bool
		Missing, Disabled int
		Error             *string
	}
}

func TestCompareEnvsAllScopes(t *testing.T) {
	c := newClient(t, vaultsFake(map[string][]string{"kv-tst": tst, "kv-prd": prd}), nil, Config{Apps: apps})
	var list []map[string]any
	c.req("GET", "/api/compare/apps", nil, hd).json(t, &list)
	want := `[{"app":"lumo","envs":[{"env":"test","vault":"kv-tst"},{"env":"stage","vault":"kv-tst"},{"env":"prod","vault":"kv-prd"}]}]`
	if got, _ := json.Marshal(list); string(got) != want {
		t.Fatalf("apps: %s", got)
	}
	var r cmpReport
	c.req("GET", "/api/compare?app=lumo&base=test", nil, hd).json(t, &r)
	rows := map[string]map[string]string{}
	for _, x := range r.Rows {
		rows[x.Key] = x.Cells
	}
	wantRows := map[string]map[string]string{
		"common--Db--Pwd": {"test": "ok", "stage": "ok", "prod": "ok"},
		"web--Api--Key":   {"test": "ok", "stage": "ok", "prod": "disabled"},
		"web--Only--Test": {"test": "ok", "stage": "missing", "prod": "missing"},
	}
	if !reflect.DeepEqual(rows, wantRows) {
		t.Fatalf("rows: %v", rows)
	}
	extra := map[string]map[string]string{}
	for _, x := range r.Extra {
		extra[x.Key] = x.Cells
	}
	wantExtra := map[string]map[string]string{
		"web--Stage--Extra": {"test": "missing", "stage": "ok", "prod": "missing"},
		"auth--Jwt--Key":    {"test": "missing", "stage": "missing", "prod": "ok"},
	}
	if !reflect.DeepEqual(extra, wantExtra) {
		t.Fatalf("extra: %v", extra)
	}
	if !reflect.DeepEqual(r.Scopes, []string{"auth", "common", "web"}) {
		t.Fatalf("scopes: %v", r.Scopes)
	}
	env := map[string]int{}
	for i, e := range r.Envs {
		env[e.Env] = i
	}
	if !r.Envs[env["test"]].Base || r.Envs[env["stage"]].Missing != 1 || r.Envs[env["prod"]].Missing != 1 || r.Envs[env["prod"]].Disabled != 1 {
		t.Fatalf("envs: %+v", r.Envs)
	}
}

func TestCompareEnvsScopeDisabledAndVaultError(t *testing.T) {
	b := vaultsFake(map[string][]string{"kv-tst": tst, "kv-prd": {"lumo-prod--web--Api--Key"}})
	c := newClient(t, b, nil, Config{Apps: apps})
	var r cmpReport
	c.req("GET", "/api/compare?app=lumo&base=prod&scope=web", nil, hd).json(t, &r)
	if len(r.Rows) != 1 || r.Rows[0].Key != "web--Api--Key" || r.Rows[0].Path != "Api--Key" ||
		!reflect.DeepEqual(r.Rows[0].Cells, map[string]string{"test": "ok", "stage": "ok", "prod": "disabled"}) {
		t.Fatalf("rows: %+v", r.Rows)
	}
	keys := []string{}
	for _, x := range r.Extra {
		keys = append(keys, x.Key)
	}
	sort.Strings(keys)
	if !reflect.DeepEqual(keys, []string{"web--Only--Test", "web--Stage--Extra"}) {
		t.Fatalf("extra: %v", keys)
	}
	count := 0
	for _, v := range b.listed {
		if v == "kv-tst" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("kv-tst listed %d times", count)
	}

	b.vaults["kv-prd"] = nil
	r = cmpReport{}
	c.req("GET", "/api/compare?app=lumo&base=test", nil, hd).json(t, &r)
	for _, e := range r.Envs {
		if e.Env == "prod" && (e.Error == nil || !strings.Contains(*e.Error, "Forbidden") || e.Missing != 0) {
			t.Fatalf("prod env: %+v", e)
		}
	}
	for _, x := range r.Rows {
		if x.Cells["prod"] != "error" {
			t.Fatalf("row %s: %v", x.Key, x.Cells)
		}
	}
	if r := c.req("GET", "/api/compare?app=nope&base=test", nil, hd); r.code != 404 {
		t.Fatalf("unknown app: %d", r.code)
	}
	if r := c.req("GET", "/api/compare?app=lumo&base=dev", nil, hd); r.code != 400 {
		t.Fatalf("unknown env: %d", r.code)
	}
}

// ---- config -------------------------------------------------------------------------

func TestLiveConfigReloadsAndKeepsAppOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kvm.yaml")
	if err := os.WriteFile(path, []byte("apps: {old: {test: kv-old}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	live := NewLiveConfig(path)
	if envs, ok := live.Get().Apps.Find("old"); !ok || envs[0].Vault != "kv-old" {
		t.Fatalf("%+v", live.Get())
	}
	cfg := `apps:
  lumo:
    test: kv-tst
    stage: kv-tst
    prod: kv-prd
prod_vaults: [kv-prd]
non_prod_vaults: [kv-tst]
kube_contexts:
  kv-prd: lumo-prod
`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Minute)
	_ = os.Chtimes(path, future, future)
	c := live.Get()
	envs, _ := c.Apps.Find("lumo")
	order := []string{}
	for _, e := range envs {
		order = append(order, e.Env)
	}
	if !reflect.DeepEqual(order, []string{"test", "stage", "prod"}) || c.ProdVaults[0] != "kv-prd" || c.KubeContexts["kv-prd"] != "lumo-prod" {
		t.Fatalf("%+v", c)
	}
	kube := NewKubectl(nil, func() map[string]string { return live.Get().KubeContexts })
	if got, err := kube.ContextsFor("https://kv-prd.vault.azure.net/", "kv-prd", false); err != nil || !reflect.DeepEqual(got, []string{"lumo-prod"}) {
		t.Fatalf("%v %v", got, err)
	}
	// A broken edit keeps the last good config.
	_ = os.WriteFile(path, []byte("apps: [broken\n"), 0o600)
	later := future.Add(time.Minute)
	_ = os.Chtimes(path, later, later)
	if _, ok := live.Get().Apps.Find("lumo"); !ok {
		t.Fatal("last good config should be kept")
	}
	_ = os.Remove(path)
	if len(live.Get().Apps) != 0 {
		t.Fatal("removed file means empty config")
	}
}
