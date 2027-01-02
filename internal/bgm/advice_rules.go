package bgm

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---- rule 1: waste -------------------------------------------------------------------

func (a *advisor) waste() {
	T := a.lang.T
	known := a.ready(a.last)
	month := monthLabel(a.lang, a.out.Month)
	// put adds the amount, which is what the resources cost in the last finished month.
	put := func(r Recommendation, cost float64) {
		r.Confidence = confHigh
		if known {
			if cost < 0.005 {
				return
			}
			r.Amount = &cost
			r.Calculation = append(r.Calculation, T("What the bill says for %s: %s.", month, a.cash(cost)))
		} else {
			r.Unknown = T("The costs of %s could not be read.", month)
		}
		a.emit(r)
	}

	disks, fresh := []*Item{}, 0
	for _, it := range a.view.Items {
		if !it.Listed || it.Kind != kindPVC && it.Kind != "disk" || !strings.EqualFold(it.res.DiskState, "Unattached") || known && it.Cost[a.last] < 0.005 {
			continue
		}
		if t, err := time.Parse(time.RFC3339, it.res.Detached); err == nil && a.now.Sub(t) < idleDiskDays*24*time.Hour {
			fresh++
			continue
		}
		disks = append(disks, it)
	}
	if fresh > 0 {
		a.out.Notes = append(a.out.Notes, T("Disks that were detached less than %d days ago are left out: %d.", idleDiskDays, fresh))
	}
	if len(disks) > 0 {
		r := Recommendation{Rule: ruleDisks, Title: T("Delete %d disks no node uses", len(disks)),
			Reason: T("A disk that is attached to no node is charged all the same."),
			Check: []string{T("Ask the owner of the namespace whether the data is still needed. A deleted disk cannot be brought back; a snapshot costs less than the disk."),
				T("If the claim (PVC) still exists, delete the claim and not the disk. A workload that is scaled to zero also leaves its disk unattached.")}}
		if len(disks) == 1 {
			r.Title = T("Delete the disk %s, which no node uses", disks[0].Name)
		}
		ids, cost, oldest := []string{}, 0.0, time.Time{}
		months := make([]float64, len(a.view.Months))
		for _, it := range disks {
			ids = append(ids, it.ID)
			cost += it.Cost[a.last]
			since, claim := "", ""
			if t, err := time.Parse(time.RFC3339, it.res.Detached); err == nil {
				since = T("unattached since %s", a.lang.Day(t))
				if oldest.IsZero() || t.Before(oldest) {
					oldest = t
				}
			}
			if it.fact("Volume") == "Released" {
				claim = T("claim deleted")
			}
			r.Resources = append(r.Resources, a.resource(it, it.Name, joined(it.fact("Namespace"), it.fact("Cluster"), it.fact("Size"), it.fact("SKU"), claim, since), it.Cost))
			for m, c := range it.Cost {
				months[m] += c
			}
		}
		sort.Strings(ids)
		r.ID = adviceID(ruleDisks, ids...)
		r.Evidence = append(r.Evidence, Detail{T("Disks"), strconv.Itoa(len(disks))})
		if !oldest.IsZero() {
			r.Evidence = append(r.Evidence, Detail{T("Unattached the longest"), T("since %s", a.lang.Day(oldest))})
		}
		r.Change = a.changed(months, func(from, to int) []cause {
			n := [2]int{}
			for _, it := range disks {
				for i, m := range []int{from, to} {
					if it.Cost[m] >= 0.005 {
						n[i]++
					}
				}
			}
			if n[0] == n[1] {
				return nil
			}
			return []cause{{amount: months[to] - months[from], text: T("%d of these disks were charged, %d the month before.", n[1], n[0])}}
		})
		put(r, cost)
	}

	ips := Recommendation{Rule: ruleIPs, Reason: T("No network interface, load balancer or gateway uses this address, and a reserved address is charged."),
		Check: []string{T("The address is lost when it is deleted. Look for it in DNS records and in the firewall rules of partners first.")}}
	ids, cost := []string{}, 0.0
	for _, it := range a.view.Items {
		add := func(name, detail string, c []float64, id string) {
			if known && c[a.last] < 0.005 {
				return
			}
			ids, cost = append(ids, id), cost+c[a.last]
			ips.Resources = append(ips.Resources, a.resource(it, name, detail, c))
		}
		if it.Listed && it.res.IPState == "Unused" {
			add(it.Name, it.ResourceGroup, it.Cost, it.ID)
		}
		for _, p := range it.Parts {
			if p.Listed && p.res.IPState == "Unused" {
				add(p.Name, it.Name, p.Cost, p.id)
			}
		}
	}
	if len(ids) > 0 {
		ips.Title = T("Delete %d public IPs nothing uses", len(ids))
		if len(ids) == 1 {
			ips.Title = T("Delete the public IP %s, which nothing uses", ips.Resources[0].Name)
		}
		sort.Strings(ids)
		ips.ID = adviceID(ruleIPs, ids...)
		put(ips, cost)
	}

	for _, it := range a.view.Items {
		if !it.Listed || !stopped(it) || it.Kind != kindAKS && it.Kind != kindPostgres && it.Kind != "vm" {
			continue
		}
		cost := it.Cost[a.last]
		r := Recommendation{ID: adviceID(ruleStopped, it.ID), Rule: ruleStopped, Title: T("%s is stopped and still charged", it.Name),
			Reason:    T("A stopped cluster or server still costs its disks, addresses and storage."),
			Resources: []AdviceResource{a.resource(it, it.Name, joined(it.fact("SKU"), it.fact("State")), it.Cost)},
			Evidence:  []Detail{{T("State"), it.fact("State")}},
			Check:     []string{T("Take a backup, and ask the owner whether it will be started again.")},
			Change:    a.changed(it.Cost, nil)}
		// The month it was stopped in still has the days it ran. The pace of this month is closer then.
		if first, err := time.Parse("2006-01", a.view.Months[a.last+1].Key); err == nil && known && a.ready(a.last+1) {
			if hours := hoursOf(first, a.now); hours >= 7*24 {
				if pace := it.Cost[a.last+1] / hours * monthHours; pace < cost*0.9 {
					r.Calculation = append(r.Calculation, T("This month it costs less than in %s, so the pace of this month counts: %s.", month, a.cash(pace)))
					r.Amount, r.Confidence = &pace, confHigh
					if pace >= 0.005 {
						a.emit(r)
					}
					continue
				}
			}
		}
		if it.Kind == kindPostgres {
			r.Check = append(r.Check, T("Azure starts a stopped PostgreSQL server again after seven days."))
		}
		put(r, cost)
	}
}

