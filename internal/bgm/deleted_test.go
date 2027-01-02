package bgm

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDeletionsAreFoundOnceAndKept(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	id := func(s string) string { return strings.ToLower(s) }
	pg0, pvc, set, osDisk := id(rg+"Microsoft.DBforPostgreSQL/flexibleServers/pg0"), id(node+"Microsoft.Compute/disks/pvc-gone"),
		id(node+"Microsoft.Compute/virtualMachineScaleSets/aks-apps-2-vmss"), id(node+"Microsoft.Compute/disks/aks-apps-2aks-apps-2-os__1_a")
	f := &fakeBackend{resources: testResources(), charges: []CostRow{{pg0, "", 1}, {pvc, "", 1}, {set, "", 1}, {osDisk, "", 1}, {"", "x.y/z", 1}},
		recent: map[string]time.Time{pvc: day("2026-12-01")}, deleted: map[string]time.Time{set: day("2026-11-06")}}
	open := func() *Service {
		s := NewService(f, nil, dir)
		s.now = func() time.Time { return now }
		return s
	}
	dates := func(v View) map[string]string {
		out := map[string]string{}
		add := func(name string, at *time.Time) {
			if at != nil {
				out[name] = at.Format("2006-01-02")
			}
		}
		for _, i := range v.Items {
			add(i.Name, i.Deleted)
			for _, p := range i.Parts {
				add(p.Name, p.Deleted)
			}
		}
		return out
	}
	asked := func() []string { a := f.deletedAsked; f.deletedAsked = nil; slices.Sort(a); return a }
	want := map[string]string{"pvc-gone": "2026-12-01", "aks-apps-2-vmss": "2026-11-06"}

	// The disks of nodes are never asked for one by one, and neither is what has its answer.
	if got := dates(wait(t, open(), false)); !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	if a := asked(); !reflect.DeepEqual(a, []string{"aks-apps-2-vmss", "pg0"}) {
		t.Errorf("asked %v", a)
	}
	// Azure forgets, the file does not. What has no answer is asked again for a day.
	f.recent, f.deleted = nil, nil
	if got := dates(wait(t, open(), false)); !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	if a := asked(); !reflect.DeepEqual(a, []string{"pg0"}) {
		t.Errorf("asked %v", a)
	}
	now = now.Add(25 * time.Hour)
	wait(t, open(), false)
	if a := asked(); len(a) != 0 {
		t.Errorf("asked %v", a)
	}
	// It exists again: the old date must not come back with the next deletion.
	f.resources = append(f.resources, Resource{ID: set, Name: "aks-apps-2-vmss", Type: typeScaleSet, ResourceGroup: "mc_rg_aks"})
	if got := dates(wait(t, open(), false)); got["aks-apps-2-vmss"] != "" {
		t.Errorf("%v", got)
	}
	f.resources = f.resources[:len(f.resources)-1]
	// An error is not an answer: the question stays open, and the rest of the view is fine.
	f.deletedErr = errors.New("throttled")
	if v := wait(t, open(), false); v.Error != "" || len(v.Items) == 0 {
		t.Errorf("%+v", v)
	}
	asked()
	wait(t, open(), false)
	if a := asked(); !reflect.DeepEqual(a, []string{"aks-apps-2-vmss"}) {
		t.Errorf("asked %v", a)
	}
}

func TestDeletedReadsTheActivityLog(t *testing.T) {
	e := func(at, op, status string) string {
		return `{"eventTimestamp":"` + at + `","operationName":{"value":"` + op + `"},"status":{"value":"` + status + `"}}`
	}
	a, f, _ := client(t, reply{status: 200, body: `{"value":[` + strings.Join([]string{
		e("2026-11-09T10:00:00Z", "Microsoft.DBforPostgreSQL/flexibleServers/firewallRules/delete", "Succeeded"),
		e("2026-11-07T10:00:00Z", "Microsoft.DBforPostgreSQL/flexibleServers/delete", "Failed"),
		e("2026-11-06T10:00:00Z", "Microsoft.DBforPostgreSQL/flexibleServers/delete", "Succeeded"),
		e("2026-11-05T10:00:00Z", "Microsoft.DBforPostgreSQL/flexibleServers/write", "Succeeded")}, ",") + `]}`},
		reply{status: 200, body: `{"data":[{"id":"/a","at":"2026-12-01T00:00:00Z"},{"id":"/a","at":"2026-12-02T00:00:00Z"}]}`})
	at, err := a.Deleted(t.Context(), strings.ToLower(rg+"Microsoft.DBforPostgreSQL/flexibleServers/pg0"), day("2026-09-10"), day("2026-12-01"))
	if err != nil || at.Format("2006-01-02") != "2026-11-06" {
		t.Errorf("%v %v", at, err)
	}
	if !strings.HasPrefix(f.got[0], "GET ") || !strings.Contains(f.got[0], "resourceUri") {
		t.Errorf("asked %q", f.got[0])
	}
	all, err := a.Deletions(t.Context(), sub)
	if err != nil || all["/a"] != day("2026-12-02") {
		t.Errorf("%v %v", all, err)
	}
	// An order is in no subscription and has no log.
	if at, err := a.Deleted(t.Context(), "/providers/microsoft.capacity/reservationorders/x", day("2026-09-10"), day("2026-12-01")); err != nil || !at.IsZero() {
		t.Errorf("%v %v", at, err)
	}
}

func TestExcelSaysWhenAResourceWent(t *testing.T) {
	gone := testItem("redis", "old", false, 9, 9, 9, 0, 0, 0, 0)
	at := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	gone.Deleted = &at
	s := book(t, testView(sub, "USD", testItem("redis", "cache", true, 1, 1, 1, 1, 1, 1, 1), gone), 6, "Resources")
	found := 0
	for _, r := range s.rows {
		if len(r) > 4 && r[1] == "old" {
			found++
			if n := len(r); r[n-4] != "Aug 2026" || r[n-3] != "2026-11-06" {
				t.Errorf("%v", r)
			}
		}
		if len(r) > 4 && r[1] == "cache" && r[len(r)-4] != "" {
			t.Errorf("%v", r)
		}
	}
	if found != 1 {
		t.Errorf("%d rows", found)
	}
}
