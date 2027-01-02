// Package bgm is the Budget Manager: what a subscription contains, grouped by kind, and what each kind and
// each resource cost in the last months. It only reads. The list comes from Azure Resource Graph, the
// amounts from Cost Management and the usage of a database or a node pool from Azure Monitor, all with the `az login`
// session.
package bgm

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"

	"github.com/ruchany13/kube-palamar/internal/core/keyvault"
)

// Subscription is one the login can read.
type Subscription struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Resource is one row of Resource Graph with the few properties the pages show. Tags are not read, except
// for three of AKS: the claim a disk was created for (two tags) and the node pool of a scale set.
type Resource struct {
	ID            string `json:"id" yaml:"id"`
	Name          string `json:"name" yaml:"name"`
	Type          string `json:"type" yaml:"type"`
	Location      string `json:"location" yaml:"location"`
	ResourceGroup string `json:"resourceGroup" yaml:"resource_group"`
	SKU           string `json:"skuName" yaml:"sku"`
	Tier          string `json:"skuTier" yaml:"tier"`
	PropertySKU   string `json:"propertySku" yaml:"property_sku"`
	NodeGroup     string `json:"nodeResourceGroup" yaml:"node_resource_group"`
	Kubernetes    string `json:"kubernetesVersion" yaml:"kubernetes_version"`
	Version       string `json:"engineVersion" yaml:"engine_version"`
	Power         string `json:"powerState" yaml:"power_state"`
	State         string `json:"resourceState" yaml:"resource_state"`
	HA            string `json:"haMode" yaml:"ha_mode"`
	DiskGB        int    `json:"diskGB" yaml:"disk_gb"`
	DiskState     string `json:"diskState" yaml:"disk_state"`
	StorageGB     int    `json:"storageGB" yaml:"storage_gb"`
	PVC           string `json:"pvcName" yaml:"pvc"`
	PVCNamespace  string `json:"pvcNamespace" yaml:"pvc_namespace"`

	NodePool  string      `json:"nodePool" yaml:"node_pool"` // of a scale set
	Capacity  int         `json:"capacity" yaml:"capacity"`  // of a scale set: its nodes now
	NodePools []AgentPool `json:"nodePools" yaml:"node_pools"`

	Created  string `json:"created" yaml:"created"`   // of a disk or a scale set, RFC 3339
	Detached string `json:"detached" yaml:"detached"` // of a disk: when it was last attached or detached
	IPState  string `json:"ipState" yaml:"ip_state"`  // of a public IP: Unused when nothing has it
}

const resourceQuery = `resources
| project id, name, type, location, resourceGroup,
  skuName = tostring(sku.name),
  skuTier = tostring(sku.tier),
  propertySku = iff(type =~ 'microsoft.compute/virtualmachines', tostring(properties.hardwareProfile.vmSize),
    trim(' ', strcat(tostring(properties.sku.name), ' ', tostring(properties.sku.capacity)))),
  nodeResourceGroup = tostring(properties.nodeResourceGroup),
  kubernetesVersion = tostring(properties.kubernetesVersion),
  engineVersion = tostring(properties.version),
  powerState = replace_string(strcat(tostring(properties.powerState.code), tostring(properties.extended.instanceView.powerState.code)), 'PowerState/', ''),
  resourceState = tostring(properties.state),
  haMode = tostring(properties.highAvailability.mode),
  diskGB = toint(properties.diskSizeGB),
  diskState = tostring(properties.diskState),
  storageGB = toint(properties.storage.storageSizeGB),
  pvcName = tostring(tags['kubernetes.io-created-for-pvc-name']),
  pvcNamespace = tostring(tags['kubernetes.io-created-for-pvc-namespace']),
  nodePool = tostring(tags['aks-managed-poolName']),
  capacity = toint(sku.capacity),
  nodePools = properties.agentPoolProfiles,
  created = tostring(properties.timeCreated),
  detached = tostring(properties.LastOwnershipUpdateTime),
  ipState = iff(type =~ 'microsoft.network/publicipaddresses' and isempty(properties.ipConfiguration) and isempty(properties.natGateway), 'Unused', '')
| order by id asc`

