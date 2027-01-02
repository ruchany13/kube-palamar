package bgm

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/i18n"
	"github.com/ruchany13/kube-palamar/internal/core/server"
)

// Report answers what was spent, on what, and what changed, for the last finished months of a View. The page
// prints it and the Excel file holds it, so both say the same. It has no forecast.
type Report struct {
	View
	Span      int       `json:"span"` // finished months
	Generated time.Time `json:"generated"`
	Total     []float64 `json:"total"` // per month of View.Months
	// Highlights are the answers in sentences.
	Highlights []string `json:"highlights"`
	// Changes compares the last finished month with the one before, PeriodChanges with the first of the period.
	Changes       []Change  `json:"changes"`
	PeriodChanges []Change  `json:"period_changes"`
	Attention     []Finding `json:"attention"`
	// Usage is by the ID of the cluster or server.
	Usage map[string]Usage `json:"usage"`
	// Gaps is what could not be read.
	Gaps []string `json:"gaps"`

	lang *i18n.Lang // the sentences are written in it
}

// Change is a resource whose cost moved.
type Change struct {
	Name         string  `json:"name"`
	Kind         string  `json:"kind"`
	Subscription string  `json:"subscription"`
	Before       float64 `json:"before"`
	After        float64 `json:"after"`
	State        string  `json:"state"` // new, gone or empty
}

// Finding is a fact someone should look at, with the resources it is about.
type Finding struct {
	Title string       `json:"title"`
	Why   string       `json:"why"`
	Rows  []FindingRow `json:"rows"`
}

// FindingRow is one resource of a Finding.
type FindingRow struct {
	Name         string  `json:"name"`
	Kind         string  `json:"kind"`
	Subscription string  `json:"subscription"`
	Detail       string  `json:"detail"`
	Last         float64 `json:"last"`    // cost of the last finished month
	Current      float64 `json:"current"` // and of the current one so far
}

const (
	maxChanges  = 10
	usageAtOnce = 4
	endsWithin  = 90 // days
	lowUse      = 80 // percent
)

// Report reads the usage of the clusters and servers and puts the report together.
func (s *Service) Report(ctx context.Context, subscriptions []string, months int, lang *i18n.Lang) (Report, error) {
	v, err := s.Last(subscriptions)
	if err != nil {
		return Report{}, err
	}
	usage, problems := s.usageOf(ctx, v)
	return report(v, months, s.name, usage, problems, s.now(), lang), nil
}

func (s *Service) usageOf(ctx context.Context, v View) (map[string]Usage, []string) {
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		slots    = make(chan struct{}, usageAtOnce)
		out      = map[string]Usage{}
		problems []string
	)
	for _, it := range v.Items {
		if !it.Usage {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			u, err := s.Usage(ctx, it.Subscription, it.ID)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				problems = append(problems, "The usage of "+it.Name+" could not be read: "+message(err))
				return
			}
			out[it.ID] = u
		})
	}
	wg.Wait()
	sort.Strings(problems)
	return out, problems
}

func report(v View, months int, name func(string) string, usage map[string]Usage, problems []string, now time.Time, l *i18n.Lang) Report {
	r := Report{View: v, Span: months, Generated: now, Total: make([]float64, len(v.Months)), Usage: usage,
		Highlights: []string{}, Changes: []Change{}, PeriodChanges: []Change{}, Attention: []Finding{}, Gaps: []string{}, lang: l}
	p := newPeriod(v, months, l)
	labels := map[string]string{}
	for _, k := range v.Kinds {
		labels[k.Key] = l.M(k.Label)
		for m, c := range k.Cost {
			r.Total[m] += c
		}
	}
	last := p.cur - 1
	if p.known(last, last-1) {
		r.Changes = changes(v, labels, name, last-1, last, l)
	}
	if months > 2 && p.known(p.months[0], last) {
		r.PeriodChanges = changes(v, labels, name, p.months[0], last, l)
	}
	r.Highlights = highlights(r, p, name)
	r.Attention = attention(v, labels, name, last, now, l)

	for _, t := range v.Subscriptions {
		if t.Problem != "" {
			r.Gaps = append(r.Gaps, t.Name+": "+l.M(t.Problem))
		}
	}
	for _, m := range append(append([]int{}, p.months...), p.cur) {
		if x := v.Months[m]; x.State == "error" {
			r.Gaps = append(r.Gaps, l.T("No costs for %s: %s", p.label(m), l.M(x.Error)))
		}
	}
	for _, k := range v.Kinds {
		if k.Warning != "" {
			r.Gaps = append(r.Gaps, l.M(k.Label)+": "+l.M(k.Warning))
		}
	}
	for _, text := range append(append([]string{}, problems...), v.Notes...) {
		r.Gaps = append(r.Gaps, l.M(text))
	}
	return r
}

