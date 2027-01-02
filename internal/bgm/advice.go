package bgm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/i18n"
)

// What could be done to pay less. The rules are pure: they turn a View, the usage of 30 days and the list prices into
// recommendations, and change nothing anywhere. They run in the order in which someone would act: waste goes first, then
// pools move to reservations that are paid for and idle, then what is too large gets smaller, and only what is left
// after all of that is worth a new reservation. Each step sees what the ones before it took, so no saving counts twice.

// The thresholds of the rules.
const (
	cpuRoom      = 70.0 // percent the busiest node may reach after a change
	memoryRoom   = 75.0
	burstCPU     = 20.0 // percent a burstable size can keep up all the time, roughly
	minPoolNodes = 2    // fewer nodes are never advised
	systemCores  = 4    // a system pool does not get smaller machines than this
	minMachines  = 0.5  // less than half a machine is the noise of an autoscaler
	minSaving    = 1.0  // per month; less is not worth reading

	idleDiskDays = 7 // a disk that was detached since then may be moving to another node

	steadyMonths = 3 // a reservation needs this many finished months of use
	growthFactor = 1.3
	growthAmount = 10.0 // per month

	largeStorage = 256  // GiB
	emptyStorage = 20.0 // percent used at most

	monthHours = 730.0
)

// The rules. The names are part of the API.
const (
	ruleDisks     = "unattached-disks"
	ruleIPs       = "unused-ips"
	ruleStopped   = "stopped"
	ruleMatch     = "match-reservation"
	rulePool      = "node-pool-size"
	ruleServer    = "postgresql-size"
	ruleHA        = "postgresql-ha"
	ruleStorage   = "postgresql-storage"
	ruleReserve   = "new-reservation"
	ruleGrowth    = "growth"
	confHigh      = "high"
	confMedium    = "medium"
	confLow       = "low"  // a question: the data cannot tell
	confInfo      = "info" // nothing to save, only to know
	seriesPattern = `(\w+?) ?Series`
)

// Advice is what the recommendations page shows.
type Advice struct {
	Currency  string    `json:"currency"`
	Generated time.Time `json:"generated"`
	Month     string    `json:"month"` // the last finished one, 2026-11
	// Total is the saving per month of everything that can be done together, without what was hidden.
	Total        float64            `json:"total"`
	ByConfidence map[string]float64 `json:"by_confidence"`
	Items        []Recommendation   `json:"items"`
	// Notes say what was looked at and left out, Gaps what could not be read.
	Notes []string `json:"notes"`
	Gaps  []string `json:"gaps"`

	lang *i18n.Lang
}

// Recommendation is one thing to do. Its ID stays the same while it is about the same resources.
type Recommendation struct {
	ID        string           `json:"id"`
	Rule      string           `json:"rule"`
	Title     string           `json:"title"`
	Resources []AdviceResource `json:"resources"`
	// Amount is the saving per month; nil when there is none or it is not known, and Unknown says why.
	Amount     *float64 `json:"amount"`
	Unknown    string   `json:"unknown,omitempty"`
	Confidence string   `json:"confidence"`
	// Counted: the amount is in the total. InsteadOf is the recommendation it cannot be added to.
	Counted   bool   `json:"counted"`
	InsteadOf string `json:"instead_of,omitempty"`
	Hidden    bool   `json:"hidden"`

	Reason      string          `json:"reason"`
	Evidence    []Detail        `json:"evidence"`
	Calculation []string        `json:"calculation"`
	Check       []string        `json:"check"`
	Options     []AdviceOption  `json:"options,omitempty"` // of a reservation, by term
	Change      *ResourceChange `json:"change,omitempty"`
}

// AdviceResource is something a recommendation is about.
type AdviceResource struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"`
	Name         string   `json:"name"`
	Subscription string   `json:"subscription"`
	Detail       string   `json:"detail"`
	Cost         *float64 `json:"cost"` // of the last finished month
}

