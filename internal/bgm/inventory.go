package bgm

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Detail is one fact about a resource. The pages show them under its name and on its own page.
type Detail struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Part is something an item is made of: the nodes and load balancers of a cluster.
type Part struct {
	Name  string    `json:"name"`
	Label string    `json:"label"`
	Pool  string    `json:"pool,omitempty"` // the node pool it belongs to
	Cost  []float64 `json:"cost"`
	// Listed is false when Azure has a cost for it but no such resource any more.
	Listed bool `json:"listed"`
	// Deleted is when it was deleted, if Azure still said so.
	Deleted *time.Time `json:"deleted,omitempty"`
	// Reserved is the part of Cost that is its share of reservations.
	Reserved []float64 `json:"reserved,omitempty"`
	id       string    // lowercase
	res      Resource  // as Azure lists it; empty when it is gone
}

// Item is one resource, or one group of charges without a resource.
type Item struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Kind          string    `json:"kind"`
	Type          string    `json:"type"`
	ResourceGroup string    `json:"resource_group"`
	Location      string    `json:"location"`
	Details       []Detail  `json:"details"`
	Cost          []float64 `json:"cost"` // per month of View.Months, parts included
	Parts         []*Part   `json:"parts,omitempty"`
	Pools         []Pool    `json:"pools,omitempty"` // of a cluster
	Listed        bool      `json:"listed"`
	Usage         bool      `json:"usage"` // GET api/usage has metrics for it
	Subscription  string    `json:"subscription"`
	// Reserved is the part of Cost that is its share of reservations.
	Reserved []float64 `json:"reserved,omitempty"`
	// Reservation is set for an order whose price was handed on; its Cost is then what nothing used.
	Reservation *Reserved `json:"reservation,omitempty"`
	// Deleted is when it was deleted, if Azure still said so.
	Deleted *time.Time `json:"deleted,omitempty"`

	res Resource // as Azure lists it; empty when it is gone
}

// KindRow is one row of the first page.
type KindRow struct {
	Key      string    `json:"key"`
	Label    string    `json:"label"`
	Group    string    `json:"group"`
	Count    int       `json:"count"`    // resources that exist
	Unlisted int       `json:"unlisted"` // charges whose resource does not exist any more
	Cost     []float64 `json:"cost"`
	Reserved []float64 `json:"reserved,omitempty"` // the part of Cost that is its share of reservations
	Info     string    `json:"info,omitempty"`     // what to know about the kind
	Warning  string    `json:"warning,omitempty"`  // what could not be read about it
}

func (i *Item) detail(name, value string) {
	if value != "" {
		i.Details = append(i.Details, Detail{name, value})
	}
}

func gb(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%d GiB", n)
}

// Disks the AKS drivers create are named after the volume; a deleted disk leaves nothing else to go by.
func claimDisk(name string) bool {
	n := strings.ToLower(name)
	return strings.HasPrefix(n, "pvc-") || strings.HasPrefix(n, "kubernetes-dynamic-pvc-")
}

func newItem(r Resource, k string) *Item {
	it := &Item{ID: r.ID, Name: r.Name, Kind: k, Type: strings.ToLower(r.Type), ResourceGroup: r.ResourceGroup, Location: r.Location,
		Details: []Detail{}, Listed: true, res: r}
	sku := r.SKU
	if sku == "" {
		sku = r.PropertySKU
	}
	switch k {
	case kindAKS:
		it.detail("Kubernetes", r.Kubernetes)
		it.detail("Tier", r.Tier)
		it.detail("State", r.Power)
		it.detail("Node resource group", r.NodeGroup)
		it.Usage = len(r.NodePools) > 0
	case kindPostgres:
		it.detail("Version", r.Version)
		it.detail("SKU", sku)
		it.detail("Storage", gb(r.StorageGB))
		it.detail("High availability", r.HA)
		it.detail("State", r.State)
		it.Usage = it.Type == typePostgres
	case "vm":
		it.detail("SKU", sku)
		it.detail("State", r.Power)
	case "disk":
		it.detail("Size", gb(r.DiskGB))
		it.detail("SKU", sku)
		it.detail("State", r.DiskState)
	default:
		it.detail("SKU", sku)
	}
	return it
}

