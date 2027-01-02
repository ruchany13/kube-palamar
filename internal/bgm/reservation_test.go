package bgm

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/server"
)

const order = "/providers/microsoft.capacity/reservationorders/"

func TestReservationRequests(t *testing.T) {
	a, f, _ := client(t,
		reply{status: 200, body: `{"nextLink":"https://management.azure.com/providers/Microsoft.Capacity/reservations?page=2","value":[
			{"id":"/providers/microsoft.capacity/reservationOrders/A1/reservations/r1","sku":{"name":"Standard_D1"},"properties":{"displayName":"nodes",
			"reservedResourceType":"VirtualMachines","quantity":2,"expiryDate":"2027-05-31","renew":true,"provisioningState":"Succeeded","appliedScopeType":"Shared",
			"utilization":{"trend":"UP","aggregates":[{"grain":1,"grainUnit":"days","value":10,"valueUnit":"percentage"},{"grain":30,"grainUnit":"days","value":61.4,"valueUnit":"percentage"}]}}}]}`},
		reply{status: 200, body: `{"value":[{"id":"/providers/microsoft.capacity/reservationOrders/a2/reservations/r1","properties":{}}]}`})
	got, err := a.Reservations(context.Background())
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if r := got[0]; r.Order != order+"a1" || r.Covers != "VirtualMachines Standard_D1" || r.Quantity != 2 || !r.Renews || r.Expires != "2027-05-31" || r.Used[30] != 61.4 {
		t.Errorf("%+v", r)
	}
	if !strings.HasPrefix(f.got[0], "GET https://management.azure.com/providers/Microsoft.Capacity/reservations?") {
		t.Error(f.got[0])
	}

	a, f, _ = client(t, reply{status: 200, body: `{"properties":{"columns":[{"name":"Cost"},{"name":"ResourceId"},{"name":"Product"},{"name":"Currency"}],
		"rows":[[1,"/providers/Microsoft.Capacity/reservationOrders/A1","VM, 3 Years","EUR"],[1,"/subscriptions/x/a","Disk","EUR"]]}}`})
	products, err := a.Products(context.Background(), sub, day("2026-11-01"), day("2026-11-30"))
	if err != nil || len(products) != 1 || products[order+"a1"] != "VM, 3 Years" {
		t.Fatalf("%v %v", products, err)
	}
	if g := f.bodies[0]["dataset"].(map[string]any)["grouping"].([]any); g[1].(map[string]any)["name"] != "Product" {
		t.Error(g)
	}
}

func TestReservations(t *testing.T) {
	charge := func(ids ...string) (out []CostRow) {
		for _, id := range ids {
			out = append(out, CostRow{ID: order + id, Type: typeReservation, Cost: 40})
		}
		return out
	}
	vm := "Reserved VM Instance, Standard_D4as_v5, DE West Central, 3 Years"
	f := &fakeBackend{charges: charge("a1", "a2"), products: map[string]string{order + "a1": vm, order + "a2": "Something new"},
		reservations: []Reservation{
			{Order: order + "a1", State: "Split", Quantity: 3, Used: map[int]float64{30: 0}},
			{Order: order + "a1", State: "Succeeded", Name: "x", Quantity: 1, Expires: "2027-05-31", Used: map[int]float64{30: 100}},
			{Order: order + "a1", State: "Succeeded", Name: "y", Quantity: 3, Expires: "2027-05-31", Used: map[int]float64{30: 60}},
			{Order: order + "other", Quantity: 9},
		}}
	dir := t.TempDir()
	v := wait(t, NewService(f, nil, dir), false)
	it := find(v.Items, "Reserved VM Instance, Standard_D4as_v5")
	if it == nil || it.Location != "DE West Central" {
		t.Fatalf("%+v", v.Items)
	}
	got := map[string]string{}
	for _, d := range it.Details {
		got[d.Name] = d.Value
	}
	if got["Term"] != "3 Years" || got["Quantity"] != "4" || got["Expires"] != "2027-05-31" || got["Used, 30 days"] != "70%" || got["Used, 7 days"] != "" || got["State"] != "" {
		t.Errorf("%v", got)
	}
	k := row(v.Kinds, kindReservation)
	if find(v.Items, "Something new") == nil || k.Count != 2 || k.Info == "" || !strings.Contains(k.Warning, "1 of 2") {
		t.Errorf("%+v", k)
	}

	// What an order covers is read once; a login without the role gets a warning, not an error.
	f.reservations, f.reservationErr = nil, server.Errf(http.StatusForbidden, "The client 'me@example.com' does not have authorization")
	v = wait(t, NewService(f, nil, dir), false)
	k = row(v.Kinds, kindReservation)
	if len(f.productsAsked) != 1 || find(v.Items, "Reserved VM Instance, Standard_D4as_v5") == nil || v.Error != "" {
		t.Errorf("asked %v", f.productsAsked)
	}
	if !strings.Contains(k.Warning, "Reservations Reader") || strings.Contains(k.Warning, "me@example.com") {
		t.Error(k.Warning)
	}
	info, err := os.Stat(filepath.Join(dir, sub, "reservations.json"))
	if err != nil || os.PathSeparator == '/' && info.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", info, err)
	}

	// The names fail as well: the orders keep their IDs, and the reason is there.
	f.productErr = server.Errf(http.StatusBadGateway, "try later")
	v = wait(t, NewService(f, nil, t.TempDir()), false)
	if k = row(v.Kinds, kindReservation); find(v.Items, "a1") == nil || !strings.Contains(k.Warning, "try later") {
		t.Errorf("%+v", k)
	}

	// Without an order nothing is asked.
	f = &fakeBackend{reservationErr: server.Errf(http.StatusForbidden, "no")}
	if v = wait(t, NewService(f, nil, t.TempDir()), false); len(f.productsAsked) != 0 || row(v.Kinds, kindReservation).Key != "" {
		t.Errorf("asked %v", f.productsAsked)
	}
}