// AdviceOption is a term of a reservation.
type AdviceOption struct {
	Years  int     `json:"years"`
	Cost   float64 `json:"cost"`   // per month
	Amount float64 `json:"amount"` // saving per month
}

// ResourceChange is how the cost moved from one finished month to the next, and what the data says about why.
type ResourceChange struct {
	Before float64  `json:"before"`
	After  float64  `json:"after"`
	Text   string   `json:"text"`
	Causes []string `json:"causes"`
}

// Advice reads the usage and the prices and applies the rules. skip are the IDs the user does not want: they are
// returned as hidden, and the others are worked out as if they will not be done.
func (s *Service) Advice(ctx context.Context, subscriptions, skip []string, lang *i18n.Lang) (Advice, error) {
	v, err := s.Last(subscriptions)
	if err != nil {
		return Advice{}, err
	}
	usage, problems := s.usageOf(ctx, v)
	prices, missing := s.pricesOf(ctx, priceQueries(v))
	s.mu.Lock()
	all := len(s.names) > 0
	for id := range s.names {
		all = all && slices.Contains(subscriptions, id)
	}
	s.mu.Unlock()
	return advise(adviceInput{view: v, usage: usage, prices: prices, problems: append(problems, missing...), everything: all,
		skip: skip, name: s.name, now: s.now(), lang: lang}), nil
}

type adviceInput struct {
	view     View
	usage    map[string]Usage
	prices   map[PriceQuery]Price
	problems []string
	// everything: the view has all subscriptions of the login. Otherwise one that is not shown may use a reservation.
	everything bool
	skip       []string
	name       func(string) string
	now        time.Time
	lang       *i18n.Lang
}

// ---- sizes -----------------------------------------------------------------

// vmSize is what the name of a VM size says. Memory is per core, 0 when the name is not enough to know it.
type vmSize struct {
	letter, features, version string
	cores                     int
	memory                    float64
}

var vmSizeRE = regexp.MustCompile(`^(?:Standard_)?([A-Z]+)(\d+)([a-z]*)(?:[_ ](v\d+))?$`)

func parseSize(name string) (vmSize, bool) {
	m := vmSizeRE.FindStringSubmatch(strings.TrimSpace(name))
	if m == nil {
		return vmSize{}, false
	}
	cores, _ := strconv.Atoi(m[2])
	s := vmSize{letter: m[1], features: m[3], version: m[4], cores: cores}
	low := strings.Contains(s.features, "l")
	generation, _ := strconv.Atoi(strings.TrimPrefix(s.version, "v"))
	switch {
	case cores == 0 || strings.Contains(s.features, "t"):
	case s.letter == "D" && generation >= 3 && cores <= 96, s.letter == "B" && generation == 2:
		s.memory = 4
		if low {
			s.memory = 2
		}
	case s.letter == "E" && generation >= 3 && cores <= 48:
		s.memory = 8
	case s.letter == "F" && generation == 2 && cores <= 64:
		s.memory = 2
	}
	return s, cores > 0
}

func (s vmSize) arm() bool       { return strings.Contains(s.features, "p") }
func (s vmSize) burstable() bool { return s.letter == "B" }
func (s vmSize) localDisk() bool { return strings.Contains(s.features, "d") }

func (s vmSize) with(cores int) vmSize { s.cores = cores; return s }

// meter is the name on the bill, "D4as v5"; sku the one of Azure Resource Manager, "Standard_D4as_v5".
func (s vmSize) meter() string {
	return strings.TrimSpace(s.letter + strconv.Itoa(s.cores) + s.features + " " + s.version)
}
func (s vmSize) sku() string { return "Standard_" + strings.ReplaceAll(s.meter(), " ", "_") }

// series is what a reservation covers: the letters without the number of cores. PostgreSQL calls it "Ddsv5".
func (s vmSize) series() string { return s.letter + s.features + s.version }

var usualCores = []int{2, 4, 8, 16, 32, 48, 64, 96}

// ---- what runs ----------------------------------------------------------------

