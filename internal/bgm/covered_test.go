package bgm

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

// coveredView has two subscriptions: one pays for the orders, both use them.
func coveredView(covered map[string][]Covered, items ...*Item) View {
	v := merge([]View{testView(sub, "USD", items...)}, subName)
	v.covered = make([][]Covered, len(v.Months))
	for m, month := range v.Months {
		v.covered[m] = append(append([]Covered{}, covered["*"]...), covered[month.Key]...)
	}
	return v
}

func reservationItem(name, what string, cost float64) *Item {
	it := testItem(kindReservation, name, true, cost, cost, cost, cost, cost, cost, cost)
	it.ID, it.Name = order+name, what
	return it
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.005 {
		t.Errorf("%s: %.2f, want %.2f", what, got, want)
	}
}

func TestReservationsAreSharedOutByUse(t *testing.T) {
	aks := testItem(kindAKS, "aks", true, 50, 50, 50, 50, 50, 50, 50)
	aks.Parts = []*Part{{Name: "pool", Listed: true, id: "/x/vmss/pool", Cost: []float64{0, 0, 0, 0, 0, 0, 0}}}
	pg := testItem(kindPostgres, "pg", true, 10, 10, 10, 10, 10, 10, 10)
	pg.ID = strings.ToLower(rg + "Microsoft.DBforPostgreSQL/flexibleServers/pg")
	month := 30 * 24.0 // November, the last finished month
	v := coveredView(map[string][]Covered{"*": {
		// Four machines of four cores were bought in two orders; three run all month, one of them as two of two cores.
		{order + "a", "D4as v5", 3, 300}, {order + "b", "D4as v5", 1, 100},
		{"/x/vmss/pool", "D4as v5", 2 * month, 0}, {"/x/vmss/pool", "D2as v5", 2 * month, 0},
		// The meter of databases is the same for every service.
		{order + "pg", "vCore", 2, 60}, {pg.ID + "/databases/x", "vCore", 2 * month, 0}, {order + "my", "vCore", 2, 70},
		// Used by a resource of a subscription that is not shown.
		{order + "r", "B5 Cache Instance", 1, 40}, {"/elsewhere/redis", "B5 Cache Instance", month, 0},
	}, "2026-11": nil}, aks, pg,
		reservationItem("a", "D4", 300), reservationItem("b", "D4", 100), reservationItem("pg", "Azure Database for PostgreSQL", 60),
		reservationItem("my", "Azure Database for MySQL", 70), reservationItem("r", "Redis", 40))
	before := make([]float64, len(v.Months))
	for _, k := range v.Kinds {
		for m, c := range k.Cost {
			before[m] += c
		}
	}
	spread(&v, day("2026-12-03"))
	const nov = 5
	if !v.Spread {
		t.Fatal("not shared out")
	}
	near(t, "the cluster", aks.Cost[nov], 50+300)
	near(t, "its pool", aks.Parts[0].Cost[nov], 300)
	near(t, "from reservations", aks.Reserved[nov], 300)
	near(t, "the database", pg.Cost[nov], 10+60)
	// D2as had no reservation of its own, so it used half of a D4as.
	near(t, "order a, unused", find(v.Items, "D4").Cost[nov], 75)
	near(t, "MySQL, unused", find(v.Items, "Azure Database for MySQL").Cost[nov], 70)
	near(t, "used elsewhere", find(v.Items, "Redis").Cost[nov], 40)
	if r := find(v.Items, "D4").Reservation; r == nil || r.Paid[nov] != 300 || r.Bought[nov] != 4 || r.Used[nov] != 3 {
		t.Errorf("%+v", r)
	}
	// Not a cent is made or lost, in rows and in kinds.
	for m := range v.Months {
		items, kinds := 0.0, 0.0
		for _, i := range v.Items {
			items += i.Cost[m]
		}
		for _, k := range v.Kinds {
			kinds += k.Cost[m]
		}
		near(t, "items "+v.Months[m].Key, items, before[m])
		near(t, "kinds "+v.Months[m].Key, kinds, before[m])
	}
}

