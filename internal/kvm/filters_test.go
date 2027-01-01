package kvm

import (
	"fmt"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

func TestFoundFilters(t *testing.T) {
	for what, x := range map[string]struct{ names, want []string }{
		"nothing":               {nil, []string{}},
		"no common beginning":   {[]string{"a-b", "c-d", "BillingUrl", "x"}, []string{}},
		"one secret is noise":   {[]string{"mail-host", "mail-port", "db-url"}, []string{"mail-*"}},
		"the longest beginning": {[]string{"mail-smtp-host", "mail-smtp-port", "x"}, []string{"mail-smtp-*"}},
		"upper and lower case":  {[]string{"Mail-host", "mail-port", "x"}, []string{"Mail-*"}},
		"all the same":          {[]string{"shop-a", "shop-b"}, []string{}},
		"one app is most": {[]string{"shop-test--api--A", "shop-test--api--B", "shop-test--web--A", "shop-test--web--B", "x"},
			[]string{"shop-test--api--*", "shop-test--web--*"}},
		"dashes at the ends": {[]string{"-a-b", "-a-c", "a-", "a-"}, []string{}},
	} {
		eq(t, FoundFilters(x.names, len(x.names)), x.want, what)
	}
	var many []string
	for i := range 30 {
		for j := range i%5 + 2 {
			many = append(many, fmt.Sprintf("group%02d-%d", i, j))
		}
	}
	got := FoundFilters(many, len(many))
	if len(got) != maxFound {
		t.Fatalf("%v", got)
	}
	for i, j := 0, len(many)-1; i < j; i, j = i+1, j-1 {
		many[i], many[j] = many[j], many[i]
	}
	eq(t, FoundFilters(many, len(many)), got, "the order of the names does not matter")
}

func TestNamedAndHiddenButtons(t *testing.T) {
	names := []string{"mail-host", "mail-port", "db-url", "db-user", "shop-test--api--A", "shop-test--api--B", "platform--x--y"}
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
	eq(t, label(Presets(&c, nil, names)), []string{"Infra", "shop-test", "db", "mail", "Other names"}, "apps and environments")
	eq(t, label(Presets(&c, saved, names)), []string{"Addresses", "Shop", "Mail", "Other names"}, "apps and environments, saved")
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
