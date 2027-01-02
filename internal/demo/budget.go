package demo

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/ruchany13/kube-palamar/internal/bgm"
	"github.com/ruchany13/kube-palamar/internal/core/server"
)

type budgetFile struct {
	Currency string `yaml:"currency"`
	// Prices are by size, for both services: per hour, and a reservation of one and three years.
	Prices map[string]struct {
		Hour    float64 `yaml:"hour"`
		Year1   float64 `yaml:"year1"`
		Year3   float64 `yaml:"year3"`
		Storage float64 `yaml:"storage"`
	} `yaml:"prices"`
	Subscriptions []struct {
		ID          string           `yaml:"id"`
		Name        string           `yaml:"name"`
		CostsDenied bool             `yaml:"costs_denied"`
		Resources   []budgetResource `yaml:"resources"`
		Charges     []budgetResource `yaml:"charges"`
	} `yaml:"subscriptions"`
}

type budgetResource struct {
	bgm.Resource `yaml:",inline"`
	Group        string                `yaml:"group"`
	Cost         []float64             `yaml:"cost"`
	Usage        map[string][2]float64 `yaml:"usage"` // average, peak
	PoolUsage    map[string]struct {   // by node pool
		Nodes  []float64  `yaml:"nodes"` // per day, repeated over the period
		Peak   float64    `yaml:"peak"`
		CPU    [2]float64 `yaml:"cpu"`
		Memory [2]float64 `yaml:"memory"`
		Young  int        `yaml:"days"` // 0: older than the period
	} `yaml:"pool_usage"`
	DetachedAgo int       `yaml:"detached_days_ago"`
	Covered     *struct { // by reservations: how many machines on average, per month
		Meter    string    `yaml:"meter"`
		Machines []float64 `yaml:"machines"`
	} `yaml:"covered"`
	Meter       string    `yaml:"meter"`  // of a reservation order
	Bought      float64   `yaml:"bought"` // how many it is for
	Product     string    `yaml:"product"`
	DeletedAgo  int       `yaml:"deleted_days_ago"` // 0: Azure does not know when
	Reservation *struct { // nil: the login may not read this order
		Name     string          `yaml:"name"`
		Quantity int             `yaml:"quantity"`
		Days     int             `yaml:"expires_in_days"`
		Renews   bool            `yaml:"renews"`
		Used     map[int]float64 `yaml:"used"`
	} `yaml:"reservation"`
}

const reservationOrders = "microsoft.capacity/reservationorders"

func (r budgetResource) id(sub string) string {
	if r.Name == "" {
		return ""
	}
	if r.Type == reservationOrders {
		return "/providers/" + r.Type + "/" + r.Name
	}
	return "/subscriptions/" + sub + "/resourceGroups/" + r.Group + "/providers/" + r.Type + "/" + r.Name
}

// budget is bgm's Backend on budget.yaml.
type budget struct {
	file  budgetFile
	delay time.Duration
}

var _ bgm.Backend = (*budget)(nil)

func loadBudget(path string, delay time.Duration) (*budget, error) {
	b := &budget{delay: delay}
	return b, load(path, &b.file)
}

func (b *budget) Subscriptions(context.Context) ([]bgm.Subscription, error) {
	out := []bgm.Subscription{}
	for _, s := range b.file.Subscriptions {
		out = append(out, bgm.Subscription{ID: s.ID, Name: s.Name})
	}
	return out, nil
}

func (b *budget) Resources(_ context.Context, sub string) ([]bgm.Resource, error) {
	out := []bgm.Resource{}
	for _, s := range b.file.Subscriptions {
		if s.ID != sub {
			continue
		}
		for _, r := range s.Resources {
			res := r.Resource
			res.ID, res.ResourceGroup, res.Location = r.id(sub), r.Group, "westeurope"
			if r.DetachedAgo > 0 {
				res.Detached = time.Now().UTC().AddDate(0, 0, -r.DetachedAgo).Format(time.RFC3339)
			}
			out = append(out, res)
		}
		return out, nil
	}
	return nil, server.NotFound("The subscription does not exist.")
}

func (b *budget) Costs(_ context.Context, sub string, first, _ time.Time) (bgm.MonthCost, error) {
	time.Sleep(b.delay)
	now := time.Now().UTC()
	month := 6 - ((now.Year()-first.Year())*12 + int(now.Month()) - int(first.Month()))
	out := bgm.MonthCost{Currency: b.file.Currency, Rows: []bgm.CostRow{}}
	for _, s := range b.file.Subscriptions {
		if s.ID != sub {
			continue
		}
		if s.CostsDenied {
			return bgm.MonthCost{}, server.Errf(http.StatusForbidden, "RBACAccessDenied: The client does not have authorization to perform action.")
		}
		for _, r := range append(append([]budgetResource{}, s.Resources...), s.Charges...) {
			if month >= 0 && month < len(r.Cost) && r.Cost[month] != 0 {
				// Cost Management writes IDs in lowercase, Resource Graph does not.
				out.Rows = append(out.Rows, bgm.CostRow{ID: strings.ToLower(r.id(sub)), Type: strings.ToLower(r.Type), Cost: r.Cost[month]})
			}
		}
	}
	return out, nil
}