// load is a node pool or a PostgreSQL server: something that runs on machines all month.
type load struct {
	item  *Item
	pool  *Pool // nil: a server
	sets  []*Part
	size  vmSize
	price Price   // of one machine, or of one vCore of a server
	units float64 // cores that run on average; those of the standby of a server included
	stock *stock

	cpu, memory Stat
	daily       []float64 // nodes per day
	measured    bool      // 30 days of values, all of this size
	moved       string    // the recommendation that moves it to a reservation
	unreserved  bool      // a size that reservations do not exist for
}

func (x *load) machines() float64 { return x.units / float64(x.size.cores) }

// core is the price of one core and month.
func (x *load) core() float64 {
	if x.pool != nil {
		return x.price.Hour / float64(x.size.cores) * monthHours
	}
	if x.unreserved {
		return x.price.Hour / float64(x.size.cores) * monthHours
	}
	return x.price.Hour * monthHours
}

func (x *load) label() string {
	if x.pool == nil {
		return x.item.Name
	}
	return x.item.Name + " / " + x.pool.Name
}

func (x *load) key() string {
	if x.pool == nil {
		return x.item.ID
	}
	return x.item.ID + "/" + x.pool.Name
}

// stock is the cores of one series in one region: how many are reserved, and how many run.
type stock struct {
	label, region string
	size          vmSize  // what the order is for; cores 0 without an order
	bought        float64 // by orders in the view
	supply        float64 // bought, or what the bill says was covered: an order may be in a subscription that is not shown
	others        float64 // covered, but neither a pool nor a server
	demand        float64
	billIdle      float64 // bought and not used in the last finished month
	full          float64 // demand that pays the full price before any recommendation
	ran           float64 // demand and others, before any recommendation
	unsure        bool    // the region of an order could not be read
	unplaced      bool    // the region has only its technical name, because the price list did not answer
	scope         string
	loads         []*load
}

// fullPrice is how many cores no reservation covers. Which of several pools Azure leaves out is arbitrary, so this
// is asked for all of a series and not for one pool.
func (s *stock) fullPrice() float64 { return max(0, s.demand+s.others-s.supply) }

// idle needs both the bill and what runs now to say so.
func (s *stock) idle() float64 {
	return max(0, min(s.bought-s.demand-s.others, s.billIdle))
}

func vmQuery(v View, region string, size vmSize) PriceQuery {
	return PriceQuery{Currency: v.Currency, Service: serviceVM, Region: strings.ToLower(region), Size: size.sku()}
}

func serverQuery(v View, region string, size vmSize) PriceQuery {
	q := PriceQuery{Currency: v.Currency, Service: servicePostgres, Region: strings.ToLower(region), Size: size.series()}
	if size.burstable() {
		q.Size = size.sku()
	}
	return q
}

// stopped resources run on no machine.
func stopped(it *Item) bool {
	s := strings.ToLower(it.fact("State"))
	return s == "stopped" || s == "disabled" || s == "deallocated"
}

// loadsOf are the pools and servers the rules look at. Spot and Windows nodes have other prices and are left out.
func loadsOf(v View) []*load {
	out := []*load{}
	for _, it := range v.Items {
		if !it.Listed || stopped(it) {
			continue
		}
		for i := range it.Pools {
			p := &it.Pools[i]
			size, ok := parseSize(p.VM)
			if !p.Listed || p.special || !ok || p.Nodes == 0 {
				continue
			}
			x := &load{item: it, pool: p, size: size, units: float64(p.Nodes * size.cores)}
			for _, part := range it.Parts {
				if part.Pool == p.Name && part.Listed && strings.EqualFold(part.res.Type, typeScaleSet) {
					x.sets = append(x.sets, part)
				}
			}
			out = append(out, x)
		}
		if it.Type == typePostgres {
			if size, ok := parseSize(it.fact("SKU")); ok {
				x := &load{item: it, size: size, units: float64(size.cores), unreserved: size.burstable()}
				if doubled(it) {
					x.units *= 2
				}
				out = append(out, x)
			}
		}
	}
	return out
}