// ---- rule 2: reservations that are paid for and idle ---------------------------------------

func (a *advisor) match() {
	if !a.reserved {
		return
	}
	T := a.lang.T
	type move struct {
		x      *load
		to     *stock
		target vmSize
		nodes  float64 // that move
		saved  float64 // machines that stop paying the full price
		why    string
	}
	tried := map[*load]bool{}
	for {
		var best *move
		value := 0.0
		for _, to := range a.stocks {
			if to.idle() <= 0 || to.size.cores == 0 || strings.HasPrefix(to.label, "PostgreSQL") {
				continue
			}
			for _, x := range a.loads {
				if x.pool == nil || tried[x] || x.stock == to || x.stock == nil || !strings.EqualFold(x.stock.region, to.region) {
					continue
				}
				cores := float64(x.size.cores)
				target := to.size.with(x.size.cores)
				if target.cores != to.size.cores && !slices.Contains(usualCores, target.cores) {
					continue
				}
				why, ok := a.fits(x, target)
				if !ok {
					continue
				}
				m := move{x: x, to: to, target: target, why: why, nodes: x.machines()}
				if to.idle() < x.units-cores/4 {
					m.nodes = math.Floor(to.idle()/cores + 0.1) // only some of its nodes fit
				}
				m.saved = min(m.nodes, to.idle()/cores, x.stock.fullPrice()/cores, a.ownFull(x))
				if m.nodes < 1 || m.saved < minMachines {
					continue
				}
				// A pool that fits as a whole goes before a part of a larger one, which would have to be split.
				worth := m.saved * max(x.price.Hour, 1e-6)
				if m.nodes == x.machines() {
					worth += 1e6
				}
				if best == nil || worth > value {
					best, value = &m, worth
				}
			}
		}
		if best == nil {
			return
		}
		x, to := best.x, best.to
		tried[x] = true
		id := adviceID(ruleMatch, x.key())
		whole := best.nodes >= x.machines()-0.01
		r := Recommendation{ID: id, Rule: ruleMatch, Title: T("Move %s to the reserved size %s", x.label(), best.target.sku()),
			Confidence: confHigh, Resources: []AdviceResource{a.loadResource(x)}, Evidence: a.loadEvidence(x),
			Reason: T("%s reserved machines of %s are paid for and not used, while this pool pays the full price for %s.",
				a.count(to.idle()/float64(to.size.cores)), to.size.meter(), x.size.meter()),
			Change: a.poolChange(x)}
		if !whole {
			r.Title = T("Move %d of the %d nodes of %s to the reserved size %s", int(best.nodes), int(math.Round(x.machines())), x.label(), best.target.sku())
		}
		r.Evidence = append(r.Evidence, Detail{T("Idle reservation"), T("%s: %s of %s machines", to.size.meter(), a.count(to.idle()/float64(to.size.cores)), a.count(to.bought/float64(to.size.cores)))},
			Detail{T("Fits"), best.why})
		if x.price.Hour > 0 {
			amount := best.saved * x.price.Hour * monthHours
			r.Amount = &amount
			r.Calculation = append(r.Calculation,
				T("The smallest of: %s idle machines, %s nodes of the pool, %s nodes of it that the bill has at the full price.",
					a.count(to.idle()/float64(x.size.cores)), a.count(best.nodes), a.count(min(a.ownFull(x), x.stock.fullPrice()/float64(x.size.cores)))),
				T("%s × %s per hour × %d hours = %s. The reservation is paid either way.", a.exact(best.saved), a.rate(x.price.Hour), int(monthHours), a.cash(amount)))
		} else {
			r.Unknown = a.noPrice(x)
		}
		r.Check = append(r.Check, T("The size of a pool cannot be changed: add a pool of the new size, drain the old one, then delete it."))
		if to.scope != "Shared" {
			r.Confidence = confMedium
			if to.scope == "" {
				r.Check = append(r.Check, T("Your login may not read the scope of the reservation. Check that it applies to this subscription."))
			} else {
				r.Check = append(r.Check, T("The scope of the reservation is %s. Check that it applies to this subscription.", to.scope))
			}
		}
		if to.unsure {
			r.Confidence = confMedium
			r.Check = append(r.Check, T("The region of the reservation could not be read. It must be the one of the cluster."))
		}
		if !a.everything {
			r.Confidence = confMedium
			r.Check = append(r.Check, T("Not all subscriptions are shown. One of the others may use this reservation."))
		}
		if best.target.cores != to.size.cores {
			r.Check = append(r.Check, T("The reservation is for %s. It covers other sizes of the series only while instance size flexibility is on.", to.size.meter()))
		}
		if x.size.localDisk() && !best.target.localDisk() {
			r.Check = append(r.Check, T("The new size has no local disk. Check that no pod and no ephemeral OS disk needs one."))
		}
		if best.target.burstable() {
			r.Check = append(r.Check, T("The new size is burstable: it slows down when the CPU is busy for long."))
		}
		if !a.hidden(id) {
			x.moved = id
			x.stock.demand -= best.nodes * float64(x.size.cores)
			to.demand += best.nodes * float64(x.size.cores)
			to.billIdle = max(0, to.billIdle-best.nodes*float64(x.size.cores))
		}
		a.emit(r)
	}
}

