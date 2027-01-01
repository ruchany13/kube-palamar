package eso

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func parse(t *testing.T, doc string) *Naming {
	t.Helper()
	var f struct {
		Naming *Naming `yaml:"naming,omitempty"`
	}
	if err := yaml.Unmarshal([]byte(doc), &f); err != nil {
		t.Fatal(err)
	}
	return f.Naming
}

func resolve(t *testing.T, doc string) Convention {
	t.Helper()
	c, err := parse(t, doc).Resolve()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

var (
	beforeApp      = regexp.MustCompile(`^([a-z0-9]+)-([a-z0-9]+)--([a-z0-9]+(?:-[a-z0-9]+)*)--(.+)$`)
	beforePlatform = regexp.MustCompile(`^platform--([A-Za-z0-9]+(?:-[A-Za-z0-9]+)*)--(.+)$`)
)

// before is Parse as it was when the convention was fixed in the code.
func before(name string) Name {
	if m := beforeApp.FindStringSubmatch(name); m != nil && !strings.HasPrefix(name, "platform--") {
		return Name{Kind: "app", Prefix: sp(m[1] + "-" + m[2]), App: m[1], Env: m[2], Scope: sp(m[3]), Path: sp(m[4]),
			DotnetKey: sp(strings.ReplaceAll(m[4], "--", "__"))}
	}
	if m := beforePlatform.FindStringSubmatch(name); m != nil {
		return Name{Kind: "platform", Prefix: sp("platform"), Scope: sp(m[1]), Path: sp(m[2])}
	}
	return Name{Kind: "other"}
}

// earlier is what a file from before the naming settings means (shared.EarlierNaming).
func earlier(t *testing.T) Convention {
	t.Helper()
	c, err := (&Naming{Groups: EarlierGroups()}).Resolve()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// An app may be called platform: no prefix is special unless the settings say so.
func TestNoPrefixIsSpecialByDefault(t *testing.T) {
	if n := Default().Parse("platform--x--y"); n.Kind != KindOther || len(Default().Groups) != 0 {
		t.Errorf("%+v", n)
	}
	for tmpl, name := range map[string]string{"": "platform-test--api--Key", "{app}--{env}--{scope}--{key}": "platform--test--api--Key"} {
		c, err := (&Naming{Template: tmpl}).Resolve()
		if err != nil {
			t.Fatal(err)
		}
		if got, err := c.AppSecret("platform", "test", "api", "Key"); err != nil || got != name {
			t.Errorf("%q %v", got, err)
		}
	}
}

func TestEarlierFilesReadNamesAsBefore(t *testing.T) {
	// Every name of up to six of these pieces, good and bad ones, and longer ones below.
	names := []string{""}
	var all []string
	for range 6 {
		var next []string
		for _, n := range names {
			for _, p := range []string{"platform", "common", "a1", "B", "-", "--"} {
				next = append(next, n+p)
			}
		}
		all, names = append(all, next...), next
	}
	all = append(all, "shop-test--api---x", "shop-test--api--x-", "platform-test--api--Key", "shop-test--billing-api--A--B--C", "platform--otel--A--B--C", "platform---x--y", "shop_test--api--Key", "shop-test--api--A.B")
	for doc, n := range map[string]*Naming{"no section": nil, "empty section": parse(t, "naming: {}"), "empty value": parse(t, "naming:"),
		"defaults written out": parse(t, `naming:
  template: "{app}-{env}--{scope}--{key}"
  shared_scope: common
  groups: []`)} {
		c, err := n.Resolve()
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(c, Default()) || !c.DefaultLayout("shop") {
			t.Fatalf("%s: %+v", doc, c)
		}
	}
	c := earlier(t)
	for _, name := range all {
		if got, want := c.Parse(name), before(name); !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: got %+v, want %+v", name, got, want)
		}
	}
	if c.Groups[0] != (Group{"platform", "Infra"}) {
		t.Fatalf("groups: %+v", c.Groups)
	}
}

func TestSharedScopeAndGroups(t *testing.T) {
	c := resolve(t, `naming:
  shared_scope: shared
  groups: [{prefix: infra, label: Infrastructure}, {prefix: data-team-x}]`)
	if c.SharedScope != "shared" {
		t.Errorf("shared scope: %s", c.SharedScope)
	}
	if n := c.Parse("data-team-x--Kafka--admin"); n.Kind != KindGroup || *n.Prefix != "data-team-x" || *n.Scope != "Kafka" || *n.Path != "admin" {
		t.Errorf("group: %+v", n)
	}
	if n := c.Parse("platform--otel--Key"); n.Kind != KindOther {
		t.Errorf("platform is no group here: %+v", n)
	}
	if c.Groups[1].Label != "data-team-x" {
		t.Errorf("a group without a label is called after its prefix: %+v", c.Groups)
	}
	if got, err := c.GroupSecret("infra", "grafana", "Admin:Password"); err != nil || got != "infra--grafana--Admin--Password" {
		t.Errorf("GroupSecret: %q %v", got, err)
	}
	for _, bad := range [][3]string{{"platform", "a", "k"}, {"infra", "a--b", "k"}, {"infra", "a", ""}, {"infra", "", "k"}} {
		if got, err := c.GroupSecret(bad[0], bad[1], bad[2]); err == nil || got != "" {
			t.Errorf("GroupSecret(%v) = %q", bad, got)
		}
	}
	if c := resolve(t, "naming: {groups: []}"); len(c.Groups) != 0 || c.Parse("platform--a--b").Kind != KindOther {
		t.Errorf("no groups: %+v", c)
	}
}

func TestOtherLayouts(t *testing.T) {
	type want struct{ name, label string }
	for doc, cases := range map[string]map[parts]want{
		`{template: "{env}-{app}--{scope}--{key}"}`: {
			{"shop", "prod", "common", "A--B"}:       {"prod-shop--common--A--B", "prod-shop"},
			{"shop", "test", "billing-api", "a-b-c"}: {"test-shop--billing-api--a-b-c", "test-shop"}},
		`{template: "{app}--{env}--{scope}--{key}"}`: { // nothing but -- next to them: dashes are fine
			{"my-shop", "pre-prod", "billing-api", "A--B"}: {"my-shop--pre-prod--billing-api--A--B", "my-shop--pre-prod"}},
		`{template: "kv-{scope}-{env}--{key}--{app}-end"}`: {
			{"shop", "test", "billing-api", "A--B"}: {"kv-billing-api-test--A--B--shop-end", "shop/test"}},
		`{template: "{app}-{env}-{scope}-{key}"}`: {
			{"shop", "test", "api", "a-b"}: {"shop-test-api-a-b", "shop-test"}},
		`{template: "{app}-{env}-{scope}--{key}", regex: "(?P<app>shop|web)-(?P<env>test|prod)-(?P<scope>.+?)--(?P<key>.+)"}`: {
			{"shop", "prod", "billing-api", "A--B"}: {"shop-prod-billing-api--A--B", "shop-prod"}},
		`{template: "{env}-{app}--{scope}--{key}", regex: "(?P<env>[A-Z]+)-(?P<app>[A-Z]+(?:-[A-Z]+)*)--(?P<scope>[^-]+)--(?P<key>.+)"}`: {
			{"MY-SHOP", "PROD", "Common", "A--B"}: {"PROD-MY-SHOP--Common--A--B", "PROD-MY-SHOP"}},
	} {
		c := resolve(t, "naming: "+doc)
		for p, w := range cases {
			got, err := c.AppSecret(p.app, p.env, p.scope, p.key)
			if err != nil || got != w.name {
				t.Errorf("%s: %+v: %q %v", doc, p, got, err)
				continue
			}
			n := c.Parse(got)
			if (parts{n.App, n.Env, *n.Scope, *n.Path}) != p || *n.Prefix != w.label {
				t.Errorf("%s: %s reads back as %+v", doc, got, n)
			}
		}
	}
	// Where a dash would be ambiguous the part has none.
	c := resolve(t, `naming: {template: "{app}-{env}-{scope}-{key}"}`)
	for _, p := range []parts{{"my-shop", "test", "api", "k"}, {"shop", "pre-prod", "api", "k"}, {"shop", "test", "billing-api", "k"}} {
		if got, err := c.AppSecret(p.app, p.env, p.scope, p.key); err == nil {
			t.Errorf("%+v: %s", p, got)
		}
	}
}

func TestANameThatReadsBackDifferentlyIsRefused(t *testing.T) {
	// The lazy env takes only the first letter.
	c := resolve(t, `naming: {template: "{env}-{app}--{scope}--{key}", regex: "(?P<env>[a-z])[a-z]*-(?P<app>[a-z]+)--(?P<scope>[a-z]+)--(?P<key>.+)"}`)
	if got, err := c.AppSecret("shop", "test", "api", "Key"); err == nil || got != "" || !strings.Contains(err.Error(), "env t,") {
		t.Errorf("%q %v", got, err)
	}
	// The regex does not know this environment.
	c = resolve(t, `naming: {regex: "(?P<app>[a-z]+)-(?P<env>test|prod)--(?P<scope>[a-z]+)--(?P<key>.+)"}`)
	if got, err := c.AppSecret("shop", "stage", "api", "Key"); err == nil || got != "" {
		t.Errorf("%q %v", got, err)
	}
	// An app called like a group.
	n := parse(t, `naming: {template: "{app}--{env}--{scope}--{key}", groups: [{prefix: platform}]}`)
	c, _ = n.Resolve()
	if got, err := c.AppSecret("platform", "test", "api", "Key"); err == nil || !strings.Contains(err.Error(), "group platform") {
		t.Errorf("%q %v", got, err)
	}
	if err := n.Check([]AppEnv{{App: "shop", Env: "test"}}); err != nil {
		t.Error(err)
	}
	if err := n.Check([]AppEnv{{App: "shop", Env: "test"}, {App: "platform", Env: "test"}}); err == nil {
		t.Error("Check must find the app that is called like a group")
	}
	// Too long only with the real names.
	n = parse(t, `naming: {template: "`+strings.Repeat("x", 90)+`-{app}-{env}--{scope}--{key}"}`)
	if err := n.Check([]AppEnv{{App: "shop", Env: "test"}}); err == nil || !strings.Contains(err.Error(), "127") {
		t.Errorf("long: %v", err)
	}
}

func TestNamingIsChecked(t *testing.T) {
	for doc, want := range map[string]string{
		`{shared_scope: "a--b"}`:                       "shared_scope",
		`{shared_scope: Common}`:                       "shared_scope",
		`{groups: [{label: X}]}`:                       "needs a prefix",
		`{groups: [{prefix: Infra_x}]}`:                "lowercase letters",
		`{groups: [{prefix: "a--b"}]}`:                 "lowercase letters",
		`{groups: [{prefix: infra}, {prefix: infra}]}`: "listed twice",
		`{groups: [{prefix: shop-test}]}`:              "could not be told apart",
		`{template: "{env}-{app}--{scope}--{key}", groups: [{prefix: test-shop}]}`: "could not be told apart",
		`{groups: [{prefix: infra, label: "a\nb"}]}`:                               "one line",
		`{template: "{env}--{scope}--{key}"}`:                                      "no {app}",
		`{template: "{app}-{env}--{scope}--{key}--{app}"}`:                         "twice",
		`{template: "{app}-{env}--{service}--{key}"}`:                              "{service} is not a placeholder",
		`{template: "{app}{env}--{scope}--{key}"}`:                                 "separated",
		`{template: "{app}-{env}--{scope}--{key}x"}`:                               "start with a dash",
		`{template: "{app}-_-{env}--{scope}--{key}"}`:                              "letters, digits and '-'",
		`{template: "{app}-{env}--{scope}--{key"}`:                                 "no {key}",
		`{template: "{key}-{app}-{scope}-x-{env}", regex: "("}`:                    "regex",
		`{regex: "(?P<app>a)"}`:                                                    "look at env",
		`{regex: "(?P<app>a)(?!b)"}`:                                               "regex",
	} {
		_, err := parse(t, "naming: "+doc).Resolve()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", doc, err, want)
		}
	}
	for _, doc := range []string{`{groups: [{prefix: my-team-infra}]}`, `{template: "{app}--{env}--{scope}--{key}"}`, `{template: "{app}-{env}-{scope}-{key}", groups: [{prefix: a-b}]}`} {
		if _, err := parse(t, "naming: "+doc).Resolve(); err != nil {
			t.Errorf("%s: %v", doc, err)
		}
	}
}

func TestNamingIsWrittenBack(t *testing.T) {
	type file struct {
		Naming *Naming `yaml:"naming,omitempty"`
	}
	for _, doc := range []string{"naming:\n    groups: []\n", "naming:\n    regex: x\n    groups: []\n",
		"naming:\n    template: t\n    groups:\n        - prefix: infra\n"} {
		out, err := yaml.Marshal(file{parse(t, doc)})
		if err != nil || string(out) != doc {
			t.Errorf("got %q %v, want %q", out, err, doc)
		}
	}
	for _, n := range []*Naming{nil, {}} {
		if out, err := yaml.Marshal(file{n}); err != nil || string(out) != "{}\n" {
			t.Errorf("%+v: %q %v", n, out, err)
		}
	}
	n := parse(t, "naming: {groups: [{prefix: infra}]}")
	c := n.Clone()
	c.Groups[0].Prefix = "x"
	if n.Groups[0].Prefix != "infra" || (*Naming)(nil).Clone() != nil || (&Naming{Groups: []Group{}}).Clone().Groups == nil {
		t.Error("Clone")
	}
}