func (b *budget) Reservations(context.Context) ([]bgm.Reservation, error) {
	out := []bgm.Reservation{}
	for _, s := range b.file.Subscriptions {
		for _, r := range s.Charges {
			if v := r.Reservation; v != nil {
				out = append(out, bgm.Reservation{Order: r.id(s.ID), Name: v.Name, Quantity: v.Quantity, Renews: v.Renews, State: "Succeeded",
					Expires: time.Now().AddDate(0, 0, v.Days).Format("2006-01-02"), Scope: "Shared", Used: v.Used})
			}
		}
	}
	return out, nil
}

func (b *budget) Products(_ context.Context, sub string, _, _ time.Time) (map[string]string, error) {
	out := map[string]string{}
	for _, s := range b.file.Subscriptions {
		for _, r := range s.Charges {
			if s.ID == sub && r.Product != "" {
				out[r.id(sub)] = r.Product
			}
		}
	}
	return out, nil
}

func (b *budget) Covered(_ context.Context, sub string, first, _ time.Time) ([]bgm.Covered, error) {
	now := time.Now().UTC()
	month := 6 - ((now.Year()-first.Year())*12 + int(now.Month()) - int(first.Month()))
	end := first.AddDate(0, 1, 0)
	if today := now.Truncate(24 * time.Hour); today.Before(end) {
		end = today
	}
	hours := max(end.Sub(first).Hours(), 24)
	out := []bgm.Covered{}
	for _, s := range b.file.Subscriptions {
		if s.ID != sub || month < 0 {
			continue
		}
		for _, r := range s.Resources {
			if c := r.Covered; c != nil && month < len(c.Machines) && c.Machines[month] > 0 {
				out = append(out, bgm.Covered{ID: strings.ToLower(r.id(sub)), Meter: c.Meter, Quantity: c.Machines[month] * hours})
			}
		}
		for _, r := range s.Charges {
			if r.Meter != "" && month < len(r.Cost) && r.Cost[month] > 0 {
				out = append(out, bgm.Covered{ID: strings.ToLower(r.id(sub)), Meter: r.Meter, Quantity: r.Bought, Cost: r.Cost[month]})
			}
		}
	}
	return out, nil
}

func (b *budget) Deletions(context.Context, string) (map[string]time.Time, error) {
	return nil, nil
}

func (b *budget) Deleted(_ context.Context, id string, _, _ time.Time) (time.Time, error) {
	for _, s := range b.file.Subscriptions {
		for _, r := range s.Charges {
			if r.DeletedAgo > 0 && strings.EqualFold(r.id(s.ID), id) {
				return time.Now().UTC().AddDate(0, 0, -r.DeletedAgo), nil
			}
		}
	}
	return time.Time{}, nil
}

func (b *budget) Price(_ context.Context, q bgm.PriceQuery) (bgm.Price, error) {
	p, ok := b.file.Prices[q.Size]
	if !ok {
		return bgm.Price{}, nil
	}
	return bgm.Price{Location: "EU West", Hour: p.Hour, Year1: p.Year1, Year3: p.Year3, Storage: p.Storage}, nil
}

func (b *budget) Metrics(_ context.Context, id string, _ []string, from, _ time.Time) (map[string]bgm.Stat, error) {
	out := map[string]bgm.Stat{}
	for _, s := range b.file.Subscriptions {
		for _, r := range s.Resources {
			if r.id(s.ID) == id {
				for name, u := range r.Usage {
					out[name] = bgm.Stat{Average: ptr(u[0]), Peak: ptr(u[1]), Since: from}
				}
			}
		}
	}
	return out, nil
}

func (b *budget) NodePools(_ context.Context, id string, from, to time.Time) (map[string]bgm.PoolUsage, error) {
	out := map[string]bgm.PoolUsage{}
	days := int(to.Sub(from).Hours()+23) / 24
	for _, s := range b.file.Subscriptions {
		for _, r := range s.Resources {
			if r.id(s.ID) != id {
				continue
			}
			for name, u := range r.PoolUsage {
				p := bgm.PoolUsage{CPU: bgm.Stat{Average: ptr(u.CPU[0]), Peak: ptr(u.CPU[1])}, Memory: bgm.Stat{Average: ptr(u.Memory[0]), Peak: ptr(u.Memory[1])}, Since: from}
				if u.Young > 0 {
					p.Since = to.AddDate(0, 0, -u.Young)
				}
				sum := 0.0
				for d := range days {
					n := u.Nodes[d%len(u.Nodes)]
					p.Daily = append(p.Daily, n)
					sum += n
				}
				p.Nodes = bgm.Stat{Average: ptr(sum / float64(days)), Peak: ptr(u.Peak)}
				out[name] = p
			}
		}
	}
	return out, nil
}