// ownFull is how many machines of a pool the bill of the last finished month has at the full price. Without a price
// that cannot be told from the cost, and what the reservations left out is the answer.
func (a *advisor) ownFull(x *load) float64 {
	if x.price.Hour == 0 {
		_, covered, _ := a.machinesIn(x, a.last)
		return max(0, x.machines()-covered)
	}
	_, _, full := a.machinesIn(x, a.last)
	return full
}

// fits compares cores and memory. Less memory is fine when the busiest node of 30 days leaves room for it.
func (a *advisor) fits(x *load, target vmSize) (string, bool) {
	T := a.lang.T
	from := x.size
	if from.arm() != target.arm() || from.memory == 0 || target.memory == 0 {
		return "", false
	}
	if target.burstable() && !from.burstable() && (!x.measured || *x.cpu.Average > burstCPU) {
		return "", false
	}
	had, has := from.memory*float64(from.cores), target.memory*float64(target.cores)
	if has >= had {
		return T("%d cores and %s GiB, now %d cores and %s GiB", target.cores, a.count(has), from.cores, a.count(had)), true
	}
	if !x.measured || *x.memory.Peak*had/has > memoryRoom {
		return "", false
	}
	peak := *x.memory.Peak * had / has
	return T("%d cores and %s GiB, now %d cores and %s GiB; the busiest node would reach %s of the memory", target.cores, a.count(has), from.cores, a.count(had), a.percent(&peak)), true
}

