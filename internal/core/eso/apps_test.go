package eso

import "testing"

func TestAppsWithNamesOfTheirOwn(t *testing.T) {
	n := &Naming{Apps: map[string]string{"storefront": "{app}-{env}-{scope}-{key}", "blog": "{app}--{scope}--{key}", "crm": "{app}-{scope}-{key}",
		"crm-old": "{app}-{key}", "platform": "{app}--{scope}--{key}"}, Groups: EarlierGroups()}
	targets := []AppEnv{{"shop", "test", "kv-t"}, {"storefront", "test", "kv-t"}, {"blog", "test", "kv-t"}, {"crm", "test", "kv-t"}}
	if err := n.Check(targets); err != nil {
		t.Fatal(err)
	}
	c, _ := n.Resolve()
	for name, want := range map[string]parts{
		"shop-test--api--A--B":                    {"shop", "test", "api", "A--B"},
		"storefront-test-web-NEXT-PUBLIC-API-URL": {"storefront", "test", "web", "NEXT-PUBLIC-API-URL"},
		"blog--web--SITE-URL":                     {"blog", "test", "web", "SITE-URL"},
		"crm-api-DATABASE-URL":                    {"crm", "test", "api", "DATABASE-URL"},
		"crm-old-Key":                             {"crm-old", "", "", "Key"},         // the longer name first
		"platform--loki--bucket":                  {"platform", "", "loki", "bucket"}, // before the group of the same name
	} {
		p := c.In("kv-t", targets).Parse(name)
		if p.Kind != KindApp || (parts{p.App, p.Env, *p.Scope, *p.Path}) != want {
			t.Errorf("%s: %+v", name, p)
			continue
		}
		if got, err := c.AppSecret(want.app, want.env, want.scope, want.key); err != nil || got != name {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	for _, name := range []string{"mail-smtp-host", "blog-test--api--A", "crm"} {
		if p := c.Parse(name); p.Kind != KindOther {
			t.Errorf("%s: %+v", name, p)
		}
	}
	// A name that another app would read is not built.
	if got, err := c.AppSecret("crm", "test", "old", "Key"); err == nil {
		t.Errorf("crm-old: %q", got)
	}
	for _, bad := range []map[string]string{{"Shop": "{app}--{key}"}, {"shop": "{app}{key}"}, {"shop": "{env}--{key}"}} {
		if _, err := (&Naming{Apps: bad}).Resolve(); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if n.Clone().Apps["crm"] == "" || (&Naming{Apps: n.Apps}).IsZero() {
		t.Error("Clone or IsZero")
	}
}

func TestGuessingAnAppsNames(t *testing.T) {
	names := []string{"crm-web-URL", "crm-web-THEME", "crm-api-DATABASE-URL", "crm-api-PORT", "solo-DB-URL", "solo-API-TOKEN", "solo-PORT"}
	for name, want := range map[[2]string]string{
		{"crm-api-DATABASE-URL", "crm"}:        "{app}-{scope}-{key}",
		{"solo-DB-URL", "solo"}:                "{app}-{key}",
		{"my-shop-test-web-Key", "my-shop"}:    "{app}-{env}-{key}", // one name does not show a service
		{"test-crm--api--Key", "crm"}:          "{env}-{app}--{scope}--{key}",
		{"platform--loki--bucket", "platform"}: "{app}--{scope}--{key}",
	} {
		ps, ok := GuessApp(name[0], name[1], nil, names)
		got, err := FromExample(ps, true)
		if !ok || err != nil || got != want {
			t.Errorf("%v: %q %v %+v", name, got, err, ps)
		}
	}
	if _, ok := GuessApp("crm", "crm", nil, names); ok {
		t.Error("no key")
	}
}
