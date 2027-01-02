package bgm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/i18n"
)

// world is a small Azure for the rules: November 2026 is the last finished month, with 720 hours.
type world struct {
	items   []*Item
	covered []Covered // in every month
	usage   map[string]Usage
	prices  map[PriceQuery]Price
	skip    []string
	change  func(*View)
	partial bool // not all subscriptions are shown
	lang    *i18n.Lang
}

var (
	adviceNow = time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	longAgo   = adviceNow.AddDate(0, 0, -usageDays)
)

const novHours = 720.0

func newWorld() *world {
	w := &world{usage: map[string]Usage{}, prices: map[PriceQuery]Price{}}
	for size, hour := range map[string]float64{"Standard_D4as_v5": 0.2, "Standard_D2as_v5": 0.1, "Standard_D4as_v6": 0.25, "Standard_D2as_v6": 0.125,
		"Standard_E4as_v6": 0.3, "Standard_E2as_v6": 0.15} {
		w.prices[PriceQuery{"USD", serviceVM, "westeurope", size}] = Price{Location: "EU West", Hour: hour, Year1: hour * 5000, Year3: hour * 10000}
	}
	w.prices[PriceQuery{"USD", servicePostgres, "westeurope", "Ddsv5"}] = Price{Location: "EU West", Hour: 0.1, Year1: 500, Year3: 1000, Storage: 0.1}
	return w
}

func flat(v float64) []float64 { return []float64{v, v, v, v, v, v, v / 10} }

func stat(average, peak float64) Stat { return Stat{Average: &average, Peak: &peak, Since: longAgo} }

// add puts a pool into a cluster of its own. full is how many of its nodes the bill has at the full price; the
// others are covered.
func (w *world) add(pool Pool, full, cpu, memory float64) *Item {
	it := testItem(kindAKS, "aks-"+pool.Name, true, flat(0)...)
	it.Location, pool.Listed = "westeurope", true
	size, _ := parseSize(pool.VM)
	price := w.prices[PriceQuery{"USD", serviceVM, "westeurope", pool.VM}].Hour
	set := &Part{Name: "vmss", Label: "VM scale set", Pool: pool.Name, Listed: true, id: "/x/vmss/" + pool.Name, res: Resource{Type: typeScaleSet}, Cost: make([]float64, 7)}
	for m, hours := range []float64{720, 744, 744, 720, 744, 720, 48} {
		set.Cost[m] = full * price * hours
		it.Cost[m] = set.Cost[m]
	}
	it.Parts, it.Pools = []*Part{set}, []Pool{pool}
	if c := float64(pool.Nodes) - full; c > 0 {
		w.covered = append(w.covered, Covered{ID: set.id, Meter: size.meter(), Quantity: c * novHours})
	}
	daily := make([]float64, usageDays)
	for d := range daily {
		daily[d] = float64(pool.Nodes)
	}
	n := float64(pool.Nodes)
	w.usage[it.ID] = Usage{Days: usageDays, Pools: map[string]PoolUsage{pool.Name: {Nodes: Stat{Average: &n, Peak: &n}, Daily: daily, CPU: stat(cpu/2, cpu), Memory: stat(memory/2, memory), Since: longAgo}}}
	w.items = append(w.items, it)
	return it
}

func (w *world) server(name, sku, ha string, storage int, cost, cpu, memory, disk float64) *Item {
	it := testItem(kindPostgres, name, true, flat(cost)...)
	it.Location, it.Type, it.res.StorageGB = "westeurope", typePostgres, storage
	it.detail("SKU", sku)
	it.detail("High availability", ha)
	it.detail("State", "Ready")
	w.usage[it.ID] = Usage{Days: usageDays, Metrics: []Metric{{"CPU", "%", stat(cpu/2, cpu)}, {"Memory", "%", stat(memory/2, memory)}, {"Storage", "%", stat(disk, disk)}}}
	w.items = append(w.items, it)
	return it
}