// ---- rule 3: node pools that are too large -----------------------------------------------------

func (a *advisor) pools() {
	T := a.lang.T
	covered := []string{}
	for _, x := range a.loads {
		if x.pool == nil || !x.measured {
			continue
		}
		size, nodes := float64(x.size.cores), x.machines()
		now := math.Ceil(nodes - 0.25)
		// As if every node were as busy as the busiest one was in its worst hour.
		need := max(math.Ceil(now**x.cpu.Peak/cpuRoom), math.Ceil(now**x.memory.Peak/memoryRoom))
		fewer := max(need, minPoolNodes)
		half := x.size.with(x.size.cores / 2)
		smaller := x.size.cores%2 == 0 && half.cores >= 2 && x.size.memory > 0 && *x.cpu.Peak*2 <= cpuRoom && *x.memory.Peak*2 <= memoryRoom &&
			(!strings.EqualFold(x.pool.Mode, "System") || half.cores >= systemCores) && a.prices[vmQuery(a.view, x.item.Location, half)].Hour > 0
		byCount, bySize := 0.0, 0.0 // cores
		if nodes-fewer >= minMachines {
			byCount = (nodes - fewer) * size
		}
		if smaller {
			bySize = nodes * size / 2
		}
		freed := max(byCount, bySize)
		if freed == 0 {
			continue
		}
		id := adviceID(rulePool, x.key())
		r := Recommendation{ID: id, Rule: rulePool, Confidence: confMedium, Resources: []AdviceResource{a.loadResource(x)}, Evidence: a.loadEvidence(x),
			InsteadOf: x.moved, Change: a.poolChange(x),
			Reason: T("The busiest node of the last %d days reached %s of its CPU and %s of its memory.", usageDays, a.percent(x.cpu.Peak), a.percent(x.memory.Peak))}
		if byCount >= bySize {
			r.Title = T("Run %s with %d nodes instead of %d", x.label(), int(fewer), int(now))
			cpu, memory := *x.cpu.Peak*now/fewer, *x.memory.Peak*now/fewer
			r.Calculation = append(r.Calculation, T("With %d nodes the busiest one would reach %s of its CPU and %s of its memory. The limits here are %s and %s.",
				int(fewer), a.percent(&cpu), a.percent(&memory), a.lang.Percent(fmt.Sprint(int(cpuRoom))), a.lang.Percent(fmt.Sprint(int(memoryRoom)))))
			switch {
			case !x.pool.Autoscale:
				r.Check = append(r.Check, T("The pool has a fixed number of nodes and no autoscaler: set it to %d.", int(fewer)))
			case x.pool.Min > int(fewer):
				r.Check = append(r.Check, T("The minimum of the autoscaler is %d and keeps the nodes: lower it to %d.", x.pool.Min, int(fewer)))
			default:
				r.Check = append(r.Check, T("The autoscaler may already go down to %d and does not. The requests of the pods may hold the nodes: compare them with what the pods use, and lower them first.", x.pool.Min))
			}
		} else {
			r.Title = T("Use %s instead of %s for %s", half.sku(), x.size.sku(), x.label())
			cpu, memory := *x.cpu.Peak*2, *x.memory.Peak*2
			r.Calculation = append(r.Calculation, T("On a machine of half the size the busiest node would reach %s of its CPU and %s of its memory. The limits here are %s and %s.",
				a.percent(&cpu), a.percent(&memory), a.lang.Percent(fmt.Sprint(int(cpuRoom))), a.lang.Percent(fmt.Sprint(int(memoryRoom)))))
			if x.pool.Autoscale && x.pool.Min >= int(now) {
				r.Check = append(r.Check, T("The minimum of the autoscaler is %d, so the number of nodes cannot fall. Smaller machines keep it.", x.pool.Min))
			}
			r.Check = append(r.Check, T("The size of a pool cannot be changed: add a pool of the new size, drain the old one, then delete it."),
				T("A pod that requests more than a small machine has would not start. Check the largest requests."))
		}
		r.Check = append(r.Check, T("Peaks that come less often than once in %d days are not in these numbers.", usageDays))
		if a.reserved {
			full := x.stock.fullPrice()
			if x.moved != "" {
				full = x.stock.full
			}
			saved := min(freed, full)
			if saved/size < minMachines/2 {
				if x.moved == "" {
					covered = append(covered, x.label())
				}
				continue
			}
			if x.price.Hour > 0 {
				amount := saved * x.core()
				if amount < minSaving {
					continue
				}
				r.Amount = &amount
				if saved < freed-0.01 {
					r.Calculation = append(r.Calculation, T("%s machines less, but only %s of this series pay the full price. Reservations cover the others, and they are paid either way.",
						a.count(freed/size), a.count(saved/size)))
				}
				switch {
				case bySize > byCount && saved == freed:
					r.Calculation = append(r.Calculation, T("%s nodes × half of %s per hour × %d hours = %s.", a.exact(nodes), a.rate(x.price.Hour), int(monthHours), a.cash(amount)))
				case byCount >= bySize:
					r.Calculation = append(r.Calculation, T("%s × %s per hour × %d hours = %s. The disks of the nodes come on top.", a.exact(saved/size), a.rate(x.price.Hour), int(monthHours), a.cash(amount)))
				default:
					r.Calculation = append(r.Calculation, T("%s × %s per hour × %d hours = %s.", a.exact(saved/size), a.rate(x.price.Hour), int(monthHours), a.cash(amount)))
				}
				if x.moved == "" && !a.hidden(id) {
					x.stock.demand -= freed
				}
			}
		}
		if r.Amount == nil {
			r.Unknown = a.noPrice(x)
		}
		a.emit(r)
	}
	if len(covered) > 0 {
		a.out.Notes = append(a.out.Notes, T("These node pools are hardly used too, but reservations cover them: with fewer nodes the cost would stay the same. %s.", strings.Join(covered, ", ")))
	}
}

