package bgm

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// AgentPool is a node pool as the cluster describes it.
type AgentPool struct {
	Name      string `json:"name" yaml:"name"`
	Mode      string `json:"mode" yaml:"mode"`
	VM        string `json:"vmSize" yaml:"vm"`
	Count     int    `json:"count" yaml:"count"`
	Autoscale bool   `json:"enableAutoScaling" yaml:"autoscale"`
	Min       int    `json:"minCount" yaml:"min"`
	Max       int    `json:"maxCount" yaml:"max"`
	Priority  string `json:"scaleSetPriority" yaml:"priority"` // Spot, or Regular or empty
	OS        string `json:"osType" yaml:"os"`
}

// Pool is a node pool of a cluster on the pages. Its costs are the parts that carry its name.
type Pool struct {
	Name      string `json:"name"`
	Mode      string `json:"mode"`
	VM        string `json:"vm"`
	Nodes     int    `json:"nodes"` // now
	Autoscale bool   `json:"autoscale"`
	Min       int    `json:"min"`
	Max       int    `json:"max"`
	// Listed is false for a pool that only the costs know: it was deleted.
	Listed bool `json:"listed"`

	// special: spot or Windows nodes, whose prices are not those of the other machines.
	special bool
}

// AKS names what it creates for a pool aks-<pool>-<number>…: the scale set and the disks of its nodes.
var poolName = regexp.MustCompile(`^aks-([a-z][a-z0-9]{0,11})-\d+`)

func poolOf(resourceType, name, tag string) string {
	switch strings.ToLower(resourceType) {
	case typeScaleSet, typeDisk, "microsoft.compute/virtualmachines":
	default:
		return ""
	}
	if tag != "" {
		return strings.ToLower(tag)
	}
	if m := poolName.FindStringSubmatch(strings.ToLower(name)); m != nil {
		return m[1]
	}
	return ""
}

// pools are the node pools of a cluster: those it has, then the deleted ones that still have costs. nodes is
// the size of the scale sets per pool. The cluster's own count follows it with a delay.
func pools(has []AgentPool, parts []*Part, nodes map[string]int) []Pool {
	out := []Pool{}
	seen := map[string]bool{}
	for _, p := range has {
		name := strings.ToLower(p.Name)
		n, ok := nodes[name]
		if !ok {
			n = p.Count
		}
		seen[name] = true
		out = append(out, Pool{Name: name, Mode: p.Mode, VM: p.VM, Nodes: n, Autoscale: p.Autoscale, Min: p.Min, Max: p.Max, Listed: true,
			special: strings.EqualFold(p.Priority, "Spot") || strings.EqualFold(p.OS, "Windows")})
	}
	gone := []string{}
	for _, p := range parts {
		if p.Pool != "" && !seen[p.Pool] {
			seen[p.Pool] = true
			gone = append(gone, p.Pool)
		}
	}
	sort.Strings(gone)
	for _, name := range gone {
		out = append(out, Pool{Name: name})
	}
	return out
}

// PoolUsage is how many nodes a pool had and how busy they were.
type PoolUsage struct {
	Nodes  Stat      `json:"nodes"`
	Daily  []float64 `json:"daily"` // the average number of nodes per day, oldest first
	CPU    Stat      `json:"cpu"`
	Memory Stat      `json:"memory"`
	// Since is the first hour the pool had a node.
	Since time.Time `json:"since,omitzero"`
}

const (
	poolCPU    = "node_cpu_usage_percentage"
	poolMemory = "node_memory_working_set_percentage"
	// maxNodes is how many nodes of the period are asked for. An autoscaler can go through a hundred a month.
	maxNodes = 1000
)