// newClaim is the disk of a PersistentVolumeClaim. What the cluster says (v) wins over the disk's tags.
func newClaim(r Resource, v *Volume, cluster string) *Item {
	it := newItem(r, "disk")
	it.Kind, it.Details = kindPVC, []Detail{}
	name, namespace, phase := r.PVC, r.PVCNamespace, ""
	if v != nil {
		phase = v.Phase
		if v.Claim != "" {
			name, namespace = v.Claim, v.Namespace
		}
	}
	if name != "" {
		it.Name = name
	}
	it.detail("Namespace", namespace)
	it.detail("Cluster", cluster)
	it.detail("Size", gb(r.DiskGB))
	it.detail("SKU", r.SKU)
	it.detail("Disk state", r.DiskState)
	it.detail("Volume", phase)
	it.detail("Disk", r.Name)
	return it
}

// group turns resources, volumes and monthly costs into the rows of the pages. costs[i] is the month of
// column i (nil: not read). Every amount lands in exactly one item, so the rows add up to the
// subscription's total.
func group(resources []Resource, volumes map[string]Volume, costs []*MonthCost) ([]KindRow, []*Item) {
	months := len(costs)
	items := []*Item{}
	byID := map[string]*Item{}   // lowercase resource ID -> item
	partOf := map[string]*Part{} // lowercase resource ID -> cluster part
	owner := map[*Part]*Item{}
	clusters := map[string]*Item{} // node resource group -> cluster
	agents := map[*Item][]AgentPool{}
	nodes := map[*Item]map[string]int{} // cluster -> node pool -> nodes now
	add := func(it *Item) *Item {
		it.Cost = make([]float64, months)
		items = append(items, it)
		byID[strings.ToLower(it.ID)] = it
		return it
	}
	part := func(cluster *Item, id, name, label, pool string, listed bool) *Part {
		p := &Part{Name: name, Label: label, Pool: pool, Cost: make([]float64, months), Listed: listed, id: strings.ToLower(id)}
		cluster.Parts = append(cluster.Parts, p)
		partOf[strings.ToLower(id)] = p
		owner[p] = cluster
		return p
	}

	for _, r := range resources {
		if strings.EqualFold(r.Type, typeAKS) {
			it := add(newItem(r, kindAKS))
			agents[it], nodes[it] = r.NodePools, map[string]int{}
			if r.NodeGroup != "" {
				clusters[strings.ToLower(r.NodeGroup)] = it
			}
		}
	}
	// A kube context is the cluster in whose node resource group its other disks are.
	contexts := map[string]string{}
	for id, v := range volumes {
		if c := clusters[parseID(id).group]; c != nil {
			contexts[v.Context] = c.Name
		}
	}
	for _, r := range resources {
		if strings.EqualFold(r.Type, typeAKS) {
			continue
		}
		cluster := clusters[strings.ToLower(r.ResourceGroup)]
		if strings.EqualFold(r.Type, typeDisk) {
			v, mounted := volumes[strings.ToLower(r.ID)]
			if mounted || r.PVC != "" || claimDisk(r.Name) {
				name := v.Context
				if cluster != nil {
					name = cluster.Name
				} else if c := contexts[v.Context]; c != "" {
					name = c
				}
				if mounted {
					add(newClaim(r, &v, name))
				} else {
					add(newClaim(r, nil, name))
				}
				continue
			}
		}
		k := kindOf(r.Type)
		if cluster != nil {
			pool := poolOf(r.Type, r.Name, r.NodePool)
			part(cluster, r.ID, r.Name, k.label, pool, true).res = r
			if pool != "" && strings.EqualFold(r.Type, typeScaleSet) {
				nodes[cluster][pool] += r.Capacity
			}
			continue
		}
		add(newItem(r, k.key))
	}

	for m, month := range costs {
		if month == nil {
			continue
		}
		for _, row := range month.Rows {
			// A charge may name a child of a resource (a database of a server): it belongs to the parent
			// unless the child is listed itself.
			placed := false
			for id := strings.ToLower(row.ID); id != ""; id = parentID(id) {
				if it := byID[id]; it != nil {
					it.Cost[m] += row.Cost
					placed = true
				} else if p := partOf[id]; p != nil {
					p.Cost[m] += row.Cost
					owner[p].Cost[m] += row.Cost
					placed = true
				}
				if placed {
					break
				}
			}
			if placed {
				continue
			}
			id := parseID(row.ID)
			if id.kind == "" {
				id.kind = strings.ToLower(row.Type)
			}
			k := kindOf(id.kind)
			switch {
			case row.ID == "" || id.name == "":
				key := "unassigned:" + id.kind
				it := byID[key]
				if it == nil {
					name := id.kind
					if name == "" {
						name = "Other charges"
					}
					it = add(&Item{ID: key, Name: name, Kind: kindUnassigned, Type: id.kind, Details: []Detail{}})
				}
				it.Cost[m] += row.Cost
			case id.kind == typeDisk && claimDisk(id.name):
				it := add(&Item{ID: row.ID, Name: id.name, Kind: kindPVC, Type: id.kind, ResourceGroup: id.group, Details: []Detail{}})
				if c := clusters[id.group]; c != nil {
					it.detail("Cluster", c.Name)
				}
				it.Cost[m] += row.Cost
			case clusters[id.group] != nil:
				c := clusters[id.group]
				part(c, row.ID, id.name, k.label, poolOf(id.kind, id.name, ""), false).Cost[m] += row.Cost
				c.Cost[m] += row.Cost
			default:
				// Reservation orders and plans such as Defender for Cloud are in no resource group and never listed: one
				// that is charged counts as there.
				it := add(&Item{ID: row.ID, Name: id.name, Kind: k.key, Type: id.kind, ResourceGroup: id.group, Details: []Detail{}, Listed: id.group == ""})
				it.Cost[m] += row.Cost
			}
		}
	}

	rows := map[string]*KindRow{}
	for _, it := range items {
		if it.Kind == kindAKS {
			it.Pools = pools(agents[it], it.Parts, nodes[it])
		}
		row := rows[it.Kind]
		if row == nil {
			k := kindOf(it.Type)
			if known := kindByKey[it.Kind]; known != nil {
				k = *known
			}
			row = &KindRow{Key: it.Kind, Label: k.label, Group: k.group, Cost: make([]float64, months)}
			rows[it.Kind] = row
		}
		switch {
		case it.Listed:
			row.Count++
		case it.Kind != kindUnassigned:
			row.Unlisted++
		}
		for m, c := range it.Cost {
			row.Cost[m] += c
		}
		sort.SliceStable(it.Parts, func(a, b int) bool { return total(it.Parts[a].Cost) > total(it.Parts[b].Cost) })
	}
	out := make([]KindRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, *r)
	}
	sort.Slice(out, func(a, b int) bool {
		if x, y := total(out[a].Cost), total(out[b].Cost); x != y {
			return x > y
		}
		return out[a].Label < out[b].Label
	})
	sort.SliceStable(items, func(a, b int) bool {
		if x, y := total(items[a].Cost), total(items[b].Cost); x != y {
			return x > y
		}
		return items[a].Name < items[b].Name
	})
	return out, items
}

func total(cost []float64) float64 {
	sum := 0.0
	for _, c := range cost {
		sum += c
	}
	return sum
}

// closedMonths is how many finished months the pages can show, besides the current one.
const closedMonths = 6

// monthStarts are the first days (UTC) of the last closedMonths months and of the current one.
func monthStarts(now time.Time) []time.Time {
	now = now.UTC()
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	out := make([]time.Time, 0, closedMonths+1)
	for i := closedMonths; i >= 0; i-- {
		out = append(out, first.AddDate(0, -i, 0))
	}
	return out
}
