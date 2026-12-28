package bgm

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A reservation is paid for on its own, and what it covers is charged at zero. That makes a cluster look cheap and
// the reservation dear. Azure's amortized cost is meant to solve it, but for some accounts it only leaves the
// reservations out. The bill does say how many hours of a reservation every resource used, also in another
// subscription than the one that pays, and how many were bought. That is enough to hand the price on. Every amount
// is moved, none is made: the total stays that of the bill.

const spreadInfo = "The price of a reservation is in the cost of the clusters and databases that used it. The amounts here were paid for, but nothing in the subscriptions shown used them."

// Covered is one row of what reservations did in a month: an order that was charged (Quantity is how many were
// bought) or a resource that used one (Quantity is hours).
type Covered struct {
	ID       string  `json:"id"`
	Meter    string  `json:"meter"` // "D4as v5"; the same for the order and what it covers
	Quantity float64 `json:"quantity"`
	Cost     float64 `json:"cost,omitempty"`
}

// Covered reads what reservations covered from the first to the last day (inclusive).
func (a *Azure) Covered(ctx context.Context, subscription string, first, last time.Time) ([]Covered, error) {
	dimension := func(name string) map[string]string { return map[string]string{"type": "Dimension", "name": name} }
	sum := func(name string) map[string]string { return map[string]string{"name": name, "function": "Sum"} }
	body := map[string]any{
		"type": "ActualCost", "timeframe": "Custom",
		"timePeriod": map[string]string{"from": first.Format("2006-01-02") + "T00:00:00Z", "to": last.Format("2006-01-02") + "T23:59:59Z"},
		"dataset": map[string]any{
			"granularity": "None",
			"aggregation": map[string]any{"totalCost": sum("Cost"), "quantity": sum("UsageQuantity")},
			"grouping":    []any{dimension("ResourceId"), dimension("Meter")},
			"filter":      map[string]any{"dimensions": map[string]any{"name": "PricingModel", "operator": "In", "values": []string{"Reservation"}}},
		},
	}
	out := []Covered{}
	next := "/subscriptions/" + url.PathEscape(subscription) + "/providers/Microsoft.CostManagement/query?api-version=2023-03-01&$top=5000"
	for next != "" {
		var page struct {
			Properties struct {
				NextLink string `json:"nextLink"`
				Columns  []struct {
					Name string `json:"name"`
				} `json:"columns"`
				Rows [][]any `json:"rows"`
			} `json:"properties"`
		}
		if err := a.call(ctx, http.MethodPost, next, body, &page); err != nil {
			return nil, err
		}
		col := map[string]int{}
		for i, c := range page.Properties.Columns {
			col[strings.ToLower(c.Name)] = i
		}
		at := func(names ...string) int {
			for _, n := range names {
				if i, ok := col[n]; ok {
					return i
				}
			}
			return -1
		}
		id, meter, quantity, cost := at("resourceid"), at("meter"), at("usagequantity", "quantity"), at("cost", "totalcost")
		for _, row := range page.Properties.Rows {
			if min(id, meter, quantity, cost) < 0 || max(id, meter, quantity, cost) >= len(row) {
				return nil, fmt.Errorf("Cost Management answered with an incomplete row")
			}
			c := Covered{}
			c.ID, _ = row[id].(string)
			c.Meter, _ = row[meter].(string)
			var okQ, okC bool
			c.Quantity, okQ = row[quantity].(float64)
			c.Cost, okC = row[cost].(float64)
			if !okQ || !okC {
				return nil, fmt.Errorf("Cost Management answered with a cost that is not a number")
			}
			c.ID = strings.ToLower(c.ID)
			out = append(out, c)
		}
		next = page.Properties.NextLink
	}
	return out, nil
}

type savedCovered struct {
	Fetched time.Time `json:"fetched"`
	Rows    []Covered `json:"rows"`
}

func (c cache) coveredPath(subscription string, first time.Time) string {
	return filepath.Join(c.dir, subscription, first.Format("2006-01")+".covered.json")
}

func (c cache) loadCovered(subscription string, first time.Time) *savedCovered {
	if c.dir == "" {
		return nil
	}
	data, err := os.ReadFile(c.coveredPath(subscription, first))
	if err != nil {
		return nil
	}
	var m savedCovered
	if json.Unmarshal(data, &m) != nil || m.Fetched.IsZero() {
		return nil
	}
	return &m
}