// ---- rule 4: PostgreSQL ---------------------------------------------------------------------------

var testName = regexp.MustCompile(`(?i)(^|[^a-z])(te?st|dev|development|stage|stg|staging|qa|uat|sandbox|nonprod|lab)([^a-z]|$)`)

func (a *advisor) servers() {
	T := a.lang.T
	for _, x := range a.loads {
		if x.pool != nil {
			continue
		}
		it := x.item
		// saving frees cores and returns what that is worth, as far as no reservation covers them.
		saving := func(r *Recommendation, freed float64) (float64, bool) {
			if x.unreserved {
				return freed, true
			}
			if !a.reserved {
				return 0, true
			}
			saved := min(freed, x.stock.fullPrice())
			if saved < minMachines {
				return 0, false
			}
			if saved < freed-0.01 {
				r.Calculation = append(r.Calculation, T("%s vCores less, but only %s of this series pay the full price. Reservations cover the others, and they are paid either way.", a.count(freed), a.count(saved)))
			}
			return saved, true
		}
		price := func(r *Recommendation, saved float64) {
			if saved == 0 || x.price.Hour == 0 {
				r.Unknown = a.noPrice(x)
				return
			}
			amount := saved * x.core()
			r.Amount = &amount
			r.Calculation = append(r.Calculation, T("%s vCores × %s per hour × %d hours = %s.", a.exact(saved), a.rate(x.core()/monthHours), int(monthHours), a.cash(amount)))
		}
		half := x.size.with(x.size.cores / 2)
		if x.measured && x.size.cores%2 == 0 && half.cores >= 2 && a.prices[serverQuery(a.view, it.Location, half)].Hour > 0 &&
			*x.cpu.Peak*2 <= cpuRoom && *x.memory.Peak*2 <= memoryRoom {
			cpu, memory := *x.cpu.Peak*2, *x.memory.Peak*2
			r := Recommendation{ID: adviceID(ruleServer, it.ID), Rule: ruleServer, Title: T("Use %s instead of %s for the server %s", half.sku(), x.size.sku(), it.Name),
				Confidence: confMedium, Resources: []AdviceResource{a.loadResource(x)}, Evidence: a.loadEvidence(x), Change: a.serverChange(x),
				Reason: T("In the last %d days the server never used more than %s of its CPU and %s of its memory.", usageDays, a.percent(x.cpu.Peak), a.percent(x.memory.Peak)),
				Calculation: []string{T("On a machine of half the size the peaks would be %s of the CPU and %s of the memory. The limits here are %s and %s.", a.percent(&cpu), a.percent(&memory),
					a.lang.Percent(fmt.Sprint(int(cpuRoom))), a.lang.Percent(fmt.Sprint(int(memoryRoom))))},
				Check: []string{T("The change restarts the server. Do it in a quiet hour."),
					T("A smaller size allows fewer connections and less disk throughput. Check both."),
					T("If the size was changed in the last %d days, the measurements are of both sizes: wait.", usageDays)}}
			freed := x.units / 2
			if saved, ok := saving(&r, freed); ok {
				if doubled(it) {
					r.Calculation = append(r.Calculation, T("High availability runs a second server of the same size, so the saving is double."))
				}
				price(&r, saved)
				if !a.hidden(r.ID) {
					x.units -= freed
					if x.stock != nil {
						x.stock.demand -= freed
					}
				}
				a.emit(r)
			}
		}
		if doubled(it) && testName.MatchString(it.Name+" "+it.ResourceGroup) {
			r := Recommendation{ID: adviceID(ruleHA, it.ID), Rule: ruleHA, Title: T("Does %s need high availability?", it.Name), Confidence: confLow,
				Resources: []AdviceResource{a.loadResource(x)}, Change: a.serverChange(x),
				Evidence: []Detail{{T("High availability"), it.fact("High availability")}, {T("Resource group"), it.ResourceGroup}},
				Reason:   T("The name looks like a test server. High availability runs a second server that costs as much as the first."),
				Check:    []string{T("Only the name says that this is a test server. Ask its owner."), T("Without high availability a failure means waiting until Azure has restarted the server.")}}
			if saved, ok := saving(&r, x.units/2); ok {
				price(&r, saved)
				r.Calculation = append(r.Calculation, T("The storage of the second server comes on top and is not in the amount."))
				if !a.hidden(r.ID) {
					x.units /= 2
					if x.stock != nil {
						x.stock.demand -= x.units
					}
				}
				a.emit(r)
			}
		}
		for _, m := range a.usage[it.ID].Metrics {
			if m.Label != "Storage" || m.Peak == nil || *m.Peak >= emptyStorage || it.res.StorageGB < largeStorage {
				continue
			}
			a.emit(Recommendation{ID: adviceID(ruleStorage, it.ID), Rule: ruleStorage, Title: T("%s has much more storage than it uses", it.Name), Confidence: confInfo,
				Resources: []AdviceResource{a.loadResource(x)},
				Unknown:   T("The storage of a PostgreSQL server can grow, but not shrink."),
				Reason:    T("%s are paid for and at most %s of them are used. Good to know for the next server, or when this one is made again.", gb(it.res.StorageGB), a.percent(m.Peak)),
				Evidence:  []Detail{{T("Storage"), gb(it.res.StorageGB)}, {T("Used at the peak"), a.percent(m.Peak)}},
				Check:     []string{T("A large disk is also a fast one. Check that the server does not need its IOPS.")}})
		}
	}
}