// doubled: high availability runs a second server of the same size.
func doubled(it *Item) bool {
	ha := it.fact("High availability")
	return ha != "" && !strings.EqualFold(ha, "Disabled")
}

// priceQueries is every price the rules may need: the size of each pool and server, and half of it.
func priceQueries(v View) []PriceQuery {
	out := []PriceQuery{}
	add := func(q PriceQuery) {
		if q.Currency != "" && q.Region != "" && !slices.Contains(out, q) {
			out = append(out, q)
		}
	}
	for _, x := range loadsOf(v) {
		sizes := []vmSize{x.size}
		if x.size.cores%2 == 0 && x.size.cores > 2 {
			sizes = append(sizes, x.size.with(x.size.cores/2))
		}
		for _, size := range sizes {
			if x.pool != nil {
				add(vmQuery(v, x.item.Location, size))
			} else {
				add(serverQuery(v, x.item.Location, size))
			}
		}
	}
	return out
}

// ---- the rules together ----------------------------------------------------------

type advisor struct {
	adviceInput
	out    Advice
	last   int
	hours  float64 // of the last finished month
	loads  []*load
	stocks []*stock
	// reserved: what reservations cover could be read. Without it no machine has an honest price.
	reserved bool
}

func advise(in adviceInput) Advice {
	v := in.view
	a := &advisor{adviceInput: in, last: len(v.Months) - 2,
		out: Advice{Currency: v.Currency, Generated: in.now, ByConfidence: map[string]float64{}, Items: []Recommendation{}, Notes: []string{}, Gaps: []string{}, lang: in.lang}}
	l := in.lang
	for _, t := range v.Subscriptions {
		if t.Problem != "" {
			a.gap(t.Name + ": " + l.M(t.Problem))
		}
	}
	for _, p := range in.problems {
		a.gap(l.M(p))
	}
	if a.last < 0 {
		return a.out
	}
	a.out.Month = v.Months[a.last].Key
	a.waste()
	if !a.ready(a.last) {
		a.gap(l.T("The costs of %s could not be read, so nothing can be said about amounts.", monthLabel(l, a.out.Month)))
		return a.finish()
	}
	a.reserved = v.coveredErr == ""
	if !a.reserved {
		a.gap(l.T("What reservations cover could not be read, so the savings of node pools and servers are not known: %s", l.M(v.coveredErr)))
	}
	a.measure()
	a.match()
	a.pools()
	a.servers()
	a.reserve()
	a.growth()
	return a.finish()
}

func (a *advisor) gap(text string) {
	if !slices.Contains(a.out.Gaps, text) {
		a.out.Gaps = append(a.out.Gaps, text)
	}
}

func (a *advisor) ready(months ...int) bool {
	for _, m := range months {
		if m < 0 || a.view.Months[m].State != "ok" {
			return false
		}
	}
	return true
}

func (a *advisor) cash(v float64) string { return money(v, a.view.Currency, a.lang) }

// rate is a price per hour, which needs more digits than an amount.
func (a *advisor) rate(v float64) string {
	_, decimal := a.lang.Separators()
	text := strings.TrimRight(strconv.FormatFloat(v, 'f', 4, 64), "0")
	if _, after, _ := strings.Cut(text, "."); len(after) < 2 {
		text = strconv.FormatFloat(v, 'f', 2, 64)
	}
	return strings.Replace(money(0, a.view.Currency, a.lang), "0", strings.Replace(text, ".", decimal, 1), 1)
}

func (a *advisor) percent(v *float64) string {
	if v == nil {
		return "—"
	}
	return a.lang.Percent(strconv.FormatFloat(*v, 'f', 0, 64))
}

// hidden reports whether the user does not want a recommendation.
func (a *advisor) hidden(id string) bool { return slices.Contains(a.skip, id) }

// adviceID is short enough for an address and says nothing about the resource.
func adviceID(rule string, about ...string) string {
	h := sha256.Sum256([]byte(strings.ToLower(strings.Join(about, "\n"))))
	return rule + "-" + hex.EncodeToString(h[:6])
}

