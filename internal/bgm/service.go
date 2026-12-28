package bgm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/keyvault"
	"github.com/ruchany13/kube-palamar/internal/core/server"
)

// Month is one cost column.
type Month struct {
	Key     string     `json:"key"` // 2026-11
	Current bool       `json:"current"`
	State   string     `json:"state"` // loading, ok, error
	Error   string     `json:"error,omitempty"`
	Fetched *time.Time `json:"fetched"`
}

// View is everything the pages show of one or more subscriptions. It is served while costs are still being read.
type View struct {
	Subscription string `json:"-"` // of a single one, before merge
	// Subscriptions is what the amounts are made of, in the order that was asked for.
	Subscriptions []SubTotal `json:"subscriptions"`
	Loading       bool       `json:"loading"`
	Error         string     `json:"error,omitempty"` // the resources could not be read
	Notes         []string   `json:"notes"`
	Currency      string     `json:"currency"`
	Months        []Month    `json:"months"`
	Kinds         []KindRow  `json:"kinds"`
	Items         []*Item    `json:"items"`
	// Spread: the price of reservations is in the cost of what used them.
	Spread bool `json:"spread"`

	covered    [][]Covered // per month
	coveredErr string
}

// scan is one reading of a subscription.
type scan struct {
	mu        sync.Mutex
	started   time.Time
	resources []Resource
	listed    bool
	err       string
	volumes   map[string]Volume
	notes     []string
	first     []time.Time
	months    []Month
	costs     []*MonthCost
	done      bool

	reservations *reservations // nil: not read, or no order was charged
	deleted      map[string]deletion
	covered      [][]Covered
	coveredErr   string
}

// Service reads subscriptions in the background and keeps the last reading of each.
type Service struct {
	backend Backend
	kube    *Kube
	cache   cache
	now     func() time.Time
	mu      sync.Mutex
	scans   map[string]*scan
	usage   map[string]Usage
	names   map[string]string // of subscriptions
	// asking is held during a query for costs: their limit is the tenant's, so several subscriptions take turns.
	asking chan struct{}
}

// NewService keeps costs under dir.
func NewService(b Backend, k *Kube, dir string) *Service {
	return &Service{backend: b, kube: k, cache: cache{dir}, now: time.Now, scans: map[string]*scan{}, usage: map[string]Usage{}, names: map[string]string{},
		asking: make(chan struct{}, 1)}
}

// turn waits for the other queries for costs. The function it returns gives the turn back.
func (s *Service) turn(ctx context.Context) (func(), error) {
	select {
	case s.asking <- struct{}{}:
		return func() { <-s.asking }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

const (
	scanTimeout = 20 * time.Minute
	rescanAfter = 6 * time.Hour
	usageFor    = time.Hour
)

func message(err error) string { return keyvault.HTTPError(err).Error() }

// Inventory returns what is known now, and starts reading when nothing is, when it is old or on refresh.
func (s *Service) Inventory(subscription string, refresh bool) View {
	s.mu.Lock()
	sc := s.scans[subscription]
	if sc == nil || (sc.finished() && (refresh || s.now().Sub(sc.started) > rescanAfter || !sc.first[len(sc.first)-1].Equal(thisMonth(s.now())))) {
		sc = s.start(subscription, refresh)
		s.scans[subscription] = sc
	}
	s.mu.Unlock()
	return sc.view(subscription)
}

func thisMonth(now time.Time) time.Time { return monthStarts(now)[closedMonths] }

func (sc *scan) finished() bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.done
}

func (s *Service) start(subscription string, refresh bool) *scan {
	now := s.now()
	sc := &scan{started: now, first: monthStarts(now)}
	sc.costs = make([]*MonthCost, len(sc.first))
	for i, f := range sc.first {
		sc.months = append(sc.months, Month{Key: f.Format("2006-01"), Current: i == len(sc.first)-1, State: "loading"})
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), scanTimeout)
		defer cancel()
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			res, err := s.backend.Resources(ctx, subscription)
			sc.mu.Lock()
			defer sc.mu.Unlock()
			sc.resources, sc.listed = res, true
			if err != nil {
				sc.err = message(err)
			}
		}()
		go func() {
			defer wg.Done()
			v, notes := s.kube.Volumes()
			sc.mu.Lock()
			defer sc.mu.Unlock()
			sc.volumes, sc.notes = v, append(sc.notes, notes...)
		}()
		go func() {
			defer wg.Done()
			s.readCosts(ctx, sc, subscription, refresh)
			s.readReservations(ctx, sc, subscription)
			s.readCovered(ctx, sc, subscription, refresh)
		}()
		wg.Wait()
		s.readDeleted(ctx, sc, subscription)
		sc.mu.Lock()
		sc.done = true
		sc.mu.Unlock()
	}()
	return sc
}