// ---- rule 5: new reservations ------------------------------------------------------------------------

func (a *advisor) reserve() {
	if !a.reserved {
		return
	}
	T := a.lang.T
	months := []int{}
	for m := a.last - steadyMonths + 1; m <= a.last; m++ {
		months = append(months, m)
	}
	if !a.ready(months...) {
		a.gap(T("Advice on new reservations needs the costs of the last %d months, and one of them could not be read.", steadyMonths))
		return
	}
	for _, s := range a.stocks {
		left := s.fullPrice()
		if left < 1 || len(s.loads) == 0 {
			continue
		}
		gone := max(0, s.full-left) // what the recommendations before this one take away
		lowest, lowMonth := math.Inf(1), a.last
		for _, m := range months {
			sum := 0.0
			for _, x := range s.loads {
				_, _, full := a.machinesIn(x, m)
				sum += full * float64(x.size.cores)
			}
			if sum < lowest {
				lowest, lowMonth = sum, m
			}
		}
		// The days of the last 30 in which the fewest nodes ran.
		quiet := math.Inf(1)
		for d := range usageDays {
			sum := s.others - s.supply
			for _, x := range s.loads {
				switch {
				case x.pool == nil:
					sum += float64(x.size.cores)
					if doubled(x.item) {
						sum += float64(x.size.cores)
					}
				case d < len(x.daily):
					sum += x.daily[d] * float64(x.size.cores)
				}
			}
			quiet = min(quiet, sum)
		}
		steady := min(left, min(lowest, quiet)-gone)
		// The size most of it runs on; one option is enough, because a reservation covers the whole series.
		size, most := s.loads[0], 0.0
		cores := map[int]float64{}
		for _, x := range s.loads {
			if cores[x.size.cores] += x.units; cores[x.size.cores] > most {
				size, most = x, cores[x.size.cores]
			}
		}
		unit := float64(size.size.cores)
		if size.pool == nil {
			unit = 1
		}
		n := math.Floor(steady/unit + 0.05)
		if n < 1 {
			if left >= unit {
				a.out.Notes = append(a.out.Notes, T("%s: %s cores pay the full price now, but not in each of the last %d months. That is too early for a reservation.", s.label, a.count(left), steadyMonths))
			}
			continue
		}
		p := size.price
		what := size.size.sku()
		title := T("Reserve %d × %s", int(n), what)
		if size.pool == nil {
			title = T("Reserve %d vCores for PostgreSQL %s", int(n), size.size.series())
		}
		unitName := size.size.meter()
		if size.pool == nil {
			unitName = "vCore"
		}
		lowestText := T("The lowest of these is %s cores, which is %d × %s.", a.count(steady), int(n), unitName)
		if gone >= 0.05 {
			lowestText = T("The lowest of these, less the %s cores the other recommendations take away: %s cores, which is %d × %s.", a.count(gone), a.count(steady), int(n), unitName)
		}
		r := Recommendation{ID: adviceID(ruleReserve, s.label, s.region), Rule: ruleReserve, Title: title, Confidence: confMedium,
			Reason: T("This much ran at the full price in each of the last %d months, and would still run after the other recommendations.", steadyMonths),
			Evidence: []Detail{{T("At the full price now"), T("%s cores", a.count(s.full))}, {T("Left after the other recommendations"), T("%s cores", a.count(left))},
				{T("Lowest month"), T("%s: %s cores", monthLabel(a.lang, a.view.Months[lowMonth].Key), a.count(lowest))},
				{T("Lowest day of the last %d", usageDays), T("%s cores", a.count(quiet))}},
			Calculation: []string{lowestText},
			Check: []string{T("Do the other recommendations first. A reservation that is too large is paid for its whole term."),
				T("Ask the teams whether this will run for the whole term, and choose the shared scope so that every subscription can use it.")}}
		for _, x := range s.loads {
			if x.moved == "" {
				r.Resources = append(r.Resources, a.loadResource(x))
			}
		}
		full := n * p.Hour * monthHours
		for _, o := range []struct {
			years int
			price float64
		}{{1, p.Year1}, {3, p.Year3}} {
			if p.Hour > 0 && o.price > 0 {
				cost := n * o.price / float64(o.years*12)
				r.Options = append(r.Options, AdviceOption{Years: o.years, Cost: cost, Amount: full - cost})
			}
		}
		if len(r.Options) == 0 {
			r.Unknown = a.noPrice(size)
			a.emit(r)
			continue
		}
		first := r.Options[0]
		if first.Amount < minSaving {
			continue
		}
		r.Amount = &first.Amount
		r.Calculation = append(r.Calculation, T("Without a reservation: %d × %s per hour × %d hours = %s.", int(n), a.rate(p.Hour), int(monthHours), a.cash(full)))
		for _, o := range r.Options {
			if o.Years == 1 {
				r.Calculation = append(r.Calculation, T("Reserved for 1 year: %s a month, %s less.", a.cash(o.Cost), a.cash(o.Amount)))
			} else {
				r.Calculation = append(r.Calculation, T("Reserved for %d years: %s a month, %s less.", o.Years, a.cash(o.Cost), a.cash(o.Amount)))
			}
		}
		if len(r.Options) > 1 {
			r.Calculation = append(r.Calculation, T("The total counts the shorter term."))
		}
		if len(s.loads) == 1 && s.loads[0].pool != nil {
			r.Change = a.poolChange(s.loads[0])
		}
		a.emit(r)
	}
}

