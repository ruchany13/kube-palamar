package bgm

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/i18n"
)

const xlsxType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

func monthLabel(l *i18n.Lang, key string) string {
	t, err := time.Parse("2006-01", key)
	if err != nil {
		return key
	}
	return l.Month(t)
}

// period is the cost columns of an export: the last finished months, their total and average, and the current month.
type period struct {
	view   View
	months []int
	cur    int
	lang   *i18n.Lang
}

func newPeriod(v View, months int, lang *i18n.Lang) period {
	p := period{view: v, cur: len(v.Months) - 1, lang: lang}
	for i := p.cur - months; i < p.cur; i++ {
		p.months = append(p.months, i)
	}
	return p
}

func (p period) sum(cost []float64) float64 {
	sum := 0.0
	for _, m := range p.months {
		sum += cost[m]
	}
	return sum
}

// known reports whether every one of these months was read. An unread month is an empty cell, never a zero.
func (p period) known(months ...int) bool {
	for _, m := range months {
		if p.view.Months[m].State != "ok" {
			return false
		}
	}
	return true
}

func (p period) label(month int) string { return monthLabel(p.lang, p.view.Months[month].Key) }

// name is what the period covers, in words.
func (p period) name() string {
	first, last := p.label(p.months[0]), p.label(p.cur-1)
	if first == last {
		return last
	}
	return p.lang.T("%s to %s", first, last)
}

func (p period) unit() string {
	if p.view.Currency == "" {
		return ""
	}
	return " (" + p.view.Currency + ")"
}

func (p period) heads() []any {
	unit := p.unit()
	var out []any
	for _, m := range p.months {
		out = append(out, bold(p.label(m)+unit))
	}
	if len(p.months) > 1 {
		n := len(p.months)
		out = append(out, bold(p.lang.T("Last %d months", n)+unit), bold(p.lang.T("%d-month average", n)+unit))
	}
	return append(out, bold(p.lang.T("%s so far", p.label(p.cur))+unit))
}

func (p period) cells(cost []float64, cell func(float64) any) []any {
	var out []any
	add := func(v float64, months ...int) {
		if p.known(months...) {
			out = append(out, cell(v))
		} else {
			out = append(out, nil)
		}
	}
	for _, m := range p.months {
		add(cost[m], m)
	}
	if len(p.months) > 1 {
		add(p.sum(cost), p.months...)
		add(p.sum(cost)/float64(len(p.months)), p.months...)
	}
	add(cost[p.cur], p.cur)
	return out
}

func (p period) amounts(cost []float64) []any {
	return p.cells(cost, func(v float64) any { return amount(v) })
}
func (p period) totals(cost []float64) []any {
	return p.cells(cost, func(v float64) any { return colTotal{v, true} })
}

func (p period) widths() []float64 {
	out := make([]float64, len(p.heads()))
	for i := range out {
		out[i] = 19
	}
	return out
}

