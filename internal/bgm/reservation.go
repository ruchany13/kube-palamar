package bgm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/keyvault"
	"github.com/ruchany13/kube-palamar/internal/core/server"
)

// A reservation order is billed to a subscription but lives in the tenant, so Resource Graph does not list
// it. What it covers is in the costs, which everyone with costs can read. How many, until when and how much
// of it is used needs a role on the reservations themselves.

const (
	kindReservation = "reservation"
	typeReservation = "microsoft.capacity/reservationorders"

	reservationInfo = "A reservation is charged to one subscription, but its discount may be used by another one in the tenant."
	reservationRole = "ask for the Reservations Reader role in the tenant, or Reader on the reservation order."
)

// Reservation is one reservation of an order; an order has several after it was split.
type Reservation struct {
	Order    string // ID of the order, lowercase
	Name     string
	Covers   string // resource type and size, for an order the costs do not describe
	Quantity int
	Expires  string // 2027-05-31
	Renews   bool
	State    string
	Scope    string          // Shared, Single, ManagementGroup
	Used     map[int]float64 // days (1, 7, 30) -> percent
}

func orderID(id string) string {
	id = strings.ToLower(id)
	const prefix = "/providers/" + typeReservation + "/"
	if !strings.HasPrefix(id, prefix) {
		return ""
	}
	name, _, _ := strings.Cut(id[len(prefix):], "/")
	if name == "" {
		return ""
	}
	return prefix + name
}

// Reservations lists what the login may read, which may be nothing or only some of the orders.
func (a *Azure) Reservations(ctx context.Context) ([]Reservation, error) {
	out := []Reservation{}
	next := "/providers/Microsoft.Capacity/reservations?api-version=2022-11-01"
	for next != "" {
		var page struct {
			Value []struct {
				ID  string `json:"id"`
				SKU struct {
					Name string `json:"name"`
				} `json:"sku"`
				Properties struct {
					Name        string `json:"displayName"`
					Type        string `json:"reservedResourceType"`
					Quantity    int    `json:"quantity"`
					Expires     string `json:"expiryDate"`
					Renews      bool   `json:"renew"`
					State       string `json:"provisioningState"`
					Scope       string `json:"appliedScopeType"`
					Utilization struct {
						Aggregates []struct {
							Grain float64 `json:"grain"`
							Unit  string  `json:"grainUnit"`
							Value float64 `json:"value"`
						} `json:"aggregates"`
					} `json:"utilization"`
				} `json:"properties"`
			} `json:"value"`
			NextLink string `json:"nextLink"`
		}
		if err := a.call(ctx, http.MethodGet, next, nil, &page); err != nil {
			return nil, err
		}
		for _, v := range page.Value {
			order := orderID(v.ID)
			if order == "" {
				continue
			}
			p := v.Properties
			r := Reservation{Order: order, Name: p.Name, Covers: strings.TrimSpace(p.Type + " " + v.SKU.Name), Quantity: p.Quantity,
				Expires: p.Expires, Renews: p.Renews, State: p.State, Scope: p.Scope, Used: map[int]float64{}}
			for _, u := range p.Utilization.Aggregates {
				if strings.EqualFold(u.Unit, "days") {
					r.Used[int(u.Grain)] = u.Value
				}
			}
			out = append(out, r)
		}
		next = page.NextLink
	}
	return out, nil
}

// Products is what the reservation orders charged in a period are for, by order ID, in the words of the bill:
// "Reserved VM Instance, Standard_D4as_v5, DE West Central, 3 Years".
func (a *Azure) Products(ctx context.Context, subscription string, first, last time.Time) (map[string]string, error) {
	month, err := a.costs(ctx, subscription, first, last, "Product")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, r := range month.Rows {
		id := orderID(r.ID)
		switch {
		case id == "" || r.Type == "" || out[id] == r.Type:
		case out[id] == "":
			out[id] = r.Type
		default:
			out[id] += " + " + r.Type
		}
	}
	return out, nil
}

// The product of an order never changes, so it is read once and kept with the costs.
func (c cache) productsPath(subscription string) string {
	return filepath.Join(c.dir, url.PathEscape(subscription), "reservations.json")
}

func (c cache) loadProducts(subscription string) map[string]string {
	out := map[string]string{}
	if c.dir == "" {
		return out
	}
	if data, err := os.ReadFile(c.productsPath(subscription)); err == nil {
		if json.Unmarshal(data, &out) != nil || out == nil {
			return map[string]string{}
		}
	}
	return out
}

func (c cache) saveProducts(subscription string, products map[string]string) error {
	if c.dir == "" {
		return nil
	}
	data, err := json.Marshal(products)
	if err != nil {
		return err
	}
	return writeFile(c.productsPath(subscription), data)
}

// reservations is what a scan knows about the orders in its costs.
type reservations struct {
	products map[string]string
	orders   map[string][]Reservation
	warning  string
}

const (
	reservationTimeout = 3 * time.Minute // the page waits for it, and the costs are already there
	productQueries     = 2               // per scan, out of the quota for costs
)