func (a *advisor) resource(it *Item, name, detail string, cost []float64) AdviceResource {
	r := AdviceResource{ID: it.ID, Kind: it.Kind, Name: name, Subscription: a.name(it.Subscription), Detail: detail}
	if cost != nil && a.ready(a.last) {
		c := cost[a.last]
		r.Cost = &c
	}
	return r
}

func (a *advisor) emit(r Recommendation) {
	r.Hidden = a.hidden(r.ID)
	for _, list := range []*[]string{&r.Calculation, &r.Check} {
		if *list == nil {
			*list = []string{}
		}
	}
	if r.Evidence == nil {
		r.Evidence = []Detail{}
	}
	r.Counted = r.Amount != nil && r.InsteadOf == "" && !r.Hidden
	if r.Counted {
		a.out.Total += *r.Amount
		a.out.ByConfidence[r.Confidence] += *r.Amount
	}
	a.out.Items = append(a.out.Items, r)
}

func (a *advisor) finish() Advice {
	size := func(r Recommendation) float64 {
		if r.Amount == nil {
			return -1
		}
		return *r.Amount
	}
	sort.SliceStable(a.out.Items, func(x, y int) bool { return size(a.out.Items[x]) > size(a.out.Items[y]) })
	return a.out
}

func joined(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

// ---- measurements and reservations -----------------------------------------------------

var pgSeries = regexp.MustCompile(seriesPattern)

// orderSeries is what an order of the bill covers: a VM size by its meter, or a series of PostgreSQL servers.
func orderSeries(meter, product string) (vmSize, bool, bool) {
	if strings.EqualFold(meter, "vCore") {
		if strings.Contains(strings.ToLower(product), "postgresql flexible") {
			if m := pgSeries.FindStringSubmatch(product); m != nil {
				if size, ok := parseSize(seriesSize(m[1])); ok {
					return size, true, true
				}
			}
		}
		return vmSize{}, false, false
	}
	size, ok := parseSize(meter)
	return size, false, ok && size.version != "" || ok && size.letter == "B"
}

var seriesRE = regexp.MustCompile(`^([A-Z]+)([a-z]*?)(v\d+)?$`)

// seriesSize is "Ddsv5" as a size of one core, "D1ds v5".
func seriesSize(series string) string {
	m := seriesRE.FindStringSubmatch(series)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1] + "1" + m[2] + " " + m[3])
}

