package kvm

import (
	"fmt"
	"slices"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// many is n names that start with each of the beginnings.
func many(n int, beginnings ...string) (out []string) {
	for _, b := range beginnings {
		for i := range n {
			out = append(out, fmt.Sprintf("%s%02d", b, i))
		}
	}
	return out
}

func join(lists ...[]string) []string { return slices.Concat(lists...) }

func TestFoundFilters(t *testing.T) {
	for what, x := range map[string]struct{ names, want []string }{
		"nothing":               {nil, []string{}},
		"no common beginning":   {[]string{"a-b", "c-d", "BillingUrl", "x"}, []string{}},
		"four are too few":      {join(many(5, "mail-"), many(4, "db-")), []string{"mail-*"}},
		"the longest beginning": {join(many(5, "mail-smtp-"), []string{"x"}), []string{"mail-smtp-*"}},
		"upper and lower case":  {join(many(3, "Mail-"), many(3, "mail-"), []string{"x"}), []string{"Mail-*"}},
		"all the same":          {many(9, "shop-"), []string{}},
		"one app is most":       {join(many(5, "shop-test--api--", "shop-test--web--"), []string{"x"}), []string{"shop-test--api--*", "shop-test--web--*"}},
		"dashes at the ends":    {[]string{"-a-b", "-a-c", "-a-d", "-a-e", "-a-f", "a-", "a-", "a-", "a-", "a-"}, []string{}},
	} {
		eq(t, FoundFilters(x.names, len(x.names)), x.want, what)
	}
}

// Vaults as large as real ones: a few buttons that mean something.
func TestFoundFiltersOfLargeVaults(t *testing.T) {
	var services []string
	for _, s := range []string{"api", "auth", "billing-api", "catalog", "common", "notify", "orders", "reports", "search", "worker"} {
		services = append(services, "shop-test--"+s+"--")
	}
	var teams []string
	for i := range 25 {
		teams = append(teams, fmt.Sprintf("team%02d-", i))
	}
	for what, x := range map[string]struct{ names, want []string }{
		"150, one app of ten services and infra": {join(many(12, services...), many(15, "platform--otel--", "platform--grafana--")), []string{"platform--*", "shop-test--*"}},
		"400, three environments": {join(many(120, "shop-test--", "shop-stage--", "blog-test--"), many(30, "platform--"), many(10, "tmp-")),
			[]string{"blog-test--*", "platform--*", "shop-stage--*", "shop-test--*"}},
		"300, 14 are below one in twenty": {join(many(14, "small-"), many(15, "enough-"), many(271, "x")), []string{"enough-*"}},
		"300, many small teams":           {many(12, teams...), []string{}},
		"200, a common beginning of all":  {many(50, "kv-shop-", "kv-crm-", "kv-ops-", "kv-blog-"), []string{"kv-blog-*", "kv-crm-*", "kv-ops-*", "kv-shop-*"}},
		"180 without dashes":              {many(180, "Setting"), []string{}},
	} {
		got := FoundFilters(x.names, len(x.names))
		eq(t, got, x.want, what)
		slices.Reverse(x.names)
		eq(t, FoundFilters(x.names, len(x.names)), got, what+", in another order")
	}
	if got := FoundFilters(many(10, teams[:12]...), 120); len(got) != maxFound {
		t.Errorf("%v", got)
	}
}

func TestNamedAndHiddenButtons(t *testing.T) {
	names := join(many(5, "mail-", "db-", "shop-test--api--"), []string{"platform--x--y", "my-url"})
	label := func(ps []Preset) (out []string) {
		for _, p := range ps {
			out = append(out, p.Label)
		}
		return out
	}
	eq(t, label(Presets(nil, nil, names)), []string{"db", "mail", "shop-test--api"}, "found")
	saved := []shared.Filter{{Match: "mail-", Label: "Mail"}, {Match: "DB-*", Hidden: true}, {Match: "*url*", Label: "Addresses"}, {Match: "none*"},
		{Match: "shop-test--*", Label: "Shop"}, {Match: "platform--", Hidden: true}}
	eq(t, label(Presets(nil, saved, names)), []string{"Addresses", "Shop", "Mail", "shop-test--api"}, "saved")
	c := conv(t, earlier)
	eq(t, label(Presets(&c, nil, names)), []string{"Infra", "shop-test", "db", "mail", "Not in a filter"}, "apps and environments")
	eq(t, label(Presets(&c, saved, names)), []string{"Addresses", "Shop", "Mail", "Not in a filter"}, "apps and environments, saved")
}

// Every secret is behind a button, and behind the last one only when no other has it.
func TestNotInAFilter(t *testing.T) {
	c := conv(t, eso.Naming{})
	names := join(many(6, "platform--otel--"), many(2, "shop-test--api--"), []string{"shop-test--odd", "tls-cert", "MyUrl"})
	left := func(saved ...shared.Filter) []string {
		ps := Presets(&c, saved, names)
		seen := map[string]bool{}
		for i, p := range ps {
			if p.Kind == eso.KindOther {
				if i != len(ps)-1 {
					t.Errorf("not the last button: %+v", ps)
				}
				for _, n := range p.Names {
					if seen[n] {
						t.Errorf("%s is behind another button too", n)
					}
				}
				return p.Names
			}
			for _, n := range p.Names {
				seen[n] = true
			}
		}
		return nil
	}
	eq(t, left(), []string{"tls-cert", "MyUrl"}, "found buttons")
	eq(t, left(shared.Filter{Match: "*url*"}), []string{"tls-cert"}, "a filter of the user")
	eq(t, left(shared.Filter{Match: "*url*"}, shared.Filter{Match: "tls-"}), []string(nil), "nothing is left")
	eq(t, left(shared.Filter{Match: "platform--otel--", Hidden: true}), join(many(6, "platform--otel--"), []string{"tls-cert", "MyUrl"}), "a hidden button")
	eq(t, left(shared.Filter{Match: "shop-test--*", Hidden: true}), join(many(2, "shop-test--api--"), []string{"shop-test--odd", "tls-cert", "MyUrl"}), "a hidden app")
	for _, p := range Presets(nil, nil, names) {
		if p.Kind == eso.KindOther {
			t.Error("the plain list shows everything, so it has no such button")
		}
	}
}

func TestFilterButtonsAreSaved(t *testing.T) {
	c, src := files(t, "products: {}\n", newFake(), nil)
	put := func(body map[string]any) {
		t.Helper()
		if r := c.req("PUT", "/api/filters", body, hd); r.code != 200 {
			t.Fatalf("%d %s", r.code, r.body)
		}
	}
	put(map[string]any{"filter": shared.Filter{Match: "mail-*", Label: "Mail"}})
	put(map[string]any{"filter": shared.Filter{Match: "db-*"}})
	put(map[string]any{"filter": shared.Filter{Match: "Mail-*", Hidden: true}})
	eq(t, src.Get().Filters, []shared.Filter{{Match: "Mail-*", Hidden: true}, {Match: "db-*"}}, "one entry for a pattern")
	put(map[string]any{"show": false})
	eq(t, src.Get().FiltersOn(), false, "off")
	eq(t, len(src.Get().Filters), 2, "the filters are kept")
	put(map[string]any{"show": true})
	put(map[string]any{"remove": "db-*"})
	put(map[string]any{"remove": "mail-*"})
	eq(t, len(src.Get().Filters), 0, "removed")
	if r := c.req("PUT", "/api/filters", map[string]any{"filter": shared.Filter{Match: "a b"}}, hd); r.code != 422 {
		t.Errorf("%d", r.code)
	}
}