// goneDisk: clusters leave hundreds of deleted disks behind, which the report counts as one line.
func goneDisk(it *Item) bool { return !it.Listed && (it.Kind == kindPVC || it.Kind == "disk") }

func changes(v View, labels map[string]string, name func(string) string, from, to int, l *i18n.Lang) []Change {
	out := []Change{}
	disks, n := Change{Kind: labels[kindPVC], State: "gone"}, 0
	for _, it := range v.Items {
		if goneDisk(it) {
			disks.Before += it.Cost[from]
			disks.After += it.Cost[to]
			n++
			continue
		}
		c := Change{Name: it.Name, Kind: labels[it.Kind], Subscription: name(it.Subscription), Before: it.Cost[from], After: it.Cost[to]}
		switch {
		case total(it.Cost[:from+1]) < 0.005 && c.After >= 0.005:
			c.State = "new"
		case c.After < 0.005:
			c.State = "gone"
		}
		out = append(out, c)
	}
	if n > 0 {
		disks.Name = l.T("Deleted disks (%d)", n)
		if disks.After >= 0.005 {
			disks.State = ""
		}
		out = append(out, disks)
	}
	size := func(c Change) float64 { return math.Abs(c.After - c.Before) }
	sort.SliceStable(out, func(a, b int) bool { return size(out[a]) > size(out[b]) })
	for i, c := range out {
		if i == maxChanges || size(c) < 1 {
			return out[:i]
		}
	}
	return out
}

// money writes an amount for a sentence, as the page does: whole units, and cents below ten.
func money(v float64, currency string, l *i18n.Lang) string {
	digits := 0
	if v != 0 && math.Abs(v) < 9.995 {
		digits = 2
	}
	thousands, decimal := l.Separators()
	s := strconv.FormatFloat(math.Abs(v), 'f', digits, 64)
	whole, cents, _ := strings.Cut(s, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + thousands + whole[i:]
	}
	if cents != "" {
		whole += decimal + cents
	}
	sign := ""
	if v < 0 {
		sign = "-"
	}
	symbols := map[string]string{"USD": "$", "EUR": "€", "GBP": "£", "": ""}
	if symbol, ok := symbols[currency]; ok {
		return sign + symbol + whole
	}
	return sign + currency + " " + whole
}

