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
	Currency      string `yaml:"currency"`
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
}

func (r budgetResource) id(sub string) string {
	if r.Name == "" {
		return ""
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

func (b *budget) Metrics(_ context.Context, id string, _ []string, _, _ time.Time) (map[string]bgm.Stat, error) {
	out := map[string]bgm.Stat{}
	for _, s := range b.file.Subscriptions {
		for _, r := range s.Resources {
			if r.id(s.ID) == id {
				for name, u := range r.Usage {
					out[name] = bgm.Stat{Average: ptr(u[0]), Peak: ptr(u[1])}
				}
			}
		}
	}
	return out, nil
}
