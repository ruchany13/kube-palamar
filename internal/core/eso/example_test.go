package eso

import (
	"strings"
	"testing"
)

func TestTemplatesFromExamples(t *testing.T) {
	for name, want := range map[string]string{
		"shop-test--api--Key":               "{app}-{env}--{scope}--{key}",
		"shop-test--billing-api--Db--Pwd-2": "{app}-{env}--{scope}--{key}",
		"test-shop--api--Key":               "{env}-{app}--{scope}--{key}",
		"shop-test-DbPassword":              "{app}-{env}-{key}",
		"test-shop-Db-Password":             "{env}-{app}-{key}",
		"shop--api--Key":                    "{app}--{scope}--{key}",
		"my-shop--api--Key":                 "{app}--{scope}--{key}",
		"shop--Key":                         "{app}--{key}",
		"shop-test--Key":                    "{app}-{env}--{key}",
		"shop--test--api--Key":              "{app}--{env}--{scope}--{key}",
		"shop--live2--api--Key":             "{app}--{env}--{scope}--{key}",
	} {
		ps, ok := Guess(name, []string{"live2"})
		got, err := FromExample(ps, false)
		if !ok || err != nil || got != want {
			t.Errorf("%s: %q %v, want %s", name, got, err, want)
			continue
		}
		// The layout reads the example as it was explained, and builds it again.
		c, err := (&Naming{Template: got}).Resolve()
		if err != nil {
			t.Fatal(err)
		}
		n := c.Parse(name)
		if n.Kind != KindApp || n.App != Value(ps, "app") || n.Env != Value(ps, "env") || *n.Scope != Value(ps, "scope") || *n.Path != Value(ps, "key") {
			t.Errorf("%s: %+v", name, n)
		}
		if again, err := c.AppSecret(n.App, "test", *n.Scope, *n.Path); err != nil || (n.Env == "test" && again != name) {
			t.Errorf("%s: %q %v", name, again, err)
		}
	}
	for _, name := range []string{"", "BillingUrl", "mail-host", "mail-smtp-host", "-shop-test--a--b", "test-prod-x"} {
		if ps, ok := Guess(name, nil); ok {
			t.Errorf("%s: %+v", name, ps)
		}
	}
}

func TestExamplesThatAreNotClear(t *testing.T) {
	explain := func(name, roles string) []Piece {
		ps := Pieces(name)
		for i, r := range strings.Fields(roles) {
			if r != "-" {
				ps[i].Role = r
			}
		}
		return ps
	}
	for _, x := range []struct{ name, roles, want string }{
		{"shop-test--Key", "app - key", `Choose what "test" is`},
		{"shop-test--Key", "join env key", `Choose what "shop" is`},
		{"shop-test--Key", "app app key", "Two parts"},
		{"shop-test--Key", "app env scope", "which is the key"},
		{"shop-DbPassword", "app key", "every name with a dash"},
		{"my-shop-test--api--Key", "app join env scope key", `"my-shop" has a dash`},
		{"Shop-test--api--Key", "app env scope key", "capital letters"},
		{"shop-test--a--b", "app env key scope", ""},
		{"shop-key-test-api", "app key env scope", ""},
	} {
		tmpl, err := FromExample(explain(x.name, x.roles), false)
		if x.want == "" != (err == nil) || err != nil && !strings.Contains(err.Error(), x.want) {
			t.Errorf("%s (%s): %q %v, want %q", x.name, x.roles, tmpl, err, x.want)
		}
	}
}

func TestLayoutsWithoutEnvOrService(t *testing.T) {
	two := []AppEnv{{"shop", "test", "kv-a"}, {"shop", "prod", "kv-b"}, {"blog", "test", "kv-a"}}
	n := &Naming{Template: "{app}--{key}"}
	if err := n.Check(two); err != nil {
		t.Fatal(err)
	}
	c, _ := n.Resolve()
	if p := c.In("kv-b", two).Parse("shop--A--B"); p.App != "shop" || p.Env != "prod" || *p.Scope != "" || *p.Path != "A--B" || *p.Prefix != "shop" {
		t.Errorf("%+v", p)
	}
	if p := c.In("kv-c", two).Parse("shop--A"); p.Env != "" {
		t.Errorf("nobody said which environment uses it: %+v", p)
	}
	if err := n.Check(append(two, AppEnv{"shop", "stage", "kv-a"})); err == nil || !strings.Contains(err.Error(), "cannot share the vault kv-a") {
		t.Errorf("%v", err)
	}
	if err := (&Naming{}).Check(append(two, AppEnv{"shop", "stage", "kv-a"})); err != nil {
		t.Errorf("names that say the environment may share a vault: %v", err)
	}
	// Single dashes: only what the settings know is an app.
	c, _ = (&Naming{Template: "{app}-{env}-{key}"}).Resolve()
	v := c.In("kv-a", two)
	if v.Parse("shop-test-DbPassword").Kind != KindApp || v.Parse("mail-smtp-host").Kind != KindOther || v.Parse("shop-logo-big").Kind != KindOther {
		t.Error("loose")
	}
}
