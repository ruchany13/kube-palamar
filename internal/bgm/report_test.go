package bgm

import (
	"strings"
	"testing"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/i18n"
)

const other = "00000000-0000-0000-0000-0000000000ff"

// testView is a finished reading; cost is per month of the last ones, oldest first, for each named item.
func testView(id, currency string, items ...*Item) View {
	v := View{Subscription: id, Currency: currency, Items: items}
	for i, f := range monthStarts(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)) {
		v.Months = append(v.Months, Month{Key: f.Format("2006-01"), State: "ok", Current: i == 6})
	}
	for _, it := range items {
		i := -1
		for x := range v.Kinds {
			if v.Kinds[x].Key == it.Kind {
				i = x
			}
		}
		if i < 0 {
			v.Kinds = append(v.Kinds, KindRow{Key: it.Kind, Label: kindByKey[it.Kind].label, Cost: make([]float64, 7)})
			i = len(v.Kinds) - 1
		}
		if it.Listed {
			v.Kinds[i].Count++
		} else {
			v.Kinds[i].Unlisted++
		}
		for m, c := range it.Cost {
			v.Kinds[i].Cost[m] += c
		}
	}
	return v
}

func testItem(kind, name string, listed bool, cost ...float64) *Item {
	return &Item{ID: "/x/" + kind + "/" + name, Name: name, Kind: kind, Listed: listed, Cost: cost, Details: []Detail{}}
}

func subName(id string) string {
	if id == other {
		return "two"
	}
	return "one"
}

func TestMerge(t *testing.T) {
	charge := func() *Item { return testItem(kindUnassigned, "offer", false, 1, 1, 1, 1, 1, 1, 1) }
	a := testView(sub, "EUR", testItem("redis", "r1", true, 10, 10, 10, 10, 10, 10, 10), charge())
	b := testView(other, "EUR", testItem("redis", "r2", true, 5, 5, 5, 5, 5, 5, 5), testItem("vnet", "v", true, 0, 0, 0, 0, 0, 0, 0), charge())
	a.Notes, b.Notes = []string{"cluster down", "only a"}, []string{"cluster down"}
	v := merge([]View{a, b}, subName)
	if r := row(v.Kinds, "redis"); r.Count != 2 || r.Cost[5] != 15 || len(v.Items) != 5 || v.Loading || v.Error != "" {
		t.Errorf("%+v", v)
	}
	if v.Subscriptions[0].Cost[5] != 11 || v.Subscriptions[1].Cost[5] != 6 || v.Subscriptions[1].Count != 2 || find(v.Items, "r2").Subscription != other {
		t.Errorf("%+v", v.Subscriptions)
	}
	if strings.Join(v.Notes, "|") != "cluster down|one: only a" {
		t.Errorf("%q", v.Notes)
	}

	// Costs nobody may read are named, and do not hide those of the other subscription.
	for i := range b.Months {
		b.Months[i].State, b.Months[i].Error = "error", "no access"
	}
	v = merge([]View{a, b}, subName)
	if v.Months[5].State != "ok" || !strings.Contains(v.Subscriptions[1].Problem, "no access") || row(v.Kinds, "vnet").Count != 1 {
		t.Errorf("%+v", v)
	}
	if v = merge([]View{b}, subName); v.Months[5].State != "error" || v.Months[5].Error != "no access" {
		t.Errorf("alone: %+v", v.Months)
	}
	// One missing month is missing in the sum.
	b.Months[5].State, b.Months[5].Error = "ok", ""
	if v = merge([]View{a, b}, subName); v.Months[5].State != "ok" || v.Months[4].State != "error" || v.Months[4].Error != "two: no access" {
		t.Errorf("%+v", v.Months)
	}
	// Two currencies are never added up.
	c := testView(other, "USD", testItem("redis", "r3", true, 5, 5, 5, 5, 5, 5, 5))
	v = merge([]View{a, c}, subName)
	if row(v.Kinds, "redis").Cost[5] != 10 || !strings.Contains(v.Subscriptions[1].Problem, "USD") || v.Currency != "EUR" {
		t.Errorf("%+v", v)
	}
	// A subscription that cannot be read is an error only when there is no other.
	c.Error = "gone"
	if v = merge([]View{a, c}, subName); v.Error != "" || v.Subscriptions[1].Problem == "" {
		t.Errorf("%+v", v)
	}
	if v = merge([]View{c}, subName); v.Error != "gone" {
		t.Errorf("%q", v.Error)
	}
}