// measure finds out what runs, how busy it is, and how much of it the reservations cover.
func (a *advisor) measure() {
	v := a.view
	first, err := time.Parse("2006-01", v.Months[a.last].Key)
	if err != nil {
		a.reserved = false
		return
	}
	a.hours = hoursOf(first, a.now)
	a.loads = loadsOf(v)
	start := a.now.AddDate(0, 0, -usageDays).Add(24 * time.Hour) // the first day of the period may be incomplete
	regions := map[string]string{}                               // westeurope -> EU West
	byID := map[string]*load{}
	young, unread := []string{}, []string{}
	for _, x := range a.loads {
		u, ok := a.usage[x.item.ID]
		since := time.Time{}
		if x.pool != nil {
			x.price = a.prices[vmQuery(v, x.item.Location, x.size)]
			p := u.Pools[x.pool.Name]
			x.cpu, x.memory, x.daily, since = p.CPU, p.Memory, p.Daily, p.Since
			if p.Nodes.Average != nil && *p.Nodes.Average > 0 {
				x.units = *p.Nodes.Average * float64(x.size.cores)
			}
			ok = ok && p.Nodes.Average != nil
			for _, part := range x.sets {
				byID[part.id] = x
				// A pool that was made again under its old name may have had another size before.
				if t, err := time.Parse(time.RFC3339, part.res.Created); err == nil && t.After(since) {
					since = t
				}
			}
		} else {
			x.price = a.prices[serverQuery(v, x.item.Location, x.size)]
			for _, m := range u.Metrics {
				switch m.Label {
				case "CPU":
					x.cpu, since = m.Stat, m.Since
				case "Memory":
					x.memory = m.Stat
				}
			}
			byID[strings.ToLower(x.item.ID)] = x
		}
		ok = ok && x.cpu.Peak != nil && x.memory.Peak != nil
		switch {
		case !ok:
			unread = append(unread, x.label())
		case since.After(start):
			young = append(young, x.label())
		default:
			x.measured = true
		}
		if x.price.Location != "" {
			regions[strings.ToLower(x.item.Location)] = x.price.Location
		}
	}
	T := a.lang.T
	if len(young) > 0 {
		a.out.Notes = append(a.out.Notes, T("No advice on the size of these, because there are less than %d days of data: %s.", usageDays, strings.Join(young, ", ")))
	}
	if len(unread) > 0 {
		a.out.Notes = append(a.out.Notes, T("No advice on the size of these, because their usage could not be read: %s.", strings.Join(unread, ", ")))
	}
	if !a.reserved {
		return
	}

	region := func(arm string) string {
		if r := regions[strings.ToLower(arm)]; r != "" {
			return r
		}
		return strings.ToLower(arm)
	}
	stockOf := func(size vmSize, server bool, where string) *stock {
		label := size.series()
		if server {
			label = "PostgreSQL " + label
		}
		for _, s := range a.stocks {
			if s.label == label && strings.EqualFold(s.region, where) {
				return s
			}
		}
		s := &stock{label: label, region: where, unplaced: where == strings.ToLower(where)}
		a.stocks = append(a.stocks, s)
		return s
	}
	for _, x := range a.loads {
		if x.unreserved {
			continue
		}
		x.stock = stockOf(x.size, x.pool == nil, region(x.item.Location))
		x.stock.demand += x.units
		x.stock.loads = append(x.stock.loads, x)
	}
	// An order whose region is not known goes where its series runs, when that is one place.
	place := func(size vmSize, server bool, where string) (*stock, bool) {
		var found *stock
		label := size.series()
		if server {
			label = "PostgreSQL " + label
		}
		if where != "" && !slices.ContainsFunc(a.stocks, func(s *stock) bool { return s.label == label && s.unplaced }) {
			return stockOf(size, server, where), false
		}
		for _, s := range a.stocks {
			if s.label == label {
				if found != nil {
					return nil, true
				}
				found = s
			}
		}
		if found == nil {
			found = stockOf(size, server, "")
		}
		return found, true
	}
	if len(v.covered) != len(v.Months) {
		for _, s := range a.stocks {
			s.full, s.ran = s.fullPrice(), s.demand
		}
		return // no reservation was ever charged
	}
	orders, items := map[string]*Item{}, map[string]*Item{}
	for _, it := range v.Items {
		if id := orderID(it.ID); id != "" {
			orders[id] = it
		} else {
			items[strings.ToLower(it.ID)] = it
		}
	}
	seen := map[string]bool{}
	for _, m := range []int{a.last, a.last + 1} { // what was bought this month counts as well
		for _, c := range v.covered[m] {
			id := orderID(c.ID)
			it := orders[id]
			if id == "" || it == nil || seen[id] || c.Quantity <= 0 || c.Cost <= 0 {
				continue
			}
			if end, err := time.Parse("2006-01-02", it.fact("Expires")); err == nil && end.Before(a.now) {
				continue
			}
			size, server, ok := orderSeries(c.Meter, it.Name)
			if !ok {
				continue
			}
			seen[id] = true
			s, unsure := place(size, server, it.Location)
			if s == nil {
				continue
			}
			units := c.Quantity * float64(size.cores)
			s.bought += units
			s.unsure = s.unsure || unsure
			if m == a.last {
				s.billIdle += units
			}
			if s.size.cores == 0 {
				s.size = size
			}
			scope := it.fact("Applies to")
			if s.scope == "" || scope != "Shared" {
				s.scope = scope
			}
		}
	}
	used := map[*stock]float64{}
	for _, c := range v.covered[a.last] {
		if orderID(c.ID) != "" {
			continue
		}
		id := c.ID
		x := byID[id]
		for parent := parentID(id); x == nil && parent != ""; parent = parentID(parent) {
			x = byID[parent]
		}
		if x != nil {
			if x.stock == nil {
				continue
			}
			cores := 1.0
			if size, ok := parseSize(c.Meter); ok && x.pool != nil {
				cores = float64(size.cores)
			}
			n := c.Quantity / a.hours * cores
			used[x.stock] += n
			x.stock.billIdle -= n
			continue
		}
		size, ok := parseSize(c.Meter)
		if !ok {
			continue
		}
		n := c.Quantity / a.hours * float64(size.cores)
		where := ""
		if it := items[id]; it != nil {
			where = region(it.Location)
		}
		s, _ := place(size, false, where)
		if s == nil {
			continue
		}
		s.billIdle -= n
		if it := items[id]; it != nil && it.Listed && it.Kind != kindAKS {
			s.others += n
			used[s] += n
		}
	}
	for _, s := range a.stocks {
		s.billIdle = max(0, s.billIdle)
		s.supply = max(s.bought, used[s])
		s.full, s.ran = s.fullPrice(), s.demand+s.others
	}
}