// CostRow is what one resource cost in one month. ID is empty for charges that belong to no resource.
type CostRow struct {
	ID   string  `json:"id"`
	Type string  `json:"type"`
	Cost float64 `json:"cost"`
}

// MonthCost is a subscription's cost of one month.
type MonthCost struct {
	Currency string    `json:"currency"`
	Rows     []CostRow `json:"rows"`
}

// Stat summarises a metric over a period. Average is the mean of the hourly averages, Peak the highest
// hourly maximum; both are nil when Azure has no data.
type Stat struct {
	Average *float64 `json:"average"`
	Peak    *float64 `json:"peak"`
	// Since is the first hour with a value.
	Since time.Time `json:"since,omitzero"`
}

// Backend is what the pages need from Azure; tests and the demo use a fake.
type Backend interface {
	Subscriptions(ctx context.Context) ([]Subscription, error)
	Resources(ctx context.Context, subscription string) ([]Resource, error)
	// Costs is the actual cost from the first to the last day (inclusive).
	Costs(ctx context.Context, subscription string, first, last time.Time) (MonthCost, error)
	Metrics(ctx context.Context, resourceID string, names []string, from, to time.Time) (map[string]Stat, error)
	// NodePools is the usage of a cluster by the name of its node pools.
	NodePools(ctx context.Context, clusterID string, from, to time.Time) (map[string]PoolUsage, error)
	Reservations(ctx context.Context) ([]Reservation, error)
	Covered(ctx context.Context, subscription string, first, last time.Time) ([]Covered, error)
	Products(ctx context.Context, subscription string, first, last time.Time) (map[string]string, error)
	// Deletions are those of the last days, by lowercase ID; Deleted looks further back for one resource and
	// returns the zero time when nothing is known.
	Deletions(ctx context.Context, subscription string) (map[string]time.Time, error)
	Deleted(ctx context.Context, id string, from, to time.Time) (time.Time, error)
	// Price is the public list price; it is asked for without the login.
	Price(ctx context.Context, q PriceQuery) (Price, error)
}

// Azure is the real Backend. Every request is a read; the queries are POST because of their bodies.
type Azure struct {
	client *arm.Client
	host   string
	// sleep is replaced in tests.
	sleep func(context.Context, time.Duration) error
	// public is for the price list: it knows no token.
	public policy.Transporter
}

// NewAzure uses the `az login` session.
func NewAzure() (*Azure, error) {
	cred, err := keyvault.Credential()
	if err != nil {
		return nil, err
	}
	return newAzure(cred, nil)
}