func TestReport(t *testing.T) {
	idle := testItem(kindPVC, "data-0", true, 0, 0, 0, 0, 20, 20, 5)
	idle.detail("Size", "128 GiB")
	idle.detail("Disk state", "Unattached")
	idle.detail("Volume", "Released")
	order := testItem(kindReservation, "D4", true, 100, 100, 100, 100, 100, 100, 100)
	order.detail("Expires", "2027-01-31")
	order.detail("Renews", "no")
	order.detail("Used, 30 days", "61%")
	v := testView(sub, "USD", idle, order,
		testItem("redis", "cache", true, 1000, 1000, 1000, 1000, 1000, 1500, 1700),
		testItem(kindPostgres, "new", true, 0, 0, 0, 0, 0, 300, 100),
		testItem("vm", "old", false, 700, 700, 700, 700, 700, 0, 0),
		testItem(kindPVC, "pvc-1", false, 9, 9, 9, 9, 9, 0, 0), testItem(kindPVC, "pvc-2", false, 1, 1, 1, 1, 1, 0, 0))
	r := report(merge([]View{v}, subName), 6, subName, nil, []string{"usage missing"}, time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), nil)

	text := strings.Join(r.Highlights, "\n")
	for _, want := range []string{
		"Nov 2026 cost $1,920. That is $90 (5%) more than Oct 2026.",
		"The last 6 months cost $10,990 together, $1,832 a month on average. Nov 2026 was the most expensive ($1,920)",
		"Redis (59%), Virtual machine (32%) and Reservation (5%)",
		"The largest increase in Nov 2026 was Redis: $500 more than in Oct 2026.",
		"The largest decrease in Nov 2026 was Virtual machine: $700 less than in Oct 2026.",
		"$3,550 of the last 6 months went to resources that Azure does not list any more",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	got := []string{}
	for _, c := range r.Changes {
		got = append(got, c.Name+" "+c.State)
	}
	if strings.Join(got, "|") != "old gone|cache |new new|Deleted disks (2) gone" {
		t.Errorf("%q", got)
	}
	if len(r.PeriodChanges) == 0 || r.PeriodChanges[0].Name != "old" || r.PeriodChanges[0].Before != 700 {
		t.Errorf("%+v", r.PeriodChanges)
	}
	if len(r.Attention) != 3 || r.Attention[0].Rows[0].Detail != "128 GiB · claim deleted" || r.Attention[1].Rows[0].Detail != "ends 31 Jan 2027 · does not renew" || r.Attention[2].Rows[0].Detail != "61% used" {
		t.Errorf("%+v", r.Attention)
	}
	if len(r.Gaps) != 1 {
		t.Errorf("%q", r.Gaps)
	}

	// The same report in Turkish, on the page and in the file.
	r = report(merge([]View{v}, subName), 6, subName, nil, []string{"The usage of cache could not be read: Azure took too long."}, time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), i18n.Turkish("bgm"))
	text = strings.Join(append(r.Highlights, r.Gaps...), "\n")
	for _, want := range []string{
		"Kas 2026 maliyeti $1.920. Önceki aya (Eki 2026) göre $90 (%5) daha fazla.",
		"Redis (%59), Virtual machine (%32) ve Rezervasyon (%5)",
		"Kas 2026 ayında en çok azalan: Virtual machine. Eki 2026 ayına göre $700 daha az.",
		"cache kullanımı okunamadı: Azure çok geç yanıt verdi.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if got := r.Attention[0].Rows[0].Detail + "|" + r.Attention[1].Rows[0].Detail + "|" + r.Attention[2].Rows[0].Detail; got != "128 GiB · PVC silinmiş|bitiş: 31 Oca 2027 · yenilenmeyecek|kullanım: %61" {
		t.Error(got)
	}
	names := []string{}
	for _, s := range workbook(r, subName) {
		names = append(names, s.name)
		if s.name == "Özet" && (s.rows[s.header][0] != bold("Kaynak") || s.rows[s.header][10] != bold("Son 6 ay (USD)") || s.rows[len(s.rows)-1][0] != bold("Toplam")) {
			t.Errorf("%v", s.rows[s.header])
		}
	}
	if strings.Join(names, "|") != "Özet|Değişenler|Bakılması gerekenler|Kaynaklar" {
		t.Errorf("%q", names)
	}

	// Nothing is claimed about months that could not be read.
	v.Months[5].State, v.Months[5].Error = "error", "try later"
	r = report(merge([]View{v}, subName), 6, subName, nil, nil, time.Now(), nil)
	if len(r.Changes) != 0 || len(r.PeriodChanges) != 0 || !strings.Contains(r.Highlights[0], "could not be read") || len(r.Highlights) != 2 || len(r.Gaps) != 1 {
		t.Errorf("%q %q", r.Highlights, r.Gaps)
	}
}

func TestMoney(t *testing.T) {
	for want, v := range map[string]float64{"$0": 0, "$3.50": 3.5, "$10": 9.999, "$1,234,568": 1234567.8, "-$120": -120} {
		if got := money(v, "USD", nil); got != want {
			t.Errorf("%v: %s, want %s", v, got, want)
		}
	}
	if got := money(1500, "TRY", nil); got != "TRY 1,500" {
		t.Error(got)
	}
	if got := money(3.5, "EUR", i18n.Turkish("bgm")) + money(1500, "EUR", i18n.Turkish("bgm")); got != "€3,50€1.500" {
		t.Error(got)
	}
}