// ---- rule 6: growth --------------------------------------------------------------------------------------

// growing are the kinds that are charged by the amount of data, so they rise by themselves.
var growing = []string{"loganalytics", "appinsights", "prometheus", "storage", "backup", "snapshot", "acr"}

func (a *advisor) growth() {
	T := a.lang.T
	before := []int{a.last - 3, a.last - 2, a.last - 1}
	if !a.ready(append(before, a.last)...) {
		return
	}
	rise := func(cost []float64) (float64, bool) {
		base := (cost[before[0]] + cost[before[1]] + cost[before[2]]) / 3
		now := cost[a.last]
		return now - base, now >= base*growthFactor && now-base >= growthAmount && now > cost[a.last-1]*1.03 // and still rises
	}
	put := func(it *Item, title, name, detail, id string, cost []float64, causes func(from, to int) []cause) {
		d, ok := rise(cost)
		if !ok {
			return
		}
		r := Recommendation{ID: adviceID(ruleGrowth, id), Rule: ruleGrowth, Title: title, Confidence: confInfo,
			Resources: []AdviceResource{a.resource(it, name, detail, cost)},
			Unknown:   T("What can be saved depends on what the data is for."),
			Reason:    T("%s cost %s more than the average of the three months before.", monthLabel(a.lang, a.out.Month), a.cash(d)),
			Change:    a.changed(cost, causes)}
		for _, m := range append(before, a.last) {
			r.Evidence = append(r.Evidence, Detail{monthLabel(a.lang, a.view.Months[m].Key), a.cash(cost[m])})
		}
		switch it.Kind {
		case "loganalytics", "appinsights", "prometheus":
			r.Check = []string{T("Look for the table or the metric that grew, then at the log level, the daily cap and the retention.")}
		case kindPVC:
			r.Check = []string{T("Look at the namespaces with the largest disks, and at snapshots and claims of workloads that are gone.")}
		default:
			r.Check = []string{T("Look at what is kept and for how long. Rules can move old data to a cheaper tier or delete it.")}
		}
		a.emit(r)
	}
	claims := map[string][]*Item{}
	names := []string{}
	for _, it := range a.view.Items {
		if it.Listed && slices.Contains(growing, it.Kind) {
			put(it, T("%s costs more and more", it.Name), it.Name, it.fact("SKU"), it.ID, it.Cost, nil)
		}
		if c := it.fact("Cluster"); it.Kind == kindPVC && c != "" {
			if claims[c] == nil {
				names = append(names, c)
			}
			claims[c] = append(claims[c], it)
		}
	}
	sort.Strings(names)
	for _, c := range names {
		list := claims[c]
		cost := make([]float64, len(a.view.Months))
		for _, it := range list {
			for m, v := range it.Cost {
				cost[m] += v
			}
		}
		causes := func(from, to int) []cause {
			fresh, gone, added, saved := 0, 0, 0.0, 0.0
			spaces := map[string]float64{}
			for _, it := range list {
				was, is := it.Cost[from], it.Cost[to]
				switch {
				case was < 0.005 && is >= 0.005:
					fresh, added = fresh+1, added+is
				case was >= 0.005 && is < 0.005:
					gone, saved = gone+1, saved-was
				}
				if s := it.fact("Namespace"); s != "" {
					spaces[s] += it.Cost[to] - it.Cost[from]
				}
			}
			out := []cause{}
			if fresh > 0 {
				out = append(out, cause{amount: added, text: T("New disks, those deleted since included: %d, %s.", fresh, a.signed(added))})
			}
			if gone > 0 {
				out = append(out, cause{amount: saved, text: T("Disks that are not charged any more: %d, %s.", gone, a.signed(saved))})
			}
			top := ""
			for s, d := range spaces {
				if top == "" || math.Abs(d) > math.Abs(spaces[top]) || d == spaces[top] && s < top {
					top = s
				}
			}
			if top != "" {
				out = append(out, cause{amount: spaces[top], text: T("The namespace %s has the largest part: %s.", top, a.signed(spaces[top])), overlaps: true})
			}
			return out
		}
		put(list[0], T("The disks of %s cost more and more", c), T("The disks of %s", c), T("PVC (disk)"), "pvc:"+c, cost, causes)
	}
}
