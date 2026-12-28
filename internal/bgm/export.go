package bgm

import (
	"fmt"
	"sort"
	"strconv"
	"time"
)

const xlsxType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

func monthLabel(key string) string {
	t, err := time.Parse("2006-01", key)
	if err != nil {
		return key
	}
	return t.Format("Jan 2006")
}

// period is the cost columns of an export: the last finished months, their total and average, and the current month.
type period struct {
	view   View
	months []int
	cur    int
}

func newPeriod(v View, months int) period {
	p := period{view: v, cur: len(v.Months) - 1}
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

// name is what the period covers, in words.
func (p period) name() string {
	first, last := monthLabel(p.view.Months[p.months[0]].Key), monthLabel(p.view.Months[p.cur-1].Key)
	if first == last {
		return last
	}
	return first + " to " + last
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
		out = append(out, bold(monthLabel(p.view.Months[m].Key)+unit))
	}
	if len(p.months) > 1 {
		n := strconv.Itoa(len(p.months))
		out = append(out, bold("Last "+n+" months"+unit), bold(n+"-month average"+unit))
	}
	return append(out, bold(monthLabel(p.view.Months[p.cur].Key)+" so far"+unit))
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

func inAzure(listed bool) string {
	if listed {
		return "yes"
	}
	return "no"
}

// workbook is the report as a file: what the page says in the summary, and behind it every resource. The tables
// with amounts add up to the total of the subscriptions, those about clusters and servers to theirs.
func workbook(r Report, name func(string) string) []sheet {
	v, p := r.View, newPeriod(r.View, r.Span)
	all := r.Total
	labels := map[string]string{}
	count, unlisted := 0, 0
	for _, k := range v.Kinds {
		labels[k.Key] = k.Label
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
		read = oldest.Local().Format("2006-01-02 15:04") + " or later"
	}

	// ---- Summary
	sum := sheet{name: "Summary", widths: append([]float64{34, 20, 10, 17}, p.widths()...)}
	for i, t := range v.Subscriptions {
		title := ""
		if i == 0 {
			title = "Subscriptions"
		}
		sum.rows = append(sum.rows, []any{bold(title), t.Name, nil, t.ID})
	}
	sum.rows = append(sum.rows,
		[]any{bold("Period"), p.name()},
		[]any{bold("Written"), r.Generated.Local().Format("2006-01-02 15:04")},
		[]any{bold("Costs read"), read},
		[]any{bold("Costs are"), "Actual cost before tax. Azure adds charges with a delay of up to a day or two."}, nil)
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
	list("What happened", r.Highlights)
	list("What is missing", r.Gaps)
	kinds := append([]KindRow{}, v.Kinds...)
	sort.SliceStable(kinds, func(a, b int) bool { return p.sum(kinds[a].Cost) > p.sum(kinds[b].Cost) })
	sum.table(cells([]any{bold("Resource"), bold("Area"), bold("Count"), bold("Probably deleted")}, p.heads()))
	for _, k := range kinds {
		sum.add(cells([]any{k.Label, k.Group, k.Count, k.Unlisted}, p.amounts(k.Cost)))
	}
	sum.total(cells([]any{bold("Total"), nil, colTotal{value: float64(count)}, colTotal{value: float64(unlisted)}}, p.totals(all)))
	out := []sheet{sum}

	// ---- Subscriptions
	if len(v.Subscriptions) > 1 {
		subs := sheet{name: "Subscriptions", widths: append([]float64{34, 38, 10}, p.widths()...)}
		subs.table(cells([]any{bold("Subscription"), bold("ID"), bold("Count")}, p.heads()))
		for _, t := range v.Subscriptions {
			amounts := p.amounts(t.Cost)
			if t.Problem != "" { // unknown, not zero
				amounts = make([]any, len(amounts))
			}
			subs.add(cells([]any{t.Name, t.ID, t.Count}, amounts))
		}
		subs.total(cells([]any{bold("Total"), nil, colTotal{value: float64(count)}}, p.totals(all)))
		out = append(out, subs)
	}

	// ---- Changes
	diff := sheet{name: "Changes", widths: []float64{26, 44, 24, 30, 16, 16, 16, 10}}
	unit := p.unit()
	diff.table([]any{bold("Compared"), bold("Resource"), bold("Kind"), bold("Subscription"), bold("Before" + unit), bold("After" + unit), bold("Difference" + unit), bold("State")})
	compare := func(from int, list []Change) {
		for _, c := range list {
			diff.add([]any{monthLabel(v.Months[from].Key) + " to " + monthLabel(v.Months[p.cur-1].Key), c.Name, c.Kind, c.Subscription,
				amount(c.Before), amount(c.After), amount(c.After - c.Before), c.State})
		}
	}
	compare(p.cur-2, r.Changes)
	compare(p.months[0], r.PeriodChanges)
	if diff.last > diff.header {
		out = append(out, diff)
	}

	// ---- Worth a look
	look := sheet{name: "Worth a look", widths: []float64{36, 44, 20, 30, 50, 19, 19}}
	look.table([]any{bold("What"), bold("Resource"), bold("Kind"), bold("Subscription"), bold("Details"),
		bold(monthLabel(v.Months[p.cur-1].Key) + unit), bold(monthLabel(v.Months[p.cur].Key) + " so far" + unit)})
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
	res := sheet{name: "Resources", widths: append([]float64{24, 36, 30, 30, 16, 10}, p.widths()...)}
	head := cells([]any{bold("Kind"), bold("Name"), bold("Subscription"), bold("Resource group"), bold("Location"), bold("In Azure")}, p.heads())
	for _, f := range facts {
		head = append(head, bold(f))
		res.widths = append(res.widths, 20)
	}
	res.widths = append(res.widths, 44, 60)
	res.table(append(head, bold("Type"), bold("ID")))
	for _, it := range items {
		listed, id := inAzure(it.Listed), it.ID
		switch it.Kind {
		case kindUnassigned: // a group of charges, not a resource
			listed, id = "", ""
		case kindReservation: // in the tenant, not in the subscription
			listed = ""
		}
		row := cells([]any{labels[it.Kind], it.Name, name(it.Subscription), it.ResourceGroup, it.Location, listed}, p.amounts(it.Cost))
		for _, f := range facts {
			row = append(row, it.fact(f))
		}
		res.add(append(row, it.Type, id))
	}
	res.total(cells([]any{bold("Total"), nil, nil, nil, nil, nil}, p.totals(all)))
	out = append(out, res)

	// ---- Cluster parts, Node pools, Databases
	parts := sheet{name: "Cluster parts", widths: append([]float64{30, 40, 24, 14, 10}, p.widths()...)}
	parts.table(cells([]any{bold("Cluster"), bold("Part"), bold("Kind"), bold("Node pool"), bold("In Azure")}, p.heads()))
	days := fmt.Sprintf(", last %d days", usageDays)
	pool := sheet{name: "Node pools", widths: append([]float64{30, 16, 10, 22, 10, 14, 16, 16, 14, 14, 14, 14}, p.widths()...)}
	pool.table(cells([]any{bold("Cluster"), bold("Pool"), bold("Mode"), bold("VM size"), bold("Nodes now"), bold("Autoscaler"),
		bold("Average nodes" + days), bold("Peak nodes" + days), bold("CPU average %"), bold("CPU peak %"), bold("Memory average %"), bold("Memory peak %")}, p.heads()))
	dbs := sheet{name: "Databases", widths: append([]float64{34, 30, 22}, p.widths()...)}
	dbHead := []any{bold("PostgreSQL server"), bold("Subscription"), bold("SKU")}
	for _, m := range postgresMetrics {
		unit := ""
		if m.unit != "" {
			unit = " " + m.unit
		}
		dbHead = append(dbHead, bold(m.label+" average"+unit), bold(m.label+" peak"+unit))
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
			parts.add(cells([]any{it.Name, "Cluster itself", labels[it.Kind], "", inAzure(it.Listed)}, p.amounts(own)))
			for _, x := range it.Parts {
				parts.add(cells([]any{it.Name, x.Name, x.Label, x.Pool, inAzure(x.Listed)}, p.amounts(x.Cost)))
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
			row := []any{it.Name, x.Name, x.Mode, x.VM, x.Nodes, "off"}
			if x.Autoscale {
				row[5] = fmt.Sprintf("%d to %d", x.Min, x.Max)
			}
			if !x.Listed {
				row[4], row[5] = nil, "deleted"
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
			blank[0] = bold("Total")
			x.s.total(cells(blank, p.totals(x.total)))
			out = append(out, x.s)
		}
	}
	return out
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
