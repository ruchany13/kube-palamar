package bgm

import (
	"context"
	"slices"
	"sort"
	"strings"
)

// SubTotal is one subscription of a View.
type SubTotal struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Count int       `json:"count"` // resources that exist
	Cost  []float64 `json:"cost"`
	// Problem says why some of it is missing from the View.
	Problem string `json:"problem,omitempty"`
}

// Subscriptions lists what the login can read and remembers the names for the reports.
func (s *Service) Subscriptions(ctx context.Context) ([]Subscription, error) {
	list, err := s.backend.Subscriptions(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range list {
		s.names[strings.ToLower(x.ID)] = x.Name
	}
	return list, nil
}

func (s *Service) name(subscription string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.names[subscription]; n != "" {
		return n
	}
	return subscription
}

// Views is the Inventory of several subscriptions as one.
func (s *Service) Views(subscriptions []string, refresh bool) View {
	views := make([]View, len(subscriptions))
	for i, sub := range subscriptions {
		views[i] = s.Inventory(sub, refresh)
	}
	return s.merged(views)
}

func (s *Service) merged(views []View) View {
	v := merge(views, s.name)
	if v.coveredErr != "" {
		for i := range v.Kinds {
			if k := &v.Kinds[i]; k.Key == kindReservation {
				k.Warning = strings.TrimSpace("What used them could not be read, so their price is not shared out: " + v.coveredErr + " " + k.Warning)
			}
		}
	}
	spread(&v, s.now())
	sortByCost(&v)
	return v
}

// merge adds subscriptions up. What cannot be added is left out and named: a subscription that could not be
// read, one billed in another currency, and the costs of one whose costs the login may not read.
func merge(views []View, name func(string) string) View {
	out := View{Notes: []string{}, Months: []Month{}, Kinds: []KindRow{}, Items: []*Item{}, Subscriptions: []SubTotal{}}
	newest := ""
	for _, v := range views {
		out.Loading = out.Loading || v.Loading
		if out.Currency == "" && v.Error == "" {
			out.Currency = v.Currency
		}
		if n := len(v.Months); n > 0 {
			newest = max(newest, v.Months[n-1].Key)
		}
	}

	// costless: no month could be read, so its amounts are unknown and must not hide those of the others.
	costless := func(v View) string {
		msg := ""
		for _, m := range v.Months {
			if m.State != "error" {
				return ""
			}
			msg = m.Error
		}
		return msg
	}
	used := []View{} // whose resources are shown
	paid := []View{} // whose months count
	for _, v := range views {
		t := SubTotal{ID: v.Subscription, Name: name(v.Subscription), Cost: make([]float64, len(v.Months))}
		switch {
		case len(v.Months) == 0 || v.Months[len(v.Months)-1].Key != newest:
			// The month changed while it was being read: it is read again once it is done.
			out.Loading = true
		case v.Error != "":
			t.Problem = "The resources could not be read: " + v.Error
		case v.Currency != "" && v.Currency != out.Currency:
			t.Problem = "It is billed in " + v.Currency + ", the others in " + out.Currency + ". Pick it alone to see it."
		default:
			used = append(used, v)
			if msg := costless(v); msg != "" {
				t.Problem = "No costs: " + msg
			} else {
				paid = append(paid, v)
			}
			for _, k := range v.Kinds {
				t.Count += k.Count
				for m, c := range k.Cost {
					t.Cost[m] += c
				}
			}
		}
		out.Subscriptions = append(out.Subscriptions, t)
	}
	if len(used) == 0 && len(out.Subscriptions) > 0 && !out.Loading {
		problems := []string{}
		for _, t := range out.Subscriptions {
			problems = append(problems, t.Problem)
		}
		out.Error = strings.TrimPrefix(strings.Join(slices.Compact(problems), " "), "The resources could not be read: ")
	}
	if len(paid) == 0 {
		paid = used
	}
	if len(paid) == 0 {
		paid = views[:min(1, len(views))]
	}
	for i := range paid[0].Months {
		m := paid[0].Months[i]
		m.State, m.Error, m.Fetched = "ok", "", nil
		problems := []string{}
		for _, v := range paid {
			x := v.Months[i]
			if x.State == "error" {
				msg := x.Error
				if len(paid) > 1 {
					msg = name(v.Subscription) + ": " + msg
				}
				problems = append(problems, msg)
			}
			if x.State == "loading" {
				m.State = "loading"
			}
			if x.Fetched != nil && (m.Fetched == nil || x.Fetched.Before(*m.Fetched)) {
				m.Fetched = x.Fetched // the oldest reading: no amount is older
			}
		}
		if m.State == "ok" && len(problems) > 0 {
			m.State, m.Error = "error", strings.Join(problems, " ")
		}
		out.Months = append(out.Months, m)
	}

	// A note every subscription has (a cluster that does not answer) is about none in particular.
	times := map[string]int{}
	for _, v := range used {
		for _, n := range v.Notes {
			times[n]++
		}
	}
	for _, v := range used {
		for _, n := range v.Notes {
			if times[n] < len(used) {
				n = name(v.Subscription) + ": " + n
			}
			if !slices.Contains(out.Notes, n) {
				out.Notes = append(out.Notes, n)
			}
		}
	}

	kinds := map[string]int{}
	items := map[string]*Item{}
	for _, v := range used {
		for _, k := range v.Kinds {
			i, ok := kinds[k.Key]
			if !ok {
				kinds[k.Key] = len(out.Kinds)
				k.Cost = append([]float64{}, k.Cost...)
				out.Kinds = append(out.Kinds, k)
				continue
			}
			to := &out.Kinds[i]
			to.Count += k.Count
			to.Unlisted += k.Unlisted
			for m, c := range k.Cost {
				to.Cost[m] += c
			}
			if to.Warning == "" {
				to.Warning = k.Warning
			}
		}
		for _, it := range v.Items {
			it.Subscription = v.Subscription
			if it.Kind == kindUnassigned && len(used) > 1 {
				it.ID += "@" + v.Subscription // the same charge in another subscription is another row
			}
			id := strings.ToLower(it.ID)
			if same := items[id]; same != nil { // an order whose bill moved to another subscription
				for m, c := range it.Cost {
					same.Cost[m] += c
				}
				for i := range out.Kinds {
					if out.Kinds[i].Key == it.Kind && it.Listed {
						out.Kinds[i].Count--
					}
				}
				continue
			}
			items[id] = it
			out.Items = append(out.Items, it)
		}
	}
	for _, v := range used {
		if out.coveredErr == "" {
			out.coveredErr = v.coveredErr
		}
		for m, rows := range v.covered {
			if out.covered == nil {
				out.covered = make([][]Covered, len(v.covered))
			}
			out.covered[m] = append(out.covered[m], rows...)
		}
	}
	sortByCost(&out)
	return out
}

func sortByCost(v *View) {
	sort.SliceStable(v.Kinds, func(a, b int) bool { return total(v.Kinds[a].Cost) > total(v.Kinds[b].Cost) })
	sort.SliceStable(v.Items, func(a, b int) bool { return total(v.Items[a].Cost) > total(v.Items[b].Cost) })
	for _, it := range v.Items {
		sort.SliceStable(it.Parts, func(a, b int) bool { return total(it.Parts[a].Cost) > total(it.Parts[b].Cost) })
	}
}