// readCosts fills the months one after another: the last finished one, the current one, then backwards.
func (s *Service) readCosts(ctx context.Context, sc *scan, subscription string, refresh bool) {
	n := len(sc.first)
	order := []int{n - 2, n - 1}
	for i := n - 3; i >= 0; i-- {
		order = append(order, i)
	}
	set := func(i int, m *savedMonth, err string) {
		sc.mu.Lock()
		defer sc.mu.Unlock()
		if m != nil {
			fetched := m.Fetched
			sc.costs[i], sc.months[i].Fetched, sc.months[i].State = &m.MonthCost, &fetched, "ok"
			if err != "" {
				sc.notes = append(sc.notes, fmt.Sprintf("%s is from %s; reading it again failed: %s",
					sc.months[i].Key, fetched.Local().Format("2006-01-02 15:04"), err))
			}
			return
		}
		sc.months[i].State, sc.months[i].Error = "error", err
	}
	failed := "" // a reason that applies to every month, so the others are not tried
	for _, i := range order {
		saved := s.cache.load(subscription, sc.first[i])
		if saved.usable(sc.first[i], s.now(), refresh) {
			set(i, saved, "")
			continue
		}
		if failed != "" {
			set(i, saved, failed)
			continue
		}
		last := sc.first[i].AddDate(0, 1, -1)
		if i == n-1 {
			last = s.now().UTC()
		}
		var cost MonthCost
		done, err := s.turn(ctx)
		if err == nil {
			cost, err = s.backend.Costs(ctx, subscription, sc.first[i], last)
			done()
		}
		if err != nil {
			msg := message(err)
			var throttled *Throttled
			status := server.StatusOf(keyvault.HTTPError(err), 0)
			switch {
			case status == http.StatusForbidden:
				msg = "Costs need the Cost Management Reader role on the subscription. " + msg
				failed = msg
			case status == http.StatusUnauthorized || errors.As(err, &throttled) || ctx.Err() != nil:
				failed = msg
			}
			set(i, saved, msg)
			continue
		}
		m := savedMonth{Fetched: s.now().UTC(), MonthCost: cost}
		if err := s.cache.save(subscription, sc.first[i], m); err != nil {
			fmt.Fprintf(os.Stderr, "bgm: costs are not kept: %v\n", err)
		}
		set(i, &m, "")
	}
}

func (sc *scan) view(subscription string) View {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	v := View{Subscription: subscription, Loading: !sc.done, Error: sc.err, Notes: append([]string{}, sc.notes...),
		Months: append([]Month{}, sc.months...), Kinds: []KindRow{}, Items: []*Item{}}
	if !sc.listed || sc.err != "" {
		return v
	}
	costs := append([]*MonthCost{}, sc.costs...)
	for i, c := range costs {
		if c == nil || c.Currency == "" {
			continue
		}
		if v.Currency == "" {
			v.Currency = c.Currency
		} else if c.Currency != v.Currency {
			// The billing currency changed: months in another one cannot be added to the rest.
			v.Months[i].State, v.Months[i].Error = "error", "This month was billed in "+c.Currency+"."
			costs[i] = nil
		}
	}
	v.covered, v.coveredErr = sc.covered, sc.coveredErr
	for i, rows := range v.covered {
		if costs[i] == nil {
			continue
		}
		// What a reservation covers completely may cost nothing and be deleted by now: it needs a row all the same.
		month := *costs[i]
		month.Rows = append([]CostRow{}, month.Rows...)
		for _, c := range rows {
			if orderID(c.ID) == "" {
				month.Rows = append(month.Rows, CostRow{ID: c.ID})
			}
		}
		costs[i] = &month
	}
	v.Kinds, v.Items = group(sc.resources, sc.volumes, costs)
	sc.reservations.describe(&v)
	markDeleted(v.Items, sc.deleted)
	return v
}

// Metric is one line of a resource's usage.
type Metric struct {
	Label string `json:"label"`
	Unit  string `json:"unit"`
	Stat
}

// Usage is how much of a resource was used.
type Usage struct {
	Days    int       `json:"days"`
	At      time.Time `json:"at"`
	Metrics []Metric  `json:"metrics"`
	// Pools is the usage of a cluster by node pool, instead of Metrics.
	Pools map[string]PoolUsage `json:"pools,omitempty"`
}

const usageDays = 30

var postgresMetrics = []struct{ name, label, unit string }{
	{"cpu_percent", "CPU", "%"},
	{"memory_percent", "Memory", "%"},
	{"storage_percent", "Storage", "%"},
	{"active_connections", "Connections", ""},
}

// Usage reads the metrics of a resource of the subscription's inventory. Only IDs Azure listed are
// accepted: the ID becomes part of a request that carries the user's token.
func (s *Service) Usage(ctx context.Context, subscription, id string) (Usage, error) {
	s.mu.Lock()
	sc := s.scans[subscription]
	cached, ok := s.usage[strings.ToLower(id)]
	s.mu.Unlock()
	known, cluster := "", false
	if sc != nil {
		sc.mu.Lock()
		for _, r := range sc.resources {
			if strings.EqualFold(r.ID, id) && (strings.EqualFold(r.Type, typePostgres) || strings.EqualFold(r.Type, typeAKS)) {
				known, cluster = r.ID, strings.EqualFold(r.Type, typeAKS)
			}
		}
		sc.mu.Unlock()
	}
	if known == "" {
		return Usage{}, server.NotFound("No PostgreSQL server or cluster with this ID in the subscription.")
	}
	now := s.now()
	if ok && now.Sub(cached.At) < usageFor {
		return cached, nil
	}
	from := now.AddDate(0, 0, -usageDays)
	u := Usage{Days: usageDays, At: now, Metrics: []Metric{}}
	if cluster {
		var err error
		if u.Pools, err = s.backend.NodePools(ctx, known, from, now); err != nil {
			return Usage{}, err
		}
		return s.keepUsage(id, u), nil
	}
	names := make([]string, len(postgresMetrics))
	for i, m := range postgresMetrics {
		names[i] = m.name
	}
	stats, err := s.backend.Metrics(ctx, known, names, from, now)
	if err != nil {
		return Usage{}, err
	}
	for _, m := range postgresMetrics {
		u.Metrics = append(u.Metrics, Metric{Label: m.label, Unit: m.unit, Stat: stats[m.name]})
	}
	return s.keepUsage(id, u), nil
}

func (s *Service) keepUsage(id string, u Usage) Usage {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage[strings.ToLower(id)] = u
	return u
}