// order is a reservation, paid every month.
func (w *world) order(name, meter, product string, n float64) *Item {
	it := testItem(kindReservation, product, true, flat(100)...)
	it.ID, it.Location = order+name, "EU West"
	it.detail("Applies to", "Shared")
	w.covered = append(w.covered, Covered{ID: it.ID, Meter: meter, Quantity: n, Cost: 100})
	w.items = append(w.items, it)
	return it
}

func (w *world) advise() Advice {
	v := merge([]View{testView(sub, "USD", w.items...)}, subName)
	if len(w.covered) > 0 {
		v.covered = make([][]Covered, 7)
		for m := range v.covered {
			v.covered[m] = w.covered
		}
	}
	if w.change != nil {
		w.change(&v)
	}
	return advise(adviceInput{view: v, usage: w.usage, prices: w.prices, everything: !w.partial, skip: w.skip, name: subName, now: adviceNow, lang: w.lang})
}

func rulesOf(a Advice, rule string) []Recommendation {
	out := []Recommendation{}
	for _, r := range a.Items {
		if r.Rule == rule {
			out = append(out, r)
		}
	}
	return out
}

func the(t *testing.T, a Advice, rule string) Recommendation {
	t.Helper()
	list := rulesOf(a, rule)
	if len(list) != 1 {
		t.Fatalf("%d of %s: %+v", len(list), rule, a)
	}
	return list[0]
}

func none(t *testing.T, a Advice, rule string) {
	t.Helper()
	if list := rulesOf(a, rule); len(list) > 0 {
		t.Errorf("unexpected: %+v", list)
	}
}

func has(t *testing.T, list []string, text string) {
	t.Helper()
	if !strings.Contains(strings.Join(list, "\n"), text) {
		t.Errorf("no %q in %q", text, list)
	}
}

func pool(name, vm string, nodes, least int) Pool {
	return Pool{Name: name, Mode: "User", VM: vm, Nodes: nodes, Autoscale: least > 0, Min: least, Max: 9}
}