func highlights(r Report, p period, name func(string) string) []string {
	l, out := r.lang, []string{}
	add := func(format string, args ...any) { out = append(out, l.T(format, args...)) }
	cash := func(v float64) string { return money(v, r.Currency, l) }
	percent := func(part, whole float64) string { return l.Percent(fmt.Sprintf("%.0f", part/whole*100)) }
	month := p.label
	last, before := p.cur-1, p.cur-2

	switch {
	case !p.known(last):
		add("The costs of %s could not be read, so there is nothing to compare.", month(last))
	case !p.known(before) || r.Total[before] < 0.005:
		add("%s cost %s.", month(last), cash(r.Total[last]))
	default:
		d := r.Total[last] - r.Total[before]
		text := "%s cost %s. That is %s (%s) more than %s."
		if d < 0 {
			text = "%s cost %s. That is %s (%s) less than %s."
		}
		if math.Abs(d)/r.Total[before] < 0.005 {
			add("%s cost %s, about the same as %s.", month(last), cash(r.Total[last]), month(before))
		} else {
			add(text, month(last), cash(r.Total[last]), cash(math.Abs(d)), percent(math.Abs(d), r.Total[before]), month(before))
		}
	}
	sum := p.sum(r.Total)
	if len(p.months) > 1 && p.known(p.months...) {
		high, low := p.months[0], p.months[0]
		for _, m := range p.months {
			if r.Total[m] > r.Total[high] {
				high = m
			}
			if r.Total[m] < r.Total[low] {
				low = m
			}
		}
		add("The last %d months cost %s together, %s a month on average. %s was the most expensive (%s), %s the cheapest (%s).",
			len(p.months), cash(sum), cash(sum/float64(len(p.months))), month(high), cash(r.Total[high]), month(low), cash(r.Total[low]))
	}
	if p.known(p.months...) && sum > 0 {
		in := month(last)
		if len(p.months) > 1 {
			in = l.T("the last %d months", len(p.months))
		}
		kinds := append([]KindRow{}, r.Kinds...)
		sort.SliceStable(kinds, func(a, b int) bool { return p.sum(kinds[a].Cost) > p.sum(kinds[b].Cost) })
		top := []string{}
		for i, k := range kinds {
			if i == 3 || p.sum(k.Cost) < 0.005 {
				break
			}
			top = append(top, l.M(k.Label)+" ("+percent(p.sum(k.Cost), sum)+")")
		}
		if n := len(top); n > 1 {
			add("The largest costs of %s: %s and %s.", in, strings.Join(top[:n-1], ", "), top[n-1])
		}
		subs := append([]SubTotal{}, r.Subscriptions...)
		sort.SliceStable(subs, func(a, b int) bool { return p.sum(subs[a].Cost) > p.sum(subs[b].Cost) })
		if len(subs) > 1 {
			add("%s has the largest share of the subscriptions: %s.", subs[0].Name, percent(p.sum(subs[0].Cost), sum))
		}
		paid, left := 0.0, 0.0
		for _, it := range r.Items {
			if it.Reservation != nil {
				paid += it.Reservation.Paid[last]
				left += it.Cost[last]
			}
		}
		if r.Spread && paid >= 1 {
			add("Reservations cost %s in %s. %s (%s) of that was not used by these subscriptions; the rest is in the cost of what used it.", cash(paid), month(last), cash(left), percent(left, paid))
		}
		gone := 0.0
		for _, it := range r.Items {
			if !it.Listed && it.Kind != kindUnassigned {
				gone += p.sum(it.Cost)
			}
		}
		if gone >= 1 {
			add("%s of %s went to resources that Azure does not list any more, most likely because they were deleted.", cash(gone), in)
		}
	}
	if p.known(last, before) {
		var up, down KindRow
		most, least := 1.0, -1.0
		for _, k := range r.Kinds {
			d := k.Cost[last] - k.Cost[before]
			if d >= most {
				up, most = k, d
			}
			if d <= least {
				down, least = k, d
			}
		}
		if up.Label != "" {
			add("The largest increase in %s was %s: %s more than in %s.", month(last), l.M(up.Label), cash(most), month(before))
		}
		if down.Label != "" {
			add("The largest decrease in %s was %s: %s less than in %s.", month(last), l.M(down.Label), cash(-least), month(before))
		}
	}
	if p.known(p.cur) {
		if p.known(last) && r.Total[p.cur] > r.Total[last] {
			add("%s is at %s so far, which is already more than all of %s. It is not finished and not part of the totals.", month(p.cur), cash(r.Total[p.cur]), month(last))
		} else {
			add("%s is at %s so far. It is not finished and not part of the totals.", month(p.cur), cash(r.Total[p.cur]))
		}
	}
	return out
}

// oneDecimal is a count with at most one decimal.
func oneDecimal(v float64, l *i18n.Lang) string {
	_, decimal := l.Separators()
	return strings.TrimSuffix(strings.Replace(strconv.FormatFloat(v, 'f', 1, 64), ".", decimal, 1), decimal+"0")
}

func (i *Item) fact(name string) string {
	for _, d := range i.Details {
		if d.Name == name {
			return d.Value
		}
	}
	return ""
}