func (c cache) saveCovered(subscription string, first time.Time, m savedCovered) error {
	if c.dir == "" {
		return nil
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return writeFile(c.coveredPath(subscription, first), data)
}

// readCovered reads the months of a scan, the newest first. When neither the last finished month nor the current one
// has anything and no order was charged, the subscription has no reservations and the rest is not asked for.
func (s *Service) readCovered(ctx context.Context, sc *scan, subscription string, refresh bool) {
	n := len(sc.first)
	orders := false
	sc.mu.Lock()
	failed := sc.costs[n-2] == nil // the costs could not be read: neither can this
	for _, m := range sc.costs {
		if m == nil {
			continue
		}
		for _, r := range m.Rows {
			orders = orders || orderID(r.ID) != ""
		}
	}
	sc.mu.Unlock()
	if failed {
		return
	}
	out := make([][]Covered, n)
	problem := ""
	for k := range n {
		i := n - 1 - k
		if k < 2 {
			i = n - 2 + k
		}
		if k == 2 && !orders && len(out[n-1])+len(out[n-2]) == 0 {
			break
		}
		saved := s.cache.loadCovered(subscription, sc.first[i])
		if saved != nil {
			out[i] = saved.Rows
			if (&savedMonth{Fetched: saved.Fetched}).usable(sc.first[i], s.now(), refresh) {
				continue
			}
		}
		if problem != "" {
			if saved == nil {
				break
			}
			continue
		}
		last := sc.first[i].AddDate(0, 1, -1)
		if i == n-1 {
			last = s.now().UTC()
		}
		var rows []Covered
		done, err := s.turn(ctx)
		if err == nil {
			rows, err = s.backend.Covered(ctx, subscription, sc.first[i], last)
			done()
		}
		if err != nil {
			if saved == nil {
				problem = message(err)
			}
			continue
		}
		out[i] = rows
		if err := s.cache.saveCovered(subscription, sc.first[i], savedCovered{s.now().UTC(), rows}); err != nil {
			fmt.Fprintf(os.Stderr, "bgm: the use of reservations is not kept: %v\n", err)
		}
	}
	sc.mu.Lock()
	sc.covered, sc.coveredErr = out, problem
	sc.mu.Unlock()
}

// Reserved is what an order paid for and how much of it was used, per month of View.Months.
type Reserved struct {
	Meter string    `json:"meter"`
	Paid  []float64 `json:"paid"`
	// Bought and Used count all reservations of the same size, those of other orders included: Azure does not say
	// which of them a resource used. Used is an average over the month.
	Bought []float64 `json:"bought"`
	Used   []float64 `json:"used"`
}

var sizeRE = regexp.MustCompile(`^([A-Z]+)(\d+)([a-z-]*(?: v\d+)?)$`)

// family is what a reservation can be used for, and how much of it one unit takes. A reservation of a VM size also
// covers the other sizes of its series, by the number of their cores. "vCore" is the meter of every database service,
// so the service is part of the family.
func family(meter, what string) (string, float64) {
	if m := sizeRE.FindStringSubmatch(strings.TrimSpace(meter)); m != nil {
		size, _ := strconv.ParseFloat(m[2], 64)
		if size > 0 {
			return m[1] + "*" + m[3], size
		}
	}
	if strings.EqualFold(meter, "vCore") {
		what = strings.ToLower(what)
		for _, service := range []string{"postgresql", "mysql", "mariadb", "cosmos", "synapse", "sql"} {
			if strings.Contains(what, service) {
				return "vCore " + service, 1
			}
		}
	}
	return meter, 1
}

// hoursOf is how long a month can have been used: all of it, or up to yesterday, because usage arrives a day late.
func hoursOf(first, now time.Time) float64 {
	end := first.AddDate(0, 1, 0)
	if day := now.UTC().Truncate(24 * time.Hour); day.Before(end) {
		end = day
	}
	return max(end.Sub(first).Hours(), 24)
}

// spread hands the price of reservations on to what used them. v is a merged view whose items are its own.
func spread(v *View, now time.Time) {
	months := len(v.Months)
	if v.Loading || v.coveredErr != "" || len(v.covered) != months {
		return
	}
	for _, m := range v.Months {
		if m.State != "ok" {
			return // half of the months in one way and half in the other could not be compared
		}
	}
	type target struct {
		item *Item
		part *Part
	}
	byID := map[string]target{}
	orders := map[string]*Item{}
	for _, it := range v.Items {
		if id := orderID(it.ID); it.Kind == kindReservation && id != "" {
			orders[id] = it
			continue
		}
		byID[strings.ToLower(it.ID)] = target{item: it}
		for _, p := range it.Parts {
			byID[p.id] = target{it, p}
		}
	}
	if len(orders) == 0 {
		return
	}
	// An order paid up front is charged once for years: its price cannot be that of the month. One that is paid by the
	// month is recognised by its second charge.
	charges, firstCharge := map[string]int{}, map[string]int{}
	for m := range months {
		for _, c := range v.covered[m] {
			if id := orderID(c.ID); id != "" && c.Cost > 0 {
				if charges[id]++; charges[id] == 1 {
					firstCharge[id] = m
				}
			}
		}
	}
	kinds := map[string]*KindRow{}
	for i := range v.Kinds {
		kinds[v.Kinds[i].Key] = &v.Kinds[i]
		kinds[v.Kinds[i].Key].Reserved = make([]float64, months)
	}
	move := func(to target, m int, amount float64) {
		add := func(cost []float64, reserved *[]float64) {
			if *reserved == nil {
				*reserved = make([]float64, months)
			}
			cost[m] += amount
			(*reserved)[m] += amount
		}
		add(to.item.Cost, &to.item.Reserved)
		if to.part != nil {
			add(to.part.Cost, &to.part.Reserved)
		}
		k := kinds[to.item.Kind]
		add(k.Cost, &k.Reserved)
	}

	// pool is all that was bought and used of one meter. Azure does not say which order a resource used.
	type pool struct {
		family             string
		size               float64
		cost, bought, used float64
		fresh              bool // the first charge of one of its orders: it was not there all month
		orders             []Covered
		by                 map[string]float64 // hours by resource
		hours              float64            // that were paid for
		direct             float64            // of those, used by the same size
		other              float64            // and by another size of the series
		given              float64            // of cost
	}
	// series is what is left of the pools for the other sizes, in hours of one core.
	type series struct{ free, wanted float64 }
	for m := range months {
		first, err := time.Parse("2006-01", v.Months[m].Key)
		if err != nil {
			return
		}
		month := hoursOf(first, now)
		pools := map[string]*pool{}
		get := func(meter, what string) *pool {
			f, size := family(meter, what)
			key := f + "/" + meter
			if pools[key] == nil {
				pools[key] = &pool{family: f, size: size, by: map[string]float64{}}
			}
			return pools[key]
		}
		for _, c := range v.covered[m] {
			id := orderID(c.ID)
			if id == "" {
				p := get(c.Meter, c.ID)
				p.used += c.Quantity
				p.by[c.ID] += c.Quantity
				continue
			}
			it := orders[id]
			if it == nil || charges[id] < 2 || c.Cost <= 0 || c.Quantity <= 0 {
				continue
			}
			p := get(c.Meter, it.Name)
			p.cost += c.Cost
			p.bought += c.Quantity
			p.fresh = p.fresh || firstCharge[id] == m && m > 0
			p.orders = append(p.orders, c)
		}
		// give returns what was handed on: nothing when the resource is not in these subscriptions.
		give := func(id string, amount float64) float64 {
			to, ok := byID[id]
			for parent := id; !ok && parent != ""; {
				parent = parentID(parent)
				to, ok = byID[parent]
			}
			if !ok || amount == 0 {
				return 0
			}
			move(to, m, amount)
			return amount
		}
		// First every size pays for its own, then what is left covers the other sizes of the series.
		rest := map[string]*series{}
		for _, p := range pools {
			p.hours = p.bought * month
			if p.fresh && p.used > 0 {
				p.hours = min(p.hours, p.used) // when it was bought is not known, so nothing is called unused
			}
			p.direct = min(p.used, p.hours)
			if rest[p.family] == nil {
				rest[p.family] = &series{}
			}
			rest[p.family].free += (p.hours - p.direct) * p.size
			rest[p.family].wanted += (p.used - p.direct) * p.size
		}
		price := map[string]float64{} // of what other sizes took, by family
		for _, p := range pools {
			if p.cost <= 0 {
				continue
			}
			r := rest[p.family]
			if r.free > 0 {
				p.other = (p.hours - p.direct) * min(1, r.wanted/r.free)
			}
			price[p.family] += p.cost * p.other / p.hours
		}
		taken := map[string]float64{} // of price, what could be handed on
		for _, p := range pools {
			for id, used := range p.by {
				part := used / p.used
				if p.hours > 0 {
					p.given += give(id, p.cost*p.direct/p.hours*part)
				}
				if r := rest[p.family]; r.wanted > 0 {
					taken[p.family] += give(id, price[p.family]*(p.used-p.direct)*p.size/r.wanted*part)
				}
			}
		}
		for _, p := range pools {
			if p.cost <= 0 {
				continue
			}
			if price[p.family] > 0 {
				p.given += taken[p.family] * (p.cost * p.other / p.hours) / price[p.family]
			}
			for _, c := range p.orders {
				it := orders[orderID(c.ID)]
				if it.Reservation == nil {
					it.Reservation = &Reserved{Paid: append([]float64{}, it.Cost...), Bought: make([]float64, months), Used: make([]float64, months)}
				}
				share := (p.direct + p.other) / p.hours
				it.Reservation.Meter = c.Meter
				it.Reservation.Bought[m], it.Reservation.Used[m] = p.bought, p.bought*share
				given := p.given * c.Cost / p.cost
				if left := it.Cost[m] - given; math.Abs(left) < 1e-9 {
					given = it.Cost[m]
				}
				it.Cost[m] -= given
				kinds[kindReservation].Cost[m] -= given
			}
		}
	}
	for i := range v.Kinds {
		if total(v.Kinds[i].Reserved) == 0 {
			v.Kinds[i].Reserved = nil
		}
	}
	if k := kinds[kindReservation]; k != nil {
		k.Label, k.Info = "Unused reservations", spreadInfo
	}
	v.Spread = true
}