func TestOrdersThatCannotBeSharedOut(t *testing.T) {
	vm := func() *Item { return testItem("vm", "vm", true, 0, 0, 0, 0, 0, 0, 0) }
	use := Covered{"/x/vm/vm", "D4as v5", 360, 0}
	// Paid up front: one charge that is for three years.
	once := testItem(kindReservation, "u", true, 0, 0, 0, 0, 9000, 0, 0)
	once.ID = order + "u"
	a := vm()
	v := coveredView(map[string][]Covered{"*": {use}, "2026-10": {{order + "u", "D4as v5", 1, 9000}}}, a, once)
	spread(&v, day("2026-12-03"))
	if a.Cost[4] != 0 || once.Cost[4] != 9000 {
		t.Errorf("%v %v", a.Cost, once.Cost)
	}
	// In its first month an order was not there from the start: what used it pays all of it.
	fresh := testItem(kindReservation, "f", true, 0, 0, 0, 0, 100, 100, 100)
	fresh.ID = order + "f"
	b := vm()
	buy := []Covered{{order + "f", "D4as v5", 1, 100}}
	v = coveredView(map[string][]Covered{"*": {use}, "2026-10": buy, "2026-11": buy, "2026-12": buy}, b, fresh)
	spread(&v, day("2026-12-16"))
	near(t, "first month", b.Cost[4], 100)
	near(t, "second month, half used", b.Cost[5], 50)
	near(t, "15 days of this month, all used", b.Cost[6], 100)

	// Nothing is moved while months are missing or the use could not be read.
	for _, spoil := range []func(*View){func(v *View) { v.Months[2].State = "error" }, func(v *View) { v.coveredErr = "no" }, func(v *View) { v.Loading = true }} {
		c, o := vm(), testItem(kindReservation, "f", true, 100, 100, 100, 100, 100, 100, 100)
		o.ID = order + "f"
		v = coveredView(map[string][]Covered{"*": append([]Covered{use}, buy...)}, c, o)
		spoil(&v)
		spread(&v, day("2026-12-16"))
		if v.Spread || c.Cost[5] != 0 || o.Cost[5] != 100 {
			t.Errorf("%v %v", c.Cost, o.Cost)
		}
	}
}

func TestFamily(t *testing.T) {
	for _, c := range []struct {
		meter, what, key string
		size             float64
	}{{"D4as v5", "", "D*as v5", 4}, {"E16as v6", "", "E*as v6", 16}, {"B4as v2", "", "B*as v2", 4}, {"B5 Cache Instance", "", "B5 Cache Instance", 1},
		{"vCore", "Azure Database for PostgreSQL Flexible Server", "vCore postgresql", 1}, {"vCore", "/x/microsoft.dbformysql/y", "vCore mysql", 1}} {
		if key, size := family(c.meter, c.what); key != c.key || size != c.size {
			t.Errorf("%s: %s %v", c.meter, key, size)
		}
	}
}

