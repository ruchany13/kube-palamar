package bgm

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

const (
	rg   = "/subscriptions/" + sub + "/resourceGroups/rg/providers/"
	node = "/subscriptions/" + sub + "/resourceGroups/MC_rg_aks/providers/"
)

func testResources() []Resource {
	return []Resource{
		{ID: rg + "Microsoft.ContainerService/managedClusters/aks", Name: "aks", Type: "microsoft.containerservice/managedclusters", ResourceGroup: "rg", NodeGroup: "MC_rg_aks",
			NodePools: []AgentPool{{Name: "apps", VM: "D4", Count: 2, Autoscale: true, Min: 2, Max: 6}}},
		{ID: node + "Microsoft.Compute/virtualMachineScaleSets/pool", Name: "pool", Type: "Microsoft.Compute/virtualMachineScaleSets", ResourceGroup: "mc_rg_aks", NodePool: "apps", Capacity: 3},
		{ID: node + "Microsoft.Compute/disks/pvc-1", Name: "pvc-1", Type: "Microsoft.Compute/disks", ResourceGroup: "MC_rg_aks", PVC: "data-0", PVCNamespace: "shop", DiskGB: 128},
		{ID: rg + "Microsoft.Compute/disks/byhand", Name: "byhand", Type: "Microsoft.Compute/disks", ResourceGroup: "rg"},
		{ID: rg + "Microsoft.Compute/disks/plain", Name: "plain", Type: "Microsoft.Compute/disks", ResourceGroup: "rg"},
		{ID: rg + "Microsoft.DBforPostgreSQL/flexibleServers/pg1", Name: "pg1", Type: "Microsoft.DBforPostgreSQL/flexibleServers", ResourceGroup: "rg"},
		{ID: rg + "Microsoft.DBforPostgreSQL/flexibleServers/pg2", Name: "pg2", Type: "Microsoft.DBforPostgreSQL/flexibleServers", ResourceGroup: "rg"},
		{ID: rg + "Microsoft.Network/virtualNetworks/vnet", Name: "vnet", Type: "Microsoft.Network/virtualNetworks", ResourceGroup: "rg"},
	}
}

func find(items []*Item, name string) *Item {
	for _, i := range items {
		if i.Name == name {
			return i
		}
	}
	return nil
}

func row(rows []KindRow, key string) KindRow {
	for _, r := range rows {
		if r.Key == key {
			return r
		}
	}
	return KindRow{}
}

func TestGroupPutsEveryChargeInOneRow(t *testing.T) {
	month := &MonthCost{Rows: []CostRow{
		{strings.ToLower(rg + "Microsoft.ContainerService/managedClusters/aks"), "", 60},
		{strings.ToLower(node + "Microsoft.Compute/virtualMachineScaleSets/pool"), "", 300},
		{strings.ToLower(node + "Microsoft.Compute/disks/pvc-1"), "", 19},
		{strings.ToLower(node + "Microsoft.Compute/disks/pvc-gone"), "", 7},                         // a deleted PVC
		{strings.ToLower(node + "Microsoft.Network/publicIPAddresses/old-ip"), "", 3},               // deleted, of the cluster
		{strings.ToLower(rg + "Microsoft.Compute/disks/byhand"), "", 5},                             // named by the cluster only
		{strings.ToLower(rg + "Microsoft.DBforPostgreSQL/flexibleServers/pg1"), "", 100},            //
		{strings.ToLower(rg + "Microsoft.DBforPostgreSQL/flexibleServers/pg1/databases/x"), "", 11}, // a child
		{strings.ToLower(rg + "Microsoft.DBforPostgreSQL/flexibleServers/pg0"), "", 40},             // deleted
		{"/subscriptions/" + sub + "/providers/microsoft.security/pricings/vms", "", 15},            // a plan
		{"", "microsoft.marketplace/offers", 25},
		{"", "", -2},
	}}
	volumes := map[string]Volume{strings.ToLower(rg + "Microsoft.Compute/disks/byhand"): {Claim: "reports", Namespace: "bi", Phase: "Released", Context: "ctx"}}
	rows, items := group(testResources(), volumes, []*MonthCost{nil, month, month})

	want := 0.0
	for _, r := range month.Rows {
		want += r.Cost
	}
	for m, w := range []float64{0, want, want} {
		byRow, byItem := 0.0, 0.0
		for _, r := range rows {
			byRow += r.Cost[m]
		}
		for _, i := range items {
			byItem += i.Cost[m]
		}
		if math.Abs(byRow-w) > 1e-9 || math.Abs(byItem-w) > 1e-9 {
			t.Errorf("month %d: rows %v, items %v, want %v", m, byRow, byItem, w)
		}
	}
	for key, w := range map[string]struct {
		count, unlisted int
		cost            float64
	}{kindAKS: {1, 0, 363}, kindPVC: {2, 1, 31}, "disk": {1, 0, 0}, kindPostgres: {2, 1, 151}, "vnet": {1, 0, 0},
		kindUnassigned: {0, 0, 23}, "microsoft.security/pricings": {1, 0, 15}} {
		if r := row(rows, key); r.Count != w.count || r.Unlisted != w.unlisted || math.Abs(r.Cost[1]-w.cost) > 1e-9 {
			t.Errorf("%s: %+v, want %+v", key, r, w)
		}
	}
	if len(rows) != 7 {
		t.Errorf("rows: %+v", rows)
	}
	aks := find(items, "aks")
	if len(aks.Parts) != 2 || aks.Parts[0].Name != "pool" || !aks.Parts[0].Listed || aks.Parts[1].Listed {
		t.Errorf("parts: %+v", aks.Parts)
	}
	if pvc := find(items, "data-0"); pvc == nil || pvc.Kind != kindPVC || pvc.Details[1] != (Detail{"Cluster", "aks"}) {
		t.Errorf("claim of a tagged disk: %+v", pvc)
	}
	if pvc := find(items, "reports"); pvc == nil || pvc.Kind != kindPVC || pvc.Details[0].Value != "bi" {
		t.Errorf("claim the cluster knows: %+v", pvc)
	}
	if pg := find(items, "pg1"); pg.Cost[1] != 111 || !pg.Usage {
		t.Errorf("%+v", pg)
	}
}

