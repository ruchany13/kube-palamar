package shared

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestFilters(t *testing.T) {
	for _, x := range []struct {
		match, name string
		want        bool
	}{
		{"abc-def*", "abc-def", true}, {"abc-def*", "ABC-def-x", true}, {"abc-def*", "x-abc-def", false},
		{"abc", "abc", true}, {"abc", "abcd", true}, {"abc", "xabc", false}, {"*--Key", "a--b--Key", true}, {"a*c*", "abcd", true}, {"*mail*", "x-mail-y", true},
	} {
		if got := regexp.MustCompile("(?i)" + Filter{Match: x.match}.Regex()).MatchString(x.name); got != x.want {
			t.Errorf("%s on %s: %v", x.match, x.name, got)
		}
	}
	if err := ValidateFilters([]Filter{{Match: "a*", Label: "Ödeme"}, {Match: "*a*"}, {Match: "b"}}); err != nil {
		t.Error(err)
	}
	for _, bad := range [][]Filter{{{}}, {{Match: "*"}}, {{Match: "**"}}, {{Match: "a b"}}, {{Match: "a.*"}}, {{Match: "^a"}}, {{Match: "a*"}, {Match: "A"}},
		{{Match: "a", Label: "x\ny"}}, {{Match: "a", Label: strings.Repeat("x", 41)}}, make([]Filter, 51)} {
		if err := ValidateFilters(bad); err == nil {
			t.Errorf("accepted: %+v", bad)
		}
	}
}

// Only kvm's page edits these; every other way of saving keeps them.
func TestFeaturesSurviveEverySave(t *testing.T) {
	want := Features{UseNaming: Bool(false), ExternalSecrets: Bool(false), Filters: []Filter{{Match: "mail-*", Label: "Mail"}}}
	body := "products: {shop: {environments: {test: {vault: kv-shop-test-01}}}}\nkeyvault:\n  use_naming: false\n  external_secrets: false\n  filters: [{match: \"mail-*\", label: Mail}]\n"
	for what, edit := range map[string]func(c *Config) error{
		"palamar":          func(c *Config) error { return nil },
		"an older page":    func(c *Config) error { c.Keyvault = Keyvault{}; return nil },
		"pgp":              func(c *Config) error { return c.ApplyPGP(c.PGPView()) },
		"kvm":              func(c *Config) error { c.ApplyKVM(c.KVM()); return nil },
		"kvm without them": func(c *Config) error { v := c.KVM(); v.Features = Features{}; c.ApplyKVM(v); return nil },
	} {
		s, c := load(t, body)
		if !reflect.DeepEqual(c.Keyvault.Features, want) {
			t.Fatalf("read: %+v", c.Keyvault)
		}
		_, sha, _ := s.Raw()
		if err := s.Update(sha, edit); err != nil {
			t.Fatal(err)
		}
		if c, _ = s.Get(); !reflect.DeepEqual(c.Keyvault.Features, want) {
			t.Errorf("%s: %+v", what, c.Keyvault)
		}
	}
	s, c := load(t, sample)
	_, sha, _ := s.Raw()
	if err := s.Save(Clone(c), sha); err != nil {
		t.Fatal(err)
	}
	if raw, _, _ := s.Raw(); strings.Contains(string(raw), "use_naming") || !c.Keyvault.NamingOn() {
		t.Error("an old file must stay as it is, with the layout on")
	}
}