func TestCoveredIsReadOncePerMonth(t *testing.T) {
	dir, now := t.TempDir(), time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	f := &fakeBackend{resources: testResources()}
	open := func() *Service {
		s := NewService(f, nil, dir)
		s.now = func() time.Time { return now }
		return s
	}
	asked := func() []string { a := f.coveredAsked; f.coveredAsked = nil; return a }
	// Without reservations two questions are enough to know.
	wait(t, open(), false)
	if a := asked(); !reflect.DeepEqual(a, []string{"2026-11", "2026-12"}) {
		t.Errorf("%v", a)
	}
	dir = t.TempDir()
	f.charges = []CostRow{{order + "a", "", 100}}
	pg1 := strings.ToLower(rg + "Microsoft.DBforPostgreSQL/flexibleServers/pg1")
	gone := strings.ToLower(rg + "Microsoft.Compute/virtualMachines/gone")
	f.covered = map[string][]Covered{}
	for _, m := range []string{"2026-06", "2026-07", "2026-08", "2026-09", "2026-10", "2026-11", "2026-12"} {
		f.covered[m] = []Covered{{order + "a", "vCore", 2, 100}, {pg1, "vCore", 720, 0}, {gone, "D4as v5", 5, 0}}
	}
	f.products = map[string]string{order + "a": "Azure Database for PostgreSQL Flexible Server, EU West, 3 Years"}
	v := wait(t, open(), false)
	if a := asked(); len(a) != 7 || !v.Spread {
		t.Errorf("%v %v", a, v.Spread)
	}
	near(t, "pg1", find(v.Items, "pg1").Cost[5], 10+50)
	if i := find(v.Items, "gone"); i == nil || i.Listed {
		t.Errorf("what cost nothing has a row too: %+v", i)
	}
	wait(t, open(), false)
	if a := asked(); len(a) != 0 {
		t.Errorf("asked again: %v", a)
	}
	// Unreadable: the bill as it is, and a word about it.
	dir, f.coveredErr = t.TempDir(), errors.New("throttled")
	v = wait(t, open(), false)
	if v.Spread || find(v.Items, "pg1").Cost[5] != 10 || !strings.Contains(row(v.Kinds, kindReservation).Warning, "throttled") {
		t.Errorf("%+v", row(v.Kinds, kindReservation))
	}
}

func TestCoveredQuery(t *testing.T) {
	a, f, _ := client(t, reply{status: 200, body: `{"properties":{"nextLink":null,"columns":[{"name":"UsageQuantity"},{"name":"Cost"},{"name":"ResourceId"},{"name":"Meter"},{"name":"Currency"}],
		"rows":[[1440,0,"/Subscriptions/X/vm","D4as v5","USD"],[2,121.8,"/providers/Microsoft.Capacity/reservationOrders/o","D4as v5","USD"]]}}`})
	got, err := a.Covered(t.Context(), sub, day("2026-11-01"), day("2026-11-30"))
	want := []Covered{{"/subscriptions/x/vm", "D4as v5", 1440, 0}, {order + "o", "D4as v5", 2, 121.8}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v %v", got, err)
	}
	if !strings.Contains(f.got[0], "CostManagement/query") || f.bodies[0]["dataset"].(map[string]any)["filter"] == nil {
		t.Errorf("%v %v", f.got, f.bodies)
	}
}

// A size that has reservations of its own uses those first, and is not said to be idle for its neighbours.
func TestSizesUseTheirOwnReservationsFirst(t *testing.T) {
	month := 30 * 24.0
	small, big := testItem("vm", "small", true, 0, 0, 0, 0, 0, 0, 0), testItem("vm", "big", true, 0, 0, 0, 0, 0, 0, 0)
	d2, d4 := reservationItem("d2", "D2", 50), reservationItem("d4", "D4", 400)
	v := coveredView(map[string][]Covered{"*": {{order + "d2", "D2as v5", 1, 50}, {order + "d4", "D4as v5", 4, 400},
		{"/x/vm/small", "D2as v5", 3 * month, 0}, {"/x/vm/big", "D4as v5", 2 * month, 0}}}, small, big, d2, d4)
	spread(&v, day("2026-12-03"))
	near(t, "small: its own and one D4", small.Cost[5], 50+100)
	near(t, "big", big.Cost[5], 200)
	near(t, "D2, all used", d2.Cost[5], 0)
	near(t, "D4, one idle", d4.Cost[5], 100)
	if d2.Reservation.Used[5] != 1 || d4.Reservation.Used[5] != 3 {
		t.Errorf("%v %v", d2.Reservation.Used, d4.Reservation.Used)
	}
}
