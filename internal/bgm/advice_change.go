package bgm

import (
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// ---- what changed, and why ---------------------------------------------------------------------------------

// cause is something the data shows that moved a cost.
type cause struct {
	amount   float64
	text     string
	overlaps bool // the same money as another cause, seen from another side
}

func (a *advisor) signed(v float64) string {
	if v > 0 {
		return "+" + a.cash(v)
	}
	return a.cash(v)
}

// changed compares the last finished month with the one before. Causes that explain little of it are left out, and
// when what is left does not explain it, the text says so.
func (a *advisor) changed(cost []float64, causes func(from, to int) []cause) *ResourceChange {
	T := a.lang.T
	from, to := a.last-1, a.last
	if !a.ready(from, to) {
		return nil
	}
	c := &ResourceChange{Before: cost[from], After: cost[to], Causes: []string{}}
	d := c.After - c.Before
	was, is := monthLabel(a.lang, a.view.Months[from].Key), monthLabel(a.lang, a.view.Months[to].Key)
	// Per day, because February is a tenth shorter than March.
	perDay := c.After/float64(daysIn(a.view.Months[to].Key)) - c.Before/float64(daysIn(a.view.Months[from].Key))
	if math.Abs(d) < 1 || math.Abs(perDay)*30 < math.Abs(c.Before)*0.03 {
		c.Text = T("%s in %s, about the same as in %s.", a.cash(c.After), is, was)
		return c
	}
	c.Text = T("%s in %s, %s in %s: %s.", a.cash(c.After), is, a.cash(c.Before), was, a.signed(d))
	explained := 0.0
	if causes != nil {
		list := causes(from, to)
		sort.SliceStable(list, func(x, y int) bool { return math.Abs(list[x].amount) > math.Abs(list[y].amount) })
		for _, x := range list {
			if x.amount*d <= 0 || math.Abs(x.amount) < math.Abs(d)*0.2 {
				continue
			}
			if !x.overlaps {
				explained += x.amount
			}
			c.Causes = append(c.Causes, x.text)
		}
	}
	switch {
	case len(c.Causes) == 0:
		c.Causes = append(c.Causes, T("The data does not show why."))
	case math.Abs(explained) < math.Abs(d)*0.5:
		c.Causes = append(c.Causes, T("The data does not show why the rest changed."))
	}
	return c
}

func daysIn(month string) int {
	first, err := time.Parse("2006-01", month)
	if err != nil {
		return 30
	}
	return first.AddDate(0, 1, -1).Day()
}

// machinesIn is how many machines of a pool or cores of a server ran in a month: those a reservation covered, by
// the hours of the bill, and those at the full price, by their cost and the list price.
func (a *advisor) machinesIn(x *load, m int) (all, covered, full float64) {
	first, err := time.Parse("2006-01", a.view.Months[m].Key)
	if err != nil {
		return 0, 0, 0
	}
	hours := hoursOf(first, a.now)
	own := func(id string) bool {
		if x.pool == nil {
			me := strings.ToLower(x.item.ID)
			return id == me || strings.HasPrefix(id, me+"/")
		}
		return slices.ContainsFunc(x.sets, func(p *Part) bool { return p.id == id })
	}
	if m < len(a.view.covered) {
		for _, c := range a.view.covered[m] {
			if own(c.ID) {
				covered += c.Quantity / hours
			}
		}
	}
	cost, limit := 0.0, math.Inf(1)
	net := func(all, reserved []float64) float64 {
		if reserved == nil {
			return all[m]
		}
		return all[m] - reserved[m]
	}
	if x.pool != nil {
		for _, p := range x.sets {
			cost += net(p.Cost, p.Reserved)
		}
	} else {
		// The bill has one amount for a server. Its storage is taken off, and it never ran more than all of its cores.
		cores, storage := float64(x.size.cores), float64(x.item.res.StorageGB)*x.price.Storage
		if doubled(x.item) {
			cores, storage = cores*2, storage*2
		}
		cost = net(x.item.Cost, x.item.Reserved) - storage
		limit = max(0, cores-covered)
	}
	if x.price.Hour > 0 {
		full = min(limit, max(0, cost/(x.price.Hour*hours)))
	}
	if x.pool == nil {
		return (covered + full) / float64(x.size.cores), covered / float64(x.size.cores), full / float64(x.size.cores)
	}
	return covered + full, covered, full
}

func (a *advisor) poolChange(x *load) *ResourceChange {
	T := a.lang.T
	return a.changed(a.poolCost(x), func(from, to int) []cause {
		out := []cause{}
		if x.price.Hour > 0 && a.reserved {
			n0, c0, _ := a.machinesIn(x, from)
			n1, c1, _ := a.machinesIn(x, to)
			month := x.price.Hour * a.hours
			shared := func(m int) float64 { // what its share of reservations costs
				sum := 0.0
				for _, p := range x.sets {
					if p.Reserved != nil {
						sum += p.Reserved[m]
					}
				}
				return sum
			}
			if math.Abs(n1-n0) >= 0.2 {
				out = append(out, cause{amount: (n1 - n0) * month, text: T("About %s nodes ran on average, %s the month before.", a.count(n1), a.count(n0))})
			}
			if math.Abs(c1-c0) >= 0.2 {
				out = append(out, cause{amount: (c0-c1)*month + shared(to) - shared(from), text: T("Reservations covered %s of the nodes, %s the month before. The others paid the full price.", a.count(c1), a.count(c0))})
			}
		}
		disks, count, sets := 0.0, [2]int{}, 0.0
		for _, p := range x.item.Parts {
			if p.Pool != x.pool.Name || slices.Contains(x.sets, p) {
				continue
			}
			if d := p.Cost[to] - p.Cost[from]; p.Label == kindByKey["disk"].label {
				disks += d
				for i, m := range []int{from, to} {
					if p.Cost[m] >= 0.005 {
						count[i]++
					}
				}
			} else {
				sets += d
			}
		}
		if math.Abs(disks) >= 1 {
			out = append(out, cause{amount: disks, text: T("The disks of its nodes: %s. %d were charged during the month, %d the month before.", a.signed(disks), count[1], count[0])})
		}
		if math.Abs(sets) >= 1 {
			out = append(out, cause{amount: sets, text: T("An earlier scale set of the pool: %s.", a.signed(sets))})
		}
		return out
	})
}

func (a *advisor) serverChange(x *load) *ResourceChange {
	T := a.lang.T
	return a.changed(x.item.Cost, func(from, to int) []cause {
		if x.stock == nil || !a.reserved || x.price.Hour == 0 {
			return nil
		}
		_, c0, _ := a.machinesIn(x, from)
		_, c1, _ := a.machinesIn(x, to)
		cores := float64(x.size.cores)
		if math.Abs(c1-c0)*cores < 0.2 {
			return nil
		}
		shared := 0.0
		if r := x.item.Reserved; r != nil {
			shared = r[to] - r[from]
		}
		return []cause{{amount: (c0-c1)*cores*x.price.Hour*a.hours + shared, text: T("Reservations covered %s of its vCores, %s the month before.", a.count(c1*cores), a.count(c0*cores))}}
	})
}