func attention(v View, labels map[string]string, name func(string) string, last int, now time.Time, l *i18n.Lang) []Finding {
	unattached := Finding{Title: l.T("Disks no node uses"), Why: l.T("They are not attached to any node and are charged all the same.")}
	stopped := Finding{Title: l.T("Stopped, but still charged"), Why: l.T("A stopped cluster or server still costs its disks, addresses and storage.")}
	ending := Finding{Title: l.T("Reservations that end soon"), Why: l.T("They end within %d days. Unless they renew, the resources go back to the full price.", endsWithin)}
	unused := Finding{Title: l.T("Reservations used less than %d%%", lowUse), Why: l.T("Less than %d%% was used in the last 30 days. The rest is paid for nothing.", lowUse)}
	if v.Spread {
		unused.Why = l.T("Less than %d%% was used in %s. The amounts are the part that nothing in these subscriptions used.", lowUse, monthLabel(l, v.Months[last].Key))
	}
	for _, it := range v.Items {
		if !it.Listed {
			continue
		}
		row := func(f *Finding, detail ...string) {
			text := []string{}
			for _, d := range detail {
				if d != "" {
					text = append(text, d)
				}
			}
			f.Rows = append(f.Rows, FindingRow{Name: it.Name, Kind: labels[it.Kind], Subscription: name(it.Subscription),
				Detail: strings.Join(text, " · "), Last: it.Cost[last], Current: it.Cost[last+1]})
		}
		switch it.Kind {
		case kindPVC, "disk":
			if strings.EqualFold(it.fact("Disk state")+it.fact("State"), "Unattached") {
				claim := ""
				if it.fact("Volume") == "Released" {
					claim = l.T("claim deleted")
				}
				row(&unattached, it.fact("Size"), it.fact("SKU"), it.fact("Namespace"), it.fact("Cluster"), claim)
			}
		case kindAKS, kindPostgres:
			if s := it.fact("State"); strings.EqualFold(s, "Stopped") || strings.EqualFold(s, "Disabled") {
				row(&stopped, it.fact("SKU"), s)
			}
		case kindReservation:
			// Several reservations of an order have their dates in order, separated by commas.
			first, _, _ := strings.Cut(it.fact("Expires"), ", ")
			if end, err := time.Parse("2006-01-02", first); err == nil && end.Sub(now) < endsWithin*24*time.Hour {
				renews := l.T("does not renew")
				if it.fact("Renews") == "yes" {
					renews = l.T("renews")
				}
				row(&ending, l.T("ends %s", l.Day(end)), renews)
				if r := it.Reservation; r != nil { // what it costs, not what is left of it
					f := &ending.Rows[len(ending.Rows)-1]
					f.Last, f.Current = r.Paid[last], r.Paid[last+1]
				}
			}
			if r := it.Reservation; v.Spread {
				if r != nil && r.Bought[last] > 0 && r.Used[last]/r.Bought[last] < lowUse/100.0 {
					row(&unused, l.T("%s of %s %s used", oneDecimal(r.Used[last], l), oneDecimal(r.Bought[last], l), r.Meter))
				}
			} else if use, err := strconv.ParseFloat(strings.TrimSuffix(it.fact("Used, 30 days"), "%"), 64); err == nil && use < lowUse {
				row(&unused, l.T("%s used", factValue(l, it.fact("Used, 30 days"))))
			}
		}
	}
	out := []Finding{}
	for _, f := range []Finding{unattached, stopped, ending, unused} {
		if len(f.Rows) > 0 {
			sort.SliceStable(f.Rows, func(a, b int) bool { return f.Rows[a].Last > f.Rows[b].Last })
			out = append(out, f)
		}
	}
	return out
}

// Last returns the last finished reading of subscriptions. Unlike Views it never starts one, so a report has
// the numbers that are on the page.
func (s *Service) Last(subscriptions []string) (View, error) {
	views := []View{}
	for _, sub := range subscriptions {
		s.mu.Lock()
		sc := s.scans[sub]
		s.mu.Unlock()
		if sc == nil {
			return View{}, server.Conflict("The subscription is not read yet. Reload the page and try again.")
		}
		views = append(views, sc.view(sub))
	}
	v := s.merged(views)
	switch {
	case v.Loading:
		return View{}, server.Conflict("The costs are still being read. Try again when they are complete.")
	case v.Error != "":
		return View{}, server.Conflict("The resources could not be read: %s", v.Error)
	}
	return v, nil
}