// NodePools reads the platform metrics AKS keeps of every node and sums them up per pool. A node has values
// only for the hours it ran, so counting the nodes with a value gives the size of the pool in that hour.
func (a *Azure) NodePools(ctx context.Context, clusterID string, from, to time.Time) (map[string]PoolUsage, error) {
	q := url.Values{"api-version": {"2023-10-01"}, "metricnames": {poolCPU + "," + poolMemory}, "interval": {"PT1H"},
		"aggregation": {"Average,Maximum"}, "$filter": {"node eq '*' and nodepool eq '*'"}, "top": {strconv.Itoa(maxNodes)},
		"timespan": {from.UTC().Format(time.RFC3339) + "/" + to.UTC().Format(time.RFC3339)}}
	var res struct {
		Value []nodeMetric `json:"value"`
	}
	path := (&url.URL{Path: clusterID}).EscapedPath() + "/providers/Microsoft.Insights/metrics?" + q.Encode()
	if err := a.call(ctx, http.MethodGet, path, nil, &res); err != nil {
		return nil, err
	}
	return sumNodes(res.Value, from, to), nil
}

type nodeMetric struct {
	Name struct {
		Value string `json:"value"`
	} `json:"name"`
	Series []struct {
		Meta []struct {
			Name struct {
				Value string `json:"value"`
			} `json:"name"`
			Value string `json:"value"`
		} `json:"metadatavalues"`
		Data []struct {
			At      time.Time `json:"timeStamp"`
			Average *float64  `json:"average"`
			Maximum *float64  `json:"maximum"`
		} `json:"data"`
	} `json:"timeseries"`
}

func sumNodes(metrics []nodeMetric, from, to time.Time) map[string]PoolUsage {
	type mean struct {
		sum, peak float64
		n         int
	}
	use := map[string]map[string]*mean{}    // metric -> pool
	nodes := map[string]map[time.Time]int{} // pool -> hour -> nodes
	hours := map[time.Time]bool{}           // hours any node of the cluster has a value for
	complete := true
	for _, m := range metrics {
		use[m.Name.Value] = map[string]*mean{}
		if len(m.Series) >= maxNodes {
			complete = false
		}
		for _, s := range m.Series {
			pool := ""
			for _, d := range s.Meta {
				if strings.EqualFold(d.Name.Value, "nodepool") {
					pool = strings.ToLower(d.Value)
				}
			}
			if pool == "" {
				continue
			}
			u := use[m.Name.Value][pool]
			if u == nil {
				u = &mean{}
				use[m.Name.Value][pool] = u
			}
			for _, d := range s.Data {
				if d.Average == nil {
					continue
				}
				u.sum += *d.Average
				u.n++
				if d.Maximum != nil && *d.Maximum > u.peak {
					u.peak = *d.Maximum
				}
				if m.Name.Value == poolCPU {
					if nodes[pool] == nil {
						nodes[pool] = map[time.Time]int{}
					}
					nodes[pool][d.At]++
					hours[d.At] = true
				}
			}
		}
	}
	stat := func(metric, pool string) Stat {
		u := use[metric][pool]
		if u == nil || u.n == 0 {
			return Stat{}
		}
		avg, peak := u.sum/float64(u.n), u.peak
		return Stat{Average: &avg, Peak: &peak}
	}
	days := int(to.Sub(from).Hours()+23) / 24
	out := map[string]PoolUsage{}
	for pool, perHour := range nodes {
		p := PoolUsage{CPU: stat(poolCPU, pool), Memory: stat(poolMemory, pool)}
		var first time.Time
		for at := range perHour {
			if first.IsZero() || at.Before(first) {
				first = at
			}
		}
		p.Since = first
		if complete { // otherwise the count would be too low
			// An hour without a node of this pool counts as zero, as long as the cluster has values for it and the pool
			// had its first node: before that there was no pool.
			sum, peak, counted := 0.0, 0.0, 0
			daily, seen := make([]float64, days), make([]int, days)
			for at := range hours {
				if at.Before(first) {
					continue
				}
				counted++
				n := float64(perHour[at])
				sum += n
				peak = max(peak, n)
				if d := int(at.Sub(from).Hours()) / 24; d >= 0 && d < days {
					daily[d] += n
					seen[d]++
				}
			}
			for d := range daily {
				if seen[d] > 0 {
					daily[d] /= float64(seen[d])
				}
			}
			avg := sum / float64(counted)
			p.Nodes, p.Daily = Stat{Average: &avg, Peak: &peak}, daily
		}
		out[pool] = p
	}
	return out
}