func newAzure(cred azcore.TokenCredential, transport policy.Transporter) (*Azure, error) {
	o := &arm.ClientOptions{
		// By default the SDK registers a missing resource provider in the subscription: a write.
		DisableRPRegistration: true,
	}
	o.Transport = transport
	// 429 is left to call: Cost Management puts the wait in headers of its own, and retrying earlier uses
	// up more of a quota the whole tenant shares.
	o.Retry.StatusCodes = []int{http.StatusRequestTimeout, http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout}
	c, err := arm.NewClient("palamar-bgm", "v1.0.0", cred, o)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(c.Endpoint())
	if err != nil {
		return nil, err
	}
	a := &Azure{client: c, host: u.Host, sleep: sleep, public: transport}
	if transport == nil {
		a.public = &http.Client{Timeout: priceTimeout}
	}
	return a, nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

const (
	maxWaits = 6
	maxWait  = 2 * time.Minute
)

// Throttled: Azure asked to wait longer than a page can reasonably take.
type Throttled struct{ Wait time.Duration }

func (e *Throttled) Error() string {
	return fmt.Sprintf("Azure limits how often costs can be read, for the whole tenant. Try again in %s.", e.Wait.Round(time.Second))
}

// retryAfter is the longest wait among the Retry-After headers (Cost Management sends one per quota, such as
// x-ms-ratelimit-microsoft.costmanagement-entity-retry-after).
func retryAfter(h http.Header) time.Duration {
	longest := 0
	for k, v := range h {
		if len(v) == 0 || !strings.HasSuffix(strings.ToLower(k), "retry-after") {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSpace(v[0])); err == nil && n > longest {
			longest = n
		}
	}
	if longest == 0 {
		return 20 * time.Second
	}
	return time.Duration(longest) * time.Second
}

// call sends a request to a path (or a nextLink) of Resource Manager and decodes the answer.
func (a *Azure) call(ctx context.Context, method, target string, body, out any) error {
	if strings.HasPrefix(target, "/") {
		target = strings.TrimRight(a.client.Endpoint(), "/") + target
	}
	// The request carries the user's token: never follow a link to another host.
	if u, err := url.Parse(target); err != nil || u.Scheme != "https" || u.Host != a.host {
		return fmt.Errorf("Azure answered with a link to an unexpected address")
	}
	for try := 0; ; try++ {
		req, err := runtime.NewRequest(ctx, method, target)
		if err != nil {
			return err
		}
		req.Raw().Header.Set("Accept", "application/json")
		if body != nil {
			if err := runtime.MarshalAsJSON(req, body); err != nil {
				return err
			}
		}
		resp, err := a.client.Pipeline().Do(req)
		if err != nil {
			return err
		}
		switch resp.StatusCode {
		case http.StatusOK:
			return runtime.UnmarshalAsJSON(resp, out)
		case http.StatusNoContent:
			runtime.Drain(resp)
			return nil
		case http.StatusTooManyRequests:
			wait := retryAfter(resp.Header)
			runtime.Drain(resp)
			if wait > maxWait || try >= maxWaits {
				return &Throttled{Wait: wait}
			}
			if err := a.sleep(ctx, wait); err != nil {
				return err
			}
		default:
			return runtime.NewResponseError(resp)
		}
	}
}

// Subscriptions lists the enabled subscriptions of the login's current tenant.
func (a *Azure) Subscriptions(ctx context.Context) ([]Subscription, error) {
	out := []Subscription{}
	next := "/subscriptions?api-version=2022-12-01"
	for next != "" {
		var page struct {
			Value []struct {
				ID    string `json:"subscriptionId"`
				Name  string `json:"displayName"`
				State string `json:"state"`
			} `json:"value"`
			NextLink string `json:"nextLink"`
		}
		if err := a.call(ctx, http.MethodGet, next, nil, &page); err != nil {
			return nil, err
		}
		for _, s := range page.Value {
			if s.State != "Disabled" && s.State != "Deleted" {
				out = append(out, Subscription{ID: s.ID, Name: s.Name})
			}
		}
		next = page.NextLink
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// Resources reads the subscription's resources from Resource Graph.
func (a *Azure) Resources(ctx context.Context, subscription string) ([]Resource, error) {
	out := []Resource{}
	err := query(ctx, a, subscription, resourceQuery, func(r Resource) { out = append(out, r) })
	if err != nil {
		return nil, err
	}
	return out, nil
}

// query asks Resource Graph and hands over every row of every page.
func query[T any](ctx context.Context, a *Azure, subscription, text string, row func(T)) error {
	token := ""
	for {
		options := map[string]any{"resultFormat": "objectArray", "$top": 1000}
		if token != "" {
			options["$skipToken"] = token
		}
		var page struct {
			Data      []T    `json:"data"`
			SkipToken string `json:"$skipToken"`
		}
		err := a.call(ctx, http.MethodPost, "/providers/Microsoft.ResourceGraph/resources?api-version=2022-10-01",
			map[string]any{"subscriptions": []string{subscription}, "query": text, "options": options}, &page)
		if err != nil {
			return err
		}
		for _, r := range page.Data {
			row(r)
		}
		if token = page.SkipToken; token == "" {
			return nil
		}
	}
}

// Costs asks for one total per resource.
func (a *Azure) Costs(ctx context.Context, subscription string, first, last time.Time) (MonthCost, error) {
	return a.costs(ctx, subscription, first, last, "ResourceType")
}

// costs asks for one total per resource and value of another dimension, which becomes the rows' Type. The
// answer names its columns, so their order does not matter.
func (a *Azure) costs(ctx context.Context, subscription string, first, last time.Time, by string) (MonthCost, error) {
	dimension := func(name string) map[string]string { return map[string]string{"type": "Dimension", "name": name} }
	body := map[string]any{
		"type": "ActualCost", "timeframe": "Custom",
		"timePeriod": map[string]string{"from": first.Format("2006-01-02") + "T00:00:00Z", "to": last.Format("2006-01-02") + "T23:59:59Z"},
		"dataset": map[string]any{
			"granularity": "None",
			"aggregation": map[string]any{"totalCost": map[string]string{"name": "Cost", "function": "Sum"}},
			"grouping":    []any{dimension("ResourceId"), dimension(by)},
		},
	}
	out := MonthCost{Rows: []CostRow{}}
	next := "/subscriptions/" + url.PathEscape(subscription) + "/providers/Microsoft.CostManagement/query?api-version=2023-03-01&$top=5000"
	for next != "" {
		var page struct {
			Properties struct {
				NextLink string `json:"nextLink"`
				Columns  []struct {
					Name string `json:"name"`
				} `json:"columns"`
				Rows [][]any `json:"rows"`
			} `json:"properties"`
		}
		if err := a.call(ctx, http.MethodPost, next, body, &page); err != nil {
			return MonthCost{}, err
		}
		col := map[string]int{}
		for i, c := range page.Properties.Columns {
			col[strings.ToLower(c.Name)] = i
		}
		cost, ok := col["cost"]
		if !ok {
			cost, ok = col["totalcost"]
		}
		id, okID := col["resourceid"]
		if len(page.Properties.Rows) > 0 && (!ok || !okID) {
			return MonthCost{}, fmt.Errorf("Cost Management answered without a cost or resource column")
		}
		text := func(row []any, name string) string {
			if i, ok := col[name]; ok && i < len(row) {
				s, _ := row[i].(string)
				return s
			}
			return ""
		}
		for _, row := range page.Properties.Rows {
			if cost >= len(row) || id >= len(row) {
				return MonthCost{}, fmt.Errorf("Cost Management answered with an incomplete row")
			}
			amount, isNumber := row[cost].(float64)
			if !isNumber {
				return MonthCost{}, fmt.Errorf("Cost Management answered with a cost that is not a number")
			}
			currency := text(row, "currency")
			if out.Currency == "" {
				out.Currency = currency
			} else if currency != "" && currency != out.Currency {
				return MonthCost{}, fmt.Errorf("the subscription is billed in %s and %s; they cannot be added up", out.Currency, currency)
			}
			out.Rows = append(out.Rows, CostRow{ID: text(row, "resourceid"), Type: text(row, strings.ToLower(by)), Cost: amount})
		}
		next = page.Properties.NextLink
	}
	return out, nil
}

// Metrics reads hourly platform metrics of one resource and summarises them.
func (a *Azure) Metrics(ctx context.Context, resourceID string, names []string, from, to time.Time) (map[string]Stat, error) {
	q := url.Values{"api-version": {"2023-10-01"}, "metricnames": {strings.Join(names, ",")}, "interval": {"PT1H"},
		"aggregation": {"Average,Maximum"}, "timespan": {from.UTC().Format(time.RFC3339) + "/" + to.UTC().Format(time.RFC3339)}}
	var res struct {
		Value []struct {
			Name struct {
				Value string `json:"value"`
			} `json:"name"`
			Series []struct {
				Data []struct {
					At      time.Time `json:"timeStamp"`
					Average *float64  `json:"average"`
					Maximum *float64  `json:"maximum"`
				} `json:"data"`
			} `json:"timeseries"`
		} `json:"value"`
	}
	path := (&url.URL{Path: resourceID}).EscapedPath() + "/providers/Microsoft.Insights/metrics?" + q.Encode()
	if err := a.call(ctx, http.MethodGet, path, nil, &res); err != nil {
		return nil, err
	}
	out := map[string]Stat{}
	for _, m := range res.Value {
		var st Stat
		sum, n := 0.0, 0
		for _, s := range m.Series {
			for _, d := range s.Data {
				if d.Average != nil {
					sum += *d.Average
					n++
					if st.Since.IsZero() || d.At.Before(st.Since) {
						st.Since = d.At
					}
				}
				if d.Maximum != nil && (st.Peak == nil || *d.Maximum > *st.Peak) {
					peak := *d.Maximum
					st.Peak = &peak
				}
			}
		}
		if n > 0 {
			avg := sum / float64(n)
			st.Average = &avg
		}
		out[m.Name.Value] = st
	}
	return out, nil
}

var subscriptionRE = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