// readReservations describes the orders in the costs of a scan. Whatever cannot be read becomes a warning.
func (s *Service) readReservations(ctx context.Context, sc *scan, subscription string) {
	sc.mu.Lock()
	months := make([]map[string]bool, len(sc.costs)) // the orders charged in each month
	charged := map[string]bool{}
	for i, m := range sc.costs {
		months[i] = map[string]bool{}
		if m == nil {
			continue
		}
		for _, r := range m.Rows {
			if id := orderID(r.ID); id != "" {
				months[i][id], charged[id] = true, true
			}
		}
	}
	sc.mu.Unlock()
	if len(charged) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, reservationTimeout)
	defer cancel()
	res := &reservations{orders: map[string][]Reservation{}}
	var warnings []string

	// The role first: it does not use the quota for costs.
	list, err := s.backend.Reservations(ctx)
	for _, r := range list {
		if charged[r.Order] {
			res.orders[r.Order] = append(res.orders[r.Order], r)
		}
	}
	const what = "Quantity, expiry, renewal and usage"
	missing := len(charged) - len(res.orders)
	switch {
	case err != nil && server.StatusOf(keyvault.HTTPError(err), 0) == http.StatusForbidden:
		warnings = append(warnings, what+" are not shown: your login may not read reservations. To see them, "+reservationRole)
	case err != nil:
		warnings = append(warnings, what+" could not be read: "+message(err))
	case missing > 0:
		warnings = append(warnings, fmt.Sprintf("%s are not shown for %d of %d: your login may not read them. To see them, %s", what, missing, len(charged), reservationRole))
	}

	res.products = s.cache.loadProducts(subscription)
	for q := 0; q < productQueries; q++ {
		// The month with the most orders that are still unknown, the newest of equals.
		best, most := -1, 0
		for i, orders := range months {
			n := 0
			for id := range orders {
				if res.products[id] == "" {
					n++
				}
			}
			if n > 0 && n >= most {
				best, most = i, n
			}
		}
		if best < 0 {
			break
		}
		last := sc.first[best].AddDate(0, 1, -1)
		if now := s.now().UTC(); last.After(now) {
			last = now
		}
		var found map[string]string
		done, err := s.turn(ctx)
		if err == nil {
			found, err = s.backend.Products(ctx, subscription, sc.first[best], last)
			done()
		}
		if err != nil {
			msg := message(err)
			if errors.Is(err, context.DeadlineExceeded) {
				msg = "Azure took too long."
			}
			warnings = append(warnings, "What they cover could not be read: "+msg)
			break
		}
		for id, p := range found {
			res.products[id] = p
		}
		months[best] = nil // not asked twice for an order it does not name
		if err := s.cache.saveProducts(subscription, res.products); err != nil {
			fmt.Fprintf(os.Stderr, "bgm: the names of reservations are not kept: %v\n", err)
		}
	}
	res.warning = strings.Join(warnings, " ")
	sc.mu.Lock()
	sc.reservations = res
	sc.mu.Unlock()
}

var termRE = regexp.MustCompile(`^\d+ Years?$`)

// product takes the bill's words apart. Without the usual ending all of it is what the order covers.
func product(p string) (covers, region, term string) {
	parts := strings.Split(p, ", ")
	if n := len(parts); n >= 3 && termRE.MatchString(parts[n-1]) && !strings.Contains(p, " + ") {
		return strings.Join(parts[:n-2], ", "), parts[n-2], parts[n-1]
	}
	return p, "", ""
}

// describe fills in the reservation orders among the items.
func (r *reservations) describe(v *View) {
	for i := range v.Kinds {
		if v.Kinds[i].Key == kindReservation {
			v.Kinds[i].Info = reservationInfo
			if r != nil {
				v.Kinds[i].Warning = r.warning
			}
		}
	}
	if r == nil {
		return
	}
	for _, it := range v.Items {
		id := orderID(it.ID)
		if it.Kind != kindReservation || id == "" {
			continue
		}
		covers, region, term := product(r.products[id])
		list := current(r.orders[id])
		if covers == "" && len(list) > 0 {
			covers = list[0].Covers
		}
		if covers != "" {
			it.Name = covers
		}
		it.Location = region
		it.detail("Term", term)
		if len(list) == 0 {
			continue
		}
		quantity := 0
		join := func(f func(Reservation) string) string {
			seen, out := map[string]bool{}, []string{}
			for _, x := range list {
				if s := f(x); s != "" && !seen[s] {
					seen[s] = true
					out = append(out, s)
				}
			}
			sort.Strings(out)
			return strings.Join(out, ", ")
		}
		for _, x := range list {
			quantity += x.Quantity
		}
		it.detail("Reservation", join(func(x Reservation) string { return x.Name }))
		if quantity > 0 {
			it.detail("Quantity", fmt.Sprint(quantity))
		}
		it.detail("Expires", join(func(x Reservation) string { return x.Expires }))
		it.detail("Renews", join(func(x Reservation) string {
			if x.Renews {
				return "yes"
			}
			return "no"
		}))
		it.detail("Used, 7 days", used(list, 7))
		it.detail("Used, 30 days", used(list, 30))
		it.detail("Applies to", join(func(x Reservation) string { return x.Scope }))
		it.detail("State", join(func(x Reservation) string {
			if x.State == "Succeeded" {
				return ""
			}
			return x.State
		}))
	}
}

// current leaves out what a split, a merge or a return replaced, unless nothing else is left.
func current(list []Reservation) []Reservation {
	var out []Reservation
	for _, r := range list {
		switch r.State {
		case "Split", "Merged", "Cancelled", "Failed":
		default:
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return list
	}
	return out
}

// used is the share of an order that was used, or "" unless Azure says it for all of its reservations.
func used(list []Reservation, days int) string {
	sum, n := 0.0, 0
	for _, r := range list {
		v, ok := r.Used[days]
		if !ok {
			return ""
		}
		q := max(r.Quantity, 1)
		sum += v * float64(q)
		n += q
	}
	return fmt.Sprintf("%.0f%%", sum/float64(n))
}