func TestKindsOutsideTheSubscription(t *testing.T) {
	month := &MonthCost{Rows: []CostRow{
		{"/providers/microsoft.capacity/reservationorders/r1", "microsoft.capacity/reservationorders", 40},
		{strings.ToLower(rg + "Microsoft.SaaS/resources/queue"), "", 5},
	}}
	rows, _ := group(nil, nil, []*MonthCost{month})
	if len(rows) != 2 || rows[0].Label != "Reservation" || rows[0].Count != 1 || rows[0].Unlisted != 0 || rows[1].Label != "Marketplace SaaS" {
		t.Errorf("%+v", rows)
	}
}

func TestMonthStarts(t *testing.T) {
	got := monthStarts(time.Date(2026, 3, 31, 23, 0, 0, 0, time.UTC))
	if len(got) != 7 || got[0] != day("2025-09-01") || got[5] != day("2026-02-01") || got[6] != day("2026-03-01") {
		t.Fatal(got)
	}
}

func TestParentID(t *testing.T) {
	if p := parentID(rg + "a.b/servers/s/databases/d"); p != rg+"a.b/servers/s" {
		t.Error(p)
	}
	for _, id := range []string{rg + "a.b/servers/s", "", "/subscriptions/x"} {
		if p := parentID(id); p != "" {
			t.Errorf("%s: %s", id, p)
		}
	}
}

// ---- service --------------------------------------------------------------

type fakeBackend struct {
	mu        sync.Mutex
	resources []Resource
	asked     []string // months, in order
	metrics   int
	costErr   func(month string) error

	charges        []CostRow // in every month, besides pg1
	reservations   []Reservation
	reservationErr error
	products       map[string]string
	productErr     error
	productsAsked  []string

	covered      map[string][]Covered // by month
	coveredAsked []string
	coveredErr   error
	recent       map[string]time.Time
	deleted      map[string]time.Time
	deletedAsked []string
	deletedErr   error

	prices      map[string]Price // by size
	priceErr    error
	pricesAsked []PriceQuery
}

func (f *fakeBackend) Price(_ context.Context, q PriceQuery) (Price, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pricesAsked = append(f.pricesAsked, q)
	return f.prices[q.Size], f.priceErr
}

func (f *fakeBackend) Subscriptions(context.Context) ([]Subscription, error) {
	return []Subscription{{ID: sub, Name: "one"}}, nil
}
func (f *fakeBackend) Resources(context.Context, string) ([]Resource, error) { return f.resources, nil }
func (f *fakeBackend) Costs(_ context.Context, _ string, first, last time.Time) (MonthCost, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, first.Format("2006-01-02")+".."+last.Format("2006-01-02"))
	if f.costErr != nil {
		if err := f.costErr(first.Format("2006-01")); err != nil {
			return MonthCost{}, err
		}
	}
	return MonthCost{Currency: "EUR", Rows: append([]CostRow{{ID: strings.ToLower(rg + "Microsoft.DBforPostgreSQL/flexibleServers/pg1"), Cost: 10}}, f.charges...)}, nil
}
func (f *fakeBackend) Metrics(context.Context, string, []string, time.Time, time.Time) (map[string]Stat, error) {
	f.mu.Lock()
	f.metrics++
	f.mu.Unlock()
	v := 5.0
	return map[string]Stat{"cpu_percent": {Average: &v, Peak: &v}}, nil
}