func TestVMSizes(t *testing.T) {
	for name, want := range map[string]struct {
		series, meter string
		memory        float64
	}{
		"Standard_D4as_v5": {"Dasv5", "D4as v5", 4}, "Standard_E8ds_v5": {"Edsv5", "E8ds v5", 8}, "Standard_D4ls_v5": {"Dlsv5", "D4ls v5", 2},
		"Standard_B4as_v2": {"Basv2", "B4as v2", 4}, "Standard_F8s_v2": {"Fsv2", "F8s v2", 2}, "D4as v6": {"Dasv6", "D4as v6", 4},
		"Standard_D4_v2": {"Dv2", "D4 v2", 0}, "Standard_E64_v3": {"Ev3", "E64 v3", 0}, "Standard_B2s": {"Bs", "B2s", 0}, "Standard_B2ts_v2": {"Btsv2", "B2ts v2", 0},
	} {
		s, ok := parseSize(name)
		if !ok || s.series() != want.series || s.meter() != want.meter || s.memory != want.memory {
			t.Errorf("%s: %+v %s %s", name, s, s.series(), s.meter())
		}
	}
	for _, name := range []string{"", "Standard_E8-4ds_v5", "Standard_NC24ads_A100_v4", "B0 Cache Instance", "vCore"} {
		if s, ok := parseSize(name); ok {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

func TestWaste(t *testing.T) {
	disk := func(name, state string, detached int, cost float64) *Item {
		it := testItem(kindPVC, name, true, flat(cost)...)
		it.res = Resource{DiskState: state, Detached: adviceNow.AddDate(0, 0, -detached).Format(time.RFC3339)}
		it.detail("Namespace", "shop")
		return it
	}
	ip := func(name, state string) *Item {
		it := testItem("publicip", name, true, flat(3)...)
		it.res.IPState = state
		return it
	}
	state := func(kind, name, state string, cost ...float64) *Item {
		it := testItem(kind, name, true, cost...)
		it.detail("State", state)
		return it
	}
	w := newWorld()
	cluster := testItem(kindAKS, "aks", true, flat(4)...)
	cluster.Parts = []*Part{{Name: "left-ip", Listed: true, id: "/x/left", Cost: flat(4), res: Resource{IPState: "Unused"}}}
	w.items = []*Item{disk("old", "Unattached", 90, 20), disk("older", "Unattached", 200, 5), disk("moving", "Unattached", 2, 9), disk("used", "Attached", 90, 30),
		disk("free", "Unattached", 90, 0), testItem(kindPVC, "gone", false, flat(7)...), ip("idle", "Unused"), ip("busy", ""), cluster,
		state(kindPostgres, "stopped", "Stopped", flat(15)...), state(kindPostgres, "ready", "Ready", flat(50)...), state("vm", "off", "deallocated", flat(0)...)}
	a := w.advise()
	r := the(t, a, ruleDisks)
	if *r.Amount != 25 || len(r.Resources) != 2 || r.Confidence != confHigh || !r.Counted || !strings.Contains(r.Resources[0].Detail, "shop · unattached since 4 Sep 2026") {
		t.Errorf("%+v", r)
	}
	has(t, a.Notes, "less than 7 days ago are left out: 1")
	if r = the(t, a, ruleIPs); *r.Amount != 7 || len(r.Resources) != 2 {
		t.Errorf("%+v", r)
	}
	if r = the(t, a, ruleStopped); *r.Amount != 15 || r.Resources[0].Name != "stopped" {
		t.Errorf("%+v", r)
	}
	near(t, "total", a.Total, 47)

	// The identity is that of the resources, whatever they cost.
	id := the(t, a, ruleDisks).ID
	w.items[0].Cost = flat(21)
	if again := the(t, w.advise(), ruleDisks).ID; again != id || !adviceRE.MatchString(id) {
		t.Errorf("%s, %s", id, again)
	}
	// Costs that could not be read are not zero.
	w.change = func(v *View) { v.Months[5].State = "error" }
	a = w.advise()
	if r = the(t, a, ruleDisks); r.Amount != nil || r.Unknown == "" || a.Total != 0 || len(a.Gaps) == 0 {
		t.Errorf("%+v", a)
	}
}

func TestWhatWasStoppedThisMonthCountsAtItsPace(t *testing.T) {
	it := testItem(kindPostgres, "pg", true, 300, 300, 300, 300, 300, 300, 10)
	it.detail("State", "Stopped")
	v := merge([]View{testView(sub, "USD", it)}, subName)
	a := advise(adviceInput{view: v, name: subName, now: time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)})
	near(t, "stopped", *the(t, a, ruleStopped).Amount, 10.0/240*730)
}

func TestMatchReservation(t *testing.T) {
	setup := func() *world {
		w := newWorld()
		w.add(pool("system", "Standard_D4as_v5", 2, 2), 0, 60, 70)
		w.add(pool("jobs", "Standard_D4as_v6", 2, 2), 2, 13, 33)
		w.order("a", "D4as v5", "Reserved VM Instance, Standard_D4as_v5", 5)
		return w
	}
	w := setup()
	a := w.advise()
	r := the(t, a, ruleMatch)
	if !strings.Contains(r.Title, "aks-jobs / jobs to the reserved size Standard_D4as_v5") || r.Confidence != confHigh || !r.Counted {
		t.Errorf("%+v", r)
	}
	near(t, "two nodes", *r.Amount, 2*0.25*730)
	// Smaller machines for the same pool save the same money once more, so they are not in the total.
	small := the(t, a, rulePool)
	if small.InsteadOf != r.ID || small.Counted || !strings.Contains(small.Title, "Standard_D2as_v6") {
		t.Errorf("%+v", small)
	}
	near(t, "half of it", *small.Amount, 0.25*730)
	near(t, "total", a.Total, *r.Amount)
	none(t, a, ruleReserve)

	// Hidden: the other one takes its place, and the rest is worth a reservation.
	w.skip = []string{r.ID}
	a = w.advise()
	if r = the(t, a, ruleMatch); !r.Hidden || r.Counted {
		t.Errorf("%+v", r)
	}
	if small = the(t, a, rulePool); !small.Counted || small.InsteadOf != "" {
		t.Errorf("%+v", small)
	}
	near(t, "total without it", a.Total, *small.Amount+*the(t, a, ruleReserve).Amount)

	// What is idle limits it: one of two nodes.
	w = setup()
	w.items = w.items[:2]
	w.covered = w.covered[:1]
	w.order("a", "D4as v5", "Reserved VM Instance, Standard_D4as_v5", 3)
	r = the(t, w.advise(), ruleMatch)
	if !strings.HasPrefix(r.Title, "Move 1 of the 2 nodes of") {
		t.Error(r.Title)
	}
	near(t, "one node", *r.Amount, 0.25*730)

	// A scope nobody may read, or subscriptions that are not shown, have to be checked.
	w = setup()
	w.partial = true
	w.items[2].Details = nil
	r = the(t, w.advise(), ruleMatch)
	if r.Confidence != confMedium {
		t.Error(r.Confidence)
	}
	has(t, r.Check, "may not read the scope")
	has(t, r.Check, "Not all subscriptions are shown")

	for name, change := range map[string]func(w *world){
		"another region":       func(w *world) { w.items[2].Location = "US East" },
		"all of it is used":    func(w *world) { w.covered[0].Quantity = 5 * novHours },
		"the pool is covered":  func(w *world) { w.order("b", "D4as v6", "Reserved VM Instance, Standard_D4as_v6", 2) },
		"spot nodes":           func(w *world) { w.items[1].Pools[0].special = true },
		"expired":              func(w *world) { w.items[2].detail("Expires", "2026-12-01") },
		"what is covered":      func(w *world) { w.change = func(v *View) { v.coveredErr = "no access" } },
		"the cluster is off":   func(w *world) { w.items[1].detail("State", "Stopped") },
		"another architecture": func(w *world) { w.covered[1].Meter = "D4ps v5" },
	} {
		w := setup()
		change(w)
		if list := rulesOf(w.advise(), ruleMatch); len(list) > 0 {
			t.Errorf("%s: %+v", name, list[0])
		}
	}
}

func TestMemoryDecidesWhatFits(t *testing.T) {
	// 32 GiB on 16 GiB: fine at 30%, not at 45%, and not when nobody measured it.
	for _, c := range []struct {
		memory float64
		days   int
		fits   bool
	}{{30, 30, true}, {45, 30, false}, {30, 12, false}} {
		w := newWorld()
		it := w.add(pool("cache", "Standard_E4as_v6", 2, 2), 2, 10, c.memory)
		u := w.usage[it.ID].Pools["cache"]
		u.Since = adviceNow.AddDate(0, 0, -c.days)
		w.usage[it.ID].Pools["cache"] = u
		w.order("a", "D4as v5", "Reserved VM Instance, Standard_D4as_v5", 2)
		if got := len(rulesOf(w.advise(), ruleMatch)) == 1; got != c.fits {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestPoolSize(t *testing.T) {
	w := newWorld()
	w.add(pool("stream", "Standard_E4as_v6", 4, 4), 4, 22, 45)
	a := w.advise()
	r := the(t, a, rulePool)
	if !strings.Contains(r.Title, "with 3 nodes instead of 4") || r.Confidence != confMedium {
		t.Errorf("%+v", r)
	}
	near(t, "one node", *r.Amount, 0.3*730)
	has(t, r.Check, "The minimum of the autoscaler is 4 and keeps the nodes: lower it to 3.")
	w.items[0].Pools[0].Min = 2
	has(t, the(t, w.advise(), rulePool).Check, "The requests of the pods may hold the nodes")
	w.items[0].Pools[0].Autoscale = false
	has(t, the(t, w.advise(), rulePool).Check, "fixed number of nodes")

	// Reservations pay for three of the four machines either way, and for all four there is nothing to save.
	w = newWorld()
	w.add(pool("stream", "Standard_E4as_v6", 6, 2), 1, 20, 30)
	w.order("a", "E4as v6", "Reserved VM Instance, Standard_E4as_v6", 5)
	r = the(t, w.advise(), rulePool)
	near(t, "only the one at the full price", *r.Amount, 0.3*730)
	has(t, r.Calculation, "only 1 of this series pay the full price")
	w = newWorld()
	w.add(pool("stream", "Standard_E4as_v6", 4, 2), 0, 22, 45)
	w.order("a", "E4as v6", "Reserved VM Instance, Standard_E4as_v6", 4)
	a = w.advise()
	none(t, a, rulePool)
	has(t, a.Notes, "aks-stream / stream")

	// A system pool keeps two nodes, and machines that are large enough.
	w = newWorld()
	w.add(pool("sys", "Standard_D4as_v5", 2, 2), 2, 5, 10)
	w.items[0].Pools[0].Mode = "System"
	none(t, w.advise(), rulePool)
	w = newWorld()
	w.add(pool("sys", "Standard_D4as_v5", 5, 2), 5, 5, 10)
	w.items[0].Pools[0].Mode = "System"
	if r = the(t, w.advise(), rulePool); !strings.Contains(r.Title, "with 2 nodes") {
		t.Error(r.Title)
	}

	// Busy at the peak, or not measured for long enough.
	w = newWorld()
	w.add(pool("busy", "Standard_D4as_v5", 4, 2), 4, 90, 20)
	none(t, w.advise(), rulePool)
	w = newWorld()
	it := w.add(pool("young", "Standard_D4as_v5", 4, 2), 4, 9, 20)
	it.Parts[0].res.Created = "2026-11-20T00:00:00Z" // made again under its old name
	a = w.advise()
	none(t, a, rulePool)
	has(t, a.Notes, "less than 30 days of data: aks-young / young")
	w.usage = nil
	a = w.advise()
	none(t, a, rulePool)
	has(t, a.Notes, "usage could not be read: aks-young / young")
}

func TestNoPriceIsNoNumber(t *testing.T) {
	w := newWorld()
	w.add(pool("stream", "Standard_E4as_v6", 4, 2), 4, 22, 45)
	w.prices = nil
	r := the(t, w.advise(), rulePool)
	if r.Amount != nil || r.Counted || !strings.Contains(r.Unknown, "Standard_E4as_v6") {
		t.Errorf("%+v", r)
	}
	w = newWorld()
	w.add(pool("stream", "Standard_E4as_v6", 4, 2), 4, 22, 45)
	w.change = func(v *View) { v.coveredErr = "no access" }
	a := w.advise()
	if r := the(t, a, rulePool); r.Amount != nil || a.Total != 0 {
		t.Errorf("%+v", r)
	}
	has(t, a.Gaps, "no access")
}

func TestPostgres(t *testing.T) {
	w := newWorld()
	// 8 vCores with the standby, 256 GiB twice.
	w.server("pg-stage", "Standard_D4ds_v5", "ZoneRedundant", 256, 8*0.1*744+51.2, 12, 26, 4)
	a := w.advise()
	r := the(t, a, ruleServer)
	if !strings.Contains(r.Title, "Standard_D2ds_v5 instead of Standard_D4ds_v5") {
		t.Error(r.Title)
	}
	near(t, "half, twice", *r.Amount, 4*0.1*730)
	q := the(t, a, ruleHA)
	if q.Confidence != confLow {
		t.Error(q.Confidence)
	}
	near(t, "the standby of the smaller server", *q.Amount, 2*0.1*730)
	s := the(t, a, ruleStorage)
	if s.Amount != nil || s.Confidence != confInfo || s.Unknown == "" {
		t.Errorf("%+v", s)
	}
	near(t, "what is left is reserved", *the(t, a, ruleReserve).Amount, 2*(0.1*730-500.0/12))

	// A busy server with production in mind, and one that reservations cover.
	w = newWorld()
	w.server("pg-prod", "Standard_D4ds_v5", "ZoneRedundant", 512, 627, 40, 30, 60)
	a = w.advise()
	none(t, a, ruleServer)
	none(t, a, ruleHA)
	none(t, a, ruleStorage)
	w = newWorld()
	it := w.server("pg-test", "Standard_D4ds_v5", "ZoneRedundant", 64, 13, 10, 20, 60)
	w.order("p", "vCore", "Azure Database for PostgreSQL Flexible Server General Purpose Ddsv5 Series Compute, vCore", 8)
	w.covered = append(w.covered, Covered{ID: strings.ToLower(it.ID), Meter: "vCore", Quantity: 8 * novHours})
	a = w.advise()
	none(t, a, ruleServer)
	none(t, a, ruleHA)
	none(t, a, ruleReserve)
}

func TestNewReservation(t *testing.T) {
	w := newWorld()
	it := w.add(pool("apps", "Standard_D4as_v5", 4, 4), 4, 65, 70)
	a := w.advise()
	r := the(t, a, ruleReserve)
	if r.Title != "Reserve 4 × Standard_D4as_v5" || len(r.Options) != 2 || r.Options[0].Years != 1 || r.Options[1].Years != 3 {
		t.Errorf("%+v", r)
	}
	near(t, "one year", *r.Amount, 4*(0.2*730-1000.0/12))
	near(t, "three years", r.Options[1].Amount, 4*(0.2*730-2000.0/36))

	// The lowest month counts, and so does the quietest day.
	it.Parts[0].Cost[4] = 2.1 * 0.2 * 744
	if r = the(t, w.advise(), ruleReserve); r.Title != "Reserve 2 × Standard_D4as_v5" {
		t.Error(r.Title)
	}
	w.usage[it.ID].Pools["apps"].Daily[3] = 1
	if r = the(t, w.advise(), ruleReserve); r.Title != "Reserve 1 × Standard_D4as_v5" {
		t.Error(r.Title)
	}
	it.Parts[0].Cost[4] = 0
	a = w.advise()
	none(t, a, ruleReserve)
	has(t, a.Notes, "too early for a reservation")
	w.change = func(v *View) { v.Months[3].State = "error" }
	a = w.advise()
	none(t, a, ruleReserve)
	has(t, a.Gaps, "new reservations needs the costs")

	// Only what is left after a pool got smaller.
	w = newWorld()
	w.add(pool("stream", "Standard_E4as_v6", 4, 2), 4, 22, 45)
	a = w.advise()
	if r = the(t, a, ruleReserve); r.Title != "Reserve 3 × Standard_E4as_v6" {
		t.Error(r.Title)
	}
	// Together they are worth less than the full price of everything, and the total is their sum.
	near(t, "total", a.Total, *r.Amount+*the(t, a, rulePool).Amount)
	if a.Total >= 4*0.3*730 {
		t.Error(a.Total)
	}
}

func TestGrowth(t *testing.T) {
	w := newWorld()
	w.items = []*Item{testItem("loganalytics", "logs", true, 40, 40, 50, 50, 50, 90, 5), testItem("storage", "steady", true, 50, 50, 50, 50, 50, 55, 5),
		testItem("storage", "was high", true, 1, 1, 1, 1, 120, 90, 5), testItem("redis", "cache", true, 10, 10, 10, 10, 10, 90, 5)}
	a := w.advise()
	r := the(t, a, ruleGrowth)
	if r.Resources[0].Name != "logs" || r.Amount != nil || a.Total != 0 || !strings.Contains(r.Reason, "$40 more") {
		t.Errorf("%+v", r)
	}
	has(t, r.Change.Causes, "does not show why")

	w.items = nil
	for name, cost := range map[string][]float64{"a": flat(20), "b": {0, 0, 0, 0, 0, 30, 3}, "c": {0, 0, 0, 0, 2, 0, 0}} {
		it := testItem(kindPVC, name, true, cost...)
		it.detail("Cluster", "aks")
		it.detail("Namespace", "ns-"+name)
		w.items = append(w.items, it)
	}
	r = the(t, w.advise(), ruleGrowth)
	has(t, r.Change.Causes, "New disks, those deleted since included: 1, +$30.")
	has(t, r.Change.Causes, "ns-b")
	if strings.Contains(strings.Join(r.Change.Causes, " "), "does not show") {
		t.Errorf("%q", r.Change.Causes)
	}
}

func TestWhyAPoolCostsMore(t *testing.T) {
	// The reservation went to another pool in November: the same four nodes, at the full price.
	w := newWorld()
	it := w.add(pool("mem", "Standard_E4as_v6", 4, 4), 4, 22, 45)
	w.covered = []Covered{}
	set := it.Parts[0]
	set.Cost[4], set.Reserved = 100, []float64{100, 100, 100, 100, 100, 0, 0}
	it.Cost[4] = 100
	w.change = func(v *View) {
		v.covered = make([][]Covered, 7)
		v.covered[4] = []Covered{{ID: set.id, Meter: "E4as v6", Quantity: 4 * 744}}
	}
	c := the(t, w.advise(), rulePool).Change
	if len(c.Causes) != 1 || !strings.Contains(c.Causes[0], "Reservations covered 0 of the nodes, 4 the month before.") {
		t.Errorf("%+v", c)
	}
	// The same cost in a longer month is no change.
	w = newWorld()
	w.add(pool("mem", "Standard_E4as_v6", 4, 4), 4, 22, 45)
	if c = the(t, w.advise(), rulePool).Change; !strings.Contains(c.Text, "about the same") || len(c.Causes) > 0 {
		t.Errorf("%+v", c)
	}
}

func TestAdviceInTurkish(t *testing.T) {
	w := newWorld()
	w.add(pool("stream", "Standard_E4as_v6", 4, 4), 4, 22, 45)
	w.lang = i18n.Turkish("bgm")
	r := the(t, w.advise(), rulePool)
	all, _ := json.Marshal(r)
	for _, english := range []string{" the ", "nodes", "busiest", "%!"} {
		if strings.Contains(string(all), english) {
			t.Errorf("%q in %s", english, all)
		}
	}
	has(t, r.Calculation, "0,30")
}

func TestAdviceAPI(t *testing.T) {
	f := &fakeBackend{resources: append(testResources(), Resource{ID: rg + "Microsoft.Compute/disks/lost", Name: "lost", Type: typeDisk, ResourceGroup: "rg", DiskState: "Unattached", Location: "westeurope"}),
		charges: []CostRow{{ID: strings.ToLower(rg + "Microsoft.Compute/disks/lost"), Cost: 12}}}
	s := NewService(f, nil, t.TempDir())
	srv := httptest.NewServer(NewServer(s, []string{"127.0.0.1"}))
	defer srv.Close()
	get := func(path string, want int) Advice {
		t.Helper()
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.Header.Set(APIHeader, "1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != want {
			t.Fatalf("%s: HTTP %d", path, resp.StatusCode)
		}
		var a Advice
		if want == 200 {
			if err := json.NewDecoder(resp.Body).Decode(&a); err != nil {
				t.Fatal(err)
			}
		}
		return a
	}
	get("/api/advice?subscription="+sub, http.StatusConflict) // not read yet
	wait(t, s, false)
	a := get("/api/advice?subscription="+sub, 200)
	r := the(t, a, ruleDisks)
	if a.Total != 12 || a.Currency != "EUR" || r.Resources[0].ID == "" {
		t.Errorf("%+v", a)
	}
	a = get("/api/advice?subscription="+sub+"&skip="+r.ID, 200)
	if a.Total != 0 || !the(t, a, ruleDisks).Hidden {
		t.Errorf("%+v", a)
	}
	get("/api/advice?subscription="+sub+"&skip=../x", http.StatusBadRequest)
}

func TestAdviceSheet(t *testing.T) {
	if len(adviceSheet(Advice{})) != 0 {
		t.Error("a sheet without a recommendation")
	}
	w := newWorld()
	w.add(pool("system", "Standard_D4as_v5", 2, 2), 0, 60, 70)
	w.add(pool("jobs", "Standard_D4as_v6", 2, 2), 2, 13, 33)
	w.order("a", "D4as v5", "Reserved VM Instance, Standard_D4as_v5", 5)
	a := w.advise()
	s := adviceSheet(a)[0]
	sum := 0.0
	for i, row := range s.rows[1 : s.last+1] {
		if len(row) != len(s.rows[0]) || len(s.widths) != len(row) {
			t.Errorf("row %d has %d cells", i, len(row))
		}
		if v, ok := row[1].(amount); ok {
			sum += float64(v)
		}
	}
	near(t, "the counted column", sum, a.Total)
	if s.last != 2 || s.rows[2][1] != nil || s.rows[2][4] != "instead of another one" {
		t.Errorf("%v", s.rows[2])
	}
}