// count writes a number of machines.
func (a *advisor) count(n float64) string { return oneDecimal(n, a.lang) }

// exact is a count as a calculation needs it, so that the reader gets the same result.
func (a *advisor) exact(n float64) string {
	_, decimal := a.lang.Separators()
	text := strings.TrimRight(strings.TrimRight(strconv.FormatFloat(n, 'f', 2, 64), "0"), ".")
	return strings.Replace(text, ".", decimal, 1)
}

func (a *advisor) loadResource(x *load) AdviceResource {
	detail, cost := x.item.fact("SKU"), x.item.Cost
	if x.pool != nil {
		cost = a.poolCost(x)
		detail = joined(x.size.sku(), a.nodesText(x.pool))
	}
	return a.resource(x.item, x.label(), detail, cost)
}

func (a *advisor) nodesText(p *Pool) string {
	T := a.lang.T
	if p.Autoscale {
		return T("%d nodes now, autoscaler %d to %d", p.Nodes, p.Min, p.Max)
	}
	return T("%d nodes now, no autoscaler", p.Nodes)
}

func (a *advisor) poolCost(x *load) []float64 {
	out := make([]float64, len(a.view.Months))
	for _, p := range x.item.Parts {
		if p.Pool == x.pool.Name {
			for m, c := range p.Cost {
				out[m] += c
			}
		}
	}
	return out
}

// loadEvidence is the measurements every rule about a pool or server shows.
func (a *advisor) loadEvidence(x *load) []Detail {
	T := a.lang.T
	out := []Detail{}
	if x.pool != nil {
		out = append(out, Detail{T("Nodes, average of %d days", usageDays), a.count(x.machines())})
	}
	if x.cpu.Average != nil {
		out = append(out, Detail{"CPU", T("%s on average, %s at the peak", a.percent(x.cpu.Average), a.percent(x.cpu.Peak))})
	}
	if x.memory.Average != nil {
		out = append(out, Detail{T("Memory"), T("%s on average, %s at the peak", a.percent(x.memory.Average), a.percent(x.memory.Peak))})
	}
	if x.stock != nil && a.reserved {
		out = append(out, Detail{T("Cores of %s", x.stock.label), T("%s run, %s are reserved", a.count(x.stock.ran), a.count(x.stock.supply))})
	}
	return out
}

func (a *advisor) noPrice(x *load) string {
	if !a.reserved {
		return a.lang.T("What reservations cover could not be read.")
	}
	return a.lang.T("The price list has no clear price for %s in this region.", x.size.sku())
}

var adviceRE = regexp.MustCompile(`^[a-z-]{1,40}-[0-9a-f]{12}$`)