func (f *fakeBackend) NodePools(context.Context, string, time.Time, time.Time) (map[string]PoolUsage, error) {
	f.mu.Lock()
	f.metrics++
	f.mu.Unlock()
	v := 2.5
	return map[string]PoolUsage{"apps": {Nodes: Stat{Average: &v, Peak: &v}}}, nil
}

func (f *fakeBackend) Reservations(context.Context) ([]Reservation, error) {
	return f.reservations, f.reservationErr
}
func (f *fakeBackend) Products(_ context.Context, _ string, first, last time.Time) (map[string]string, error) {
	f.productsAsked = append(f.productsAsked, first.Format("2006-01-02")+".."+last.Format("2006-01-02"))
	return f.products, f.productErr
}

func (f *fakeBackend) Covered(_ context.Context, _ string, first, _ time.Time) ([]Covered, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.coveredAsked = append(f.coveredAsked, first.Format("2006-01"))
	return f.covered[first.Format("2006-01")], f.coveredErr
}
func (f *fakeBackend) Deletions(context.Context, string) (map[string]time.Time, error) {
	return f.recent, nil
}
func (f *fakeBackend) Deleted(_ context.Context, id string, _, _ time.Time) (time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletedAsked = append(f.deletedAsked, parseID(id).name)
	return f.deleted[id], f.deletedErr
}

func (f *fakeBackend) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.asked
	f.asked = nil
	return out
}

func wait(t *testing.T, s *Service, refresh bool) View {
	t.Helper()
	v := s.Views([]string{sub}, refresh)
	for i := 0; v.Loading; i++ {
		if i > 1000 {
			t.Fatal("the scan did not finish")
		}
		time.Sleep(2 * time.Millisecond)
		v = s.Views([]string{sub}, false)
	}
	return v
}

func TestFinishedMonthsAreReadOnce(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	f := &fakeBackend{resources: testResources()}
	open := func() *Service {
		s := NewService(f, nil, dir)
		s.now = func() time.Time { return now }
		return s
	}
	s := open()
	v := wait(t, s, false)
	asked := f.take()
	if len(asked) != 7 || asked[0] != "2026-11-01..2026-11-30" || asked[1] != "2026-12-01..2026-12-03" || asked[6] != "2026-06-01..2026-06-30" {
		t.Fatalf("asked %v", asked)
	}
	if v.Currency != "EUR" || row(v.Kinds, kindPostgres).Cost[6] != 10 || v.Months[5].Key != "2026-11" || !v.Months[6].Current {
		t.Fatalf("%+v", v)
	}

	// Another palamar the same day reads nothing; Refresh right away neither.
	wait(t, open(), false)
	wait(t, s, true)
	if asked := f.take(); len(asked) != 0 {
		t.Fatalf("asked again: %v", asked)
	}
	// Later the same day Refresh reads only the months that can still change.
	now = now.Add(time.Hour)
	wait(t, s, true)
	if asked := f.take(); len(asked) != 2 {
		t.Fatalf("refresh asked %v", asked)
	}
	// A week later November has settled after one more reading.
	now = now.AddDate(0, 0, 7)
	wait(t, s, true)
	f.take()
	now = now.AddDate(0, 0, 2)
	wait(t, s, true)
	if asked := f.take(); len(asked) != 1 || !strings.HasPrefix(asked[0], "2026-12-01") {
		t.Fatalf("settled months asked again: %v", asked)
	}
	info, err := os.Stat(filepath.Join(dir, sub, "2026-11.json"))
	if err != nil {
		t.Fatal(err)
	}
	if os.PathSeparator == '/' && info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}
}

func TestCostErrors(t *testing.T) {
	f := &fakeBackend{resources: testResources(), costErr: func(string) error { return server.Errf(http.StatusForbidden, "no access") }}
	v := wait(t, NewService(f, nil, t.TempDir()), false)
	if asked := f.take(); len(asked) != 1 {
		t.Errorf("a refused login was tried %d times", len(asked))
	}
	if row(v.Kinds, kindPostgres).Count != 2 || v.Error != "" {
		t.Errorf("the resources are not shown without costs: %+v", v)
	}
	for _, m := range v.Months {
		if m.State != "error" || !strings.Contains(m.Error, "Cost Management Reader") {
			t.Errorf("%+v", m)
		}
	}

	// One failing month does not hide the others.
	bad := time.Now().UTC().Format("2006-01")
	f = &fakeBackend{resources: testResources(), costErr: func(m string) error {
		if m == bad {
			return server.Errf(http.StatusBadGateway, "try later")
		}
		return nil
	}}
	v = wait(t, NewService(f, nil, t.TempDir()), false)
	if v.Months[6].State != "error" || v.Months[5].State != "ok" || len(f.take()) != 7 {
		t.Errorf("%+v", v.Months)
	}
}