func cells(lists ...[]any) []any {
	var out []any
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

func inAzure(l *i18n.Lang, listed bool) string {
	if listed {
		return l.T("yes")
	}
	return l.T("no")
}

// workbook is the report as a file: what the page says in the summary, and behind it every resource. The tables
// with amounts add up to the total of the subscriptions, those about clusters and servers to theirs.
func workbook(r Report, name func(string) string) []sheet {
	l, v, p := r.lang, r.View, newPeriod(r.View, r.Span, r.lang)
	say := func(text string, args ...any) any { return bold(l.T(text, args...)) } // a heading
	all := r.Total
	labels := map[string]string{}
	count, unlisted := 0, 0
	for _, k := range v.Kinds {
		labels[k.Key] = l.M(k.Label)
		count += k.Count
		unlisted += k.Unlisted
	}
	var oldest *time.Time
	for _, m := range v.Months {
		if m.Fetched != nil && (oldest == nil || m.Fetched.Before(*oldest)) {
			oldest = m.Fetched
		}
	}
	read := ""
	if oldest != nil {
		read = l.T("%s or later", oldest.Local().Format("2006-01-02 15:04"))
	}

	// ---- Summary
	sum := sheet{name: l.T("Summary"), widths: append([]float64{34, 20, 10, 17}, p.widths()...)}
	for i, t := range v.Subscriptions {
		title := ""
		if i == 0 {
			title = l.T("Subscriptions")
		}
		sum.rows = append(sum.rows, []any{bold(title), t.Name, nil, t.ID})
	}
	sum.rows = append(sum.rows,
		[]any{say("Period"), p.name()},
		[]any{say("Written"), r.Generated.Local().Format("2006-01-02 15:04")},
		[]any{say("Costs read"), read},
		[]any{say("Costs are"), l.T("Actual cost before tax. Azure adds charges with a delay of up to a day or two.")}, nil)
	list := func(title string, lines []string) {
		for i, l := range lines {
			if i > 0 {
				title = ""
			}
			sum.rows = append(sum.rows, []any{bold(title), l})
		}
		if len(lines) > 0 {
			sum.rows = append(sum.rows, nil)
		}
	}
	list(l.T("What happened"), r.Highlights)
	list(l.T("What is missing"), r.Gaps)
	kinds := append([]KindRow{}, v.Kinds...)
	sort.SliceStable(kinds, func(a, b int) bool { return p.sum(kinds[a].Cost) > p.sum(kinds[b].Cost) })
	sum.table(cells([]any{say("Resource"), say("Area"), say("Count"), say("Probably deleted")}, p.heads()))
	for _, k := range kinds {
		sum.add(cells([]any{l.M(k.Label), l.M(k.Group), k.Count, k.Unlisted}, p.amounts(k.Cost)))
	}
	sum.total(cells([]any{say("Total"), nil, colTotal{value: float64(count)}, colTotal{value: float64(unlisted)}}, p.totals(all)))
	out := []sheet{sum}

	// ---- Subscriptions
	if len(v.Subscriptions) > 1 {
		subs := sheet{name: l.T("Subscriptions"), widths: append([]float64{34, 38, 10}, p.widths()...)}
		subs.table(cells([]any{say("Subscription"), say("ID"), say("Count")}, p.heads()))
		for _, t := range v.Subscriptions {
			amounts := p.amounts(t.Cost)
			if t.Problem != "" { // unknown, not zero
				amounts = make([]any, len(amounts))
			}
			subs.add(cells([]any{t.Name, t.ID, t.Count}, amounts))
		}
		subs.total(cells([]any{say("Total"), nil, colTotal{value: float64(count)}}, p.totals(all)))
		out = append(out, subs)
	}

	// ---- Changes
	diff := sheet{name: l.T("Changes"), widths: []float64{26, 44, 24, 30, 16, 16, 16, 10}}
	unit := p.unit()
	diff.table([]any{say("Compared"), say("Resource"), say("Kind"), say("Subscription"), bold(l.T("Before") + unit), bold(l.T("After") + unit), bold(l.T("Difference") + unit), say("State")})
	compare := func(from int, list []Change) {
		for _, c := range list {
			diff.add([]any{l.T("%s to %s", p.label(from), p.label(p.cur-1)), c.Name, c.Kind, c.Subscription,
				amount(c.Before), amount(c.After), amount(c.After - c.Before), l.M(c.State)})
		}
	}
	compare(p.cur-2, r.Changes)
	compare(p.months[0], r.PeriodChanges)
	if diff.last > diff.header {
		out = append(out, diff)
	}

	// ---- Worth a look
	look := sheet{name: l.T("Worth a look"), widths: []float64{36, 44, 20, 30, 50, 19, 19}}
	look.table([]any{say("What"), say("Resource"), say("Kind"), say("Subscription"), say("Details"),
		bold(p.label(p.cur-1) + unit), bold(l.T("%s so far", p.label(p.cur)) + unit)})
	for _, f := range r.Attention {
		for _, x := range f.Rows {
			row := []any{f.Title, x.Name, x.Kind, x.Subscription, x.Detail, nil, nil}
			if p.known(p.cur - 1) {
				row[5] = amount(x.Last)
			}
			if p.known(p.cur) {
				row[6] = amount(x.Current)
			}
			look.add(row)
		}
	}
	if look.last > look.header {
		out = append(out, look)
	}

	// ---- Resources
	items := append([]*Item{}, v.Items...)
	sort.SliceStable(items, func(a, b int) bool { return p.sum(items[a].Cost) > p.sum(items[b].Cost) })
	var facts []string
	seen := map[string]bool{}
	for _, it := range items {
		for _, d := range it.Details {
			if !seen[d.Name] {
				seen[d.Name] = true
				facts = append(facts, d.Name)
			}
		}
	}
	sort.Strings(facts)
	res := sheet{name: l.T("Resources"), widths: append([]float64{24, 36, 30, 30, 16, 10}, p.widths()...)}
	head := cells([]any{say("Kind"), say("Name"), say("Subscription"), say("Resource group"), say("Location"), say("In Azure")}, p.heads())
	for _, f := range facts {
		head = append(head, bold(l.M(f)))
		res.widths = append(res.widths, 20)
	}
	if v.Spread {
		head = append(head, bold(l.T("From reservations")+p.unit()), bold(l.T("Paid for the reservation")+p.unit()))
		res.widths = append(res.widths, 22, 26)
	}
	res.widths = append(res.widths, 14, 14, 44, 60)
	res.table(append(head, say("Last charge"), say("Deleted on"), say("Type"), say("ID")))
	for _, it := range items {
		listed, id := inAzure(l, it.Listed), it.ID
		switch it.Kind {
		case kindUnassigned: // a group of charges, not a resource
			listed, id = "", ""
		case kindReservation: // in the tenant, not in the subscription
			listed = ""
		}
		row := cells([]any{labels[it.Kind], it.Name, name(it.Subscription), it.ResourceGroup, it.Location, listed}, p.amounts(it.Cost))
		for _, f := range facts {
			row = append(row, factValue(l, it.fact(f)))
		}
		if v.Spread {
			share, paid := any(nil), any(nil)
			if it.Reserved != nil && p.known(p.months...) {
				share = amount(p.sum(it.Reserved))
			}
			if it.Reservation != nil && p.known(p.months...) {
				paid = amount(p.sum(it.Reservation.Paid))
			}
			row = append(row, share, paid)
		}
		charged, deleted := "", ""
		if !it.Listed && it.Kind != kindUnassigned {
			for m, c := range it.Cost {
				if c != 0 {
					charged = p.label(m)
				}
			}
			if it.Deleted != nil {
				deleted = it.Deleted.Local().Format("2006-01-02")
			}
		}
		res.add(append(row, charged, deleted, it.Type, id))
	}
	res.total(cells([]any{say("Total"), nil, nil, nil, nil, nil}, p.totals(all)))
	out = append(out, res)

	// ---- Cluster parts, Node pools, Databases
	parts := sheet{name: l.T("Cluster parts"), widths: append([]float64{30, 40, 24, 14, 10}, p.widths()...)}
	parts.table(cells([]any{say("Cluster"), say("Part"), say("Kind"), say("Node pool"), say("In Azure")}, p.heads()))
	pool := sheet{name: l.T("Node pools"), widths: append([]float64{30, 16, 10, 22, 10, 14, 16, 16, 14, 14, 14, 14}, p.widths()...)}
	pool.table(cells([]any{say("Cluster"), say("Pool"), say("Mode"), say("VM size"), say("Nodes now"), say("Autoscaler"),
		say("Average nodes, last %d days", usageDays), say("Peak nodes, last %d days", usageDays), bold(l.M("CPU average %")), bold(l.M("CPU peak %")), bold(l.M("Memory average %")), bold(l.M("Memory peak %"))}, p.heads()))
	dbs := sheet{name: l.T("Databases"), widths: append([]float64{34, 30, 22}, p.widths()...)}
	dbHead := []any{say("PostgreSQL server"), say("Subscription"), say("SKU")}
	for _, m := range postgresMetrics {
		unit := ""
		if m.unit != "" {
			unit = " " + m.unit
		}
		dbHead = append(dbHead, bold(l.T("%s average", l.M(m.label))+unit), bold(l.T("%s peak", l.M(m.label))+unit))
		dbs.widths = append(dbs.widths, 18, 18)
	}
	dbs.table(cells(dbHead, p.heads()))
	stat := func(v *float64) any {
		if v == nil {
			return nil
		}
		return amount(*v)
	}
	clusters, inPools, inServers := make([]float64, len(v.Months)), make([]float64, len(v.Months)), make([]float64, len(v.Months))
	plus := func(to, cost []float64) {
		for m, c := range cost {
			to[m] += c
		}
	}
	for _, it := range items {
		if len(it.Parts) > 0 {
			own := append([]float64{}, it.Cost...)
			for _, x := range it.Parts {
				for m, c := range x.Cost {
					own[m] -= c
				}
			}
			parts.add(cells([]any{it.Name, l.T("Cluster itself"), labels[it.Kind], "", inAzure(l, it.Listed)}, p.amounts(own)))
			for _, x := range it.Parts {
				parts.add(cells([]any{it.Name, x.Name, l.M(x.Label), x.Pool, inAzure(l, x.Listed)}, p.amounts(x.Cost)))
			}
			plus(clusters, it.Cost)
		}
		for _, x := range it.Pools {
			cost := make([]float64, len(v.Months))
			for _, part := range it.Parts {
				if part.Pool == x.Name {
					plus(cost, part.Cost)
				}
			}
			plus(inPools, cost)
			row := []any{it.Name, x.Name, x.Mode, x.VM, x.Nodes, l.T("off")}
			if x.Autoscale {
				row[5] = l.T("%d to %d", x.Min, x.Max)
			}
			if !x.Listed {
				row[4], row[5] = nil, l.T("deleted")
			}
			u := r.Usage[it.ID].Pools[x.Name]
			for _, s := range []Stat{u.Nodes, u.CPU, u.Memory} {
				row = append(row, stat(s.Average), stat(s.Peak))
			}
			pool.add(cells(row, p.amounts(cost)))
		}
		if it.Type == typePostgres && it.Listed {
			row := []any{it.Name, name(it.Subscription), it.fact("SKU")}
			metrics := r.Usage[it.ID].Metrics
			for i := range postgresMetrics {
				if i < len(metrics) {
					row = append(row, stat(metrics[i].Average), stat(metrics[i].Peak))
				} else {
					row = append(row, nil, nil)
				}
			}
			dbs.add(cells(row, p.amounts(it.Cost)))
			plus(inServers, it.Cost)
		}
	}
	for _, x := range []struct {
		s     sheet
		total []float64
	}{{parts, clusters}, {pool, inPools}, {dbs, inServers}} {
		if x.s.last > x.s.header {
			blank := make([]any, len(x.s.rows[x.s.header])-len(p.heads()))
			blank[0] = say("Total")
			x.s.total(cells(blank, p.totals(x.total)))
			out = append(out, x.s)
		}
	}
	return out
}

// confidence is how sure a recommendation is, in words.
func confidence(c string, l *i18n.Lang) string {
	switch c {
	case confHigh:
		return l.T("sure")
	case confMedium:
		return l.T("likely")
	case confLow:
		return l.T("to ask")
	}
	return l.T("to know")
}

// adviceSheet is the recommendations page as a sheet, or nothing when there are none. Only what counts is added up.
func adviceSheet(a Advice) []sheet {
	l := a.lang
	say := func(text string, args ...any) any { return bold(l.T(text, args...)) }
	unit := ""
	if a.Currency != "" {
		unit = " (" + a.Currency + ")"
	}
	s := sheet{name: l.T("Recommendations"), widths: []float64{54, 22, 24, 14, 24, 50, 30, 60, 60, 70, 70, 26}}
	s.table([]any{say("Recommendation"), bold(l.T("Counted per month") + unit), bold(l.T("Saving on its own") + unit), say("Confidence"), say("State"), say("Resources"),
		say("Subscription"), say("Why"), say("What changed"), say("Calculation"), say("Check first"), say("ID")})
	for _, r := range a.Items {
		names, subs, changed := []string{}, []string{}, []string{}
		for _, x := range r.Resources {
			names = append(names, x.Name)
			if !slices.Contains(subs, x.Subscription) {
				subs = append(subs, x.Subscription)
			}
		}
		if r.Change != nil {
			changed = append([]string{r.Change.Text}, r.Change.Causes...)
		}
		var counted, alone any
		if r.Amount != nil {
			alone = amount(*r.Amount)
			if r.Counted {
				counted = alone
			}
		}
		state := ""
		switch {
		case r.Hidden:
			state = l.T("hidden")
		case r.InsteadOf != "":
			state = l.T("instead of another one")
		}
		calculation := strings.Join(r.Calculation, " ")
		if r.Unknown != "" {
			calculation = r.Unknown
		}
		s.add([]any{r.Title, counted, alone, confidence(r.Confidence, l), state, strings.Join(names, ", "), strings.Join(subs, ", "),
			r.Reason, strings.Join(changed, " "), calculation, strings.Join(r.Check, " "), r.ID})
	}
	if s.last == s.header {
		return nil
	}
	s.total([]any{say("Total"), colTotal{a.Total, true}})
	return []sheet{s}
}

// table starts the sheet's table with its header row, add appends to it and total closes it.
func (s *sheet) table(head []any) {
	s.rows = append(s.rows, head)
	s.header = len(s.rows) - 1
	s.last = s.header
}

func (s *sheet) add(row []any) {
	s.rows = append(s.rows, row)
	s.last = len(s.rows) - 1
}

func (s *sheet) total(row []any) {
	if s.last > s.header {
		s.rows = append(s.rows, row)
	}
}

// factValue is a detail of a resource; most are names from Azure and stay as they are.
func factValue(l *i18n.Lang, v string) string {
	if n, ok := strings.CutSuffix(v, "%"); ok {
		return l.Percent(n)
	}
	return l.M(v)
}