func TestAPI(t *testing.T) {
	f := &fakeBackend{resources: testResources()}
	s := NewService(f, nil, t.TempDir())
	srv := NewServer(s, []string{"127.0.0.1"})
	call := func(method, path string, header bool) (int, string) {
		r := httptest.NewRequest(method, "http://127.0.0.1"+path, nil)
		if header {
			r.Header.Set(APIHeader, "1")
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	if code, _ := call("GET", "/api/subscriptions", false); code != http.StatusForbidden {
		t.Errorf("without the header: %d", code)
	}
	if code, _ := call("GET", "/api/inventory?subscription=../../x", true); code != http.StatusBadRequest {
		t.Errorf("a path as subscription: %d", code)
	}
	pg := "/api/usage?subscription=" + sub + "&id=" + rg + "Microsoft.DBforPostgreSQL/flexibleServers/"
	if code, _ := call("GET", pg+"pg1", true); code != http.StatusNotFound {
		t.Errorf("usage before the inventory: %d", code)
	}
	wait(t, s, false)
	for _, id := range []string{"pg1", "pg1"} {
		code, body := call("GET", pg+id, true)
		var u Usage
		if err := json.Unmarshal([]byte(body), &u); code != 200 || err != nil || len(u.Metrics) != 4 || *u.Metrics[0].Average != 5 || u.Metrics[3].Average != nil {
			t.Errorf("%d %s", code, body)
		}
	}
	if f.metrics != 1 {
		t.Errorf("metrics read %d times", f.metrics)
	}
	if code, _ := call("GET", pg+"other", true); code != http.StatusNotFound || f.metrics != 1 {
		t.Errorf("usage of an unlisted server: %d", code)
	}
	var u Usage
	code, body := call("GET", "/api/usage?subscription="+sub+"&id="+rg+"Microsoft.ContainerService/managedClusters/aks", true)
	if err := json.Unmarshal([]byte(body), &u); code != 200 || err != nil || len(u.Metrics) != 0 || *u.Pools["apps"].Nodes.Average != 2.5 {
		t.Errorf("usage of a cluster: %d %s", code, body)
	}
	for _, m := range []string{"POST", "PUT", "DELETE"} {
		if code, _ := call(m, "/api/inventory?subscription="+sub, true); code < 400 {
			t.Errorf("%s is accepted: %d", m, code)
		}
	}
}

// ---- kubectl --------------------------------------------------------------

type fakeRunner struct {
	mu   sync.Mutex
	cmds []string
}

func (f *fakeRunner) Run(cmd []string, _ string, _ time.Duration) run.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, strings.Join(cmd, " "))
	if cmd[2] == "down" {
		return run.Result{Code: 1, Stderr: "warning\nUnable to connect to the server"}
	}
	return run.Result{Stdout: `{"items":[
		{"spec":{"csi":{"driver":"disk.csi.azure.com","volumeHandle":"/Subscriptions/X/disks/A"},"claimRef":{"name":"c","namespace":"n"}},"status":{"phase":"Bound"}},
		{"spec":{"csi":{"driver":"file.csi.azure.com","volumeHandle":"rg#account#share"}}},
		{"spec":{"azureDisk":{"diskURI":"/subscriptions/x/disks/b"}},"status":{"phase":"Available"}}]}`}
}
func (f *fakeRunner) Stream([]string, string, func(string), func(run.Process)) int { return 1 }

func TestVolumes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "palamar.yaml")
	yaml := "products:\n  shop:\n    environments:\n      test: {kube_context: ctx}\n      stage: {kube_context: ctx}\n      dr: {kube_context: down}\n      dev: {vault: kv-dev-01}\n"
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	store := shared.NewStore(path)
	r := &fakeRunner{}
	k := &Kube{Runner: r, Contexts: func() []string { return Contexts(store) }}
	v, notes := k.Volumes()
	if len(v) != 2 || v["/subscriptions/x/disks/a"] != (Volume{"c", "n", "Bound", "ctx"}) || v["/subscriptions/x/disks/b"].Phase != "Available" {
		t.Errorf("%+v", v)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "Cluster down") || !strings.HasSuffix(notes[0], "Unable to connect to the server") {
		t.Errorf("%q", notes)
	}
	if len(r.cmds) != 2 {
		t.Errorf("each context is asked once: %v", r.cmds)
	}
	for _, c := range r.cmds {
		if !strings.HasSuffix(c, " get pv -o json") {
			t.Errorf("ran %q", c)
		}
	}
}
