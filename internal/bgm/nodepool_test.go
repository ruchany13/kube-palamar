package bgm

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPoolOf(t *testing.T) {
	for _, c := range []struct{ kind, name, tag, want string }{
		{"Microsoft.Compute/virtualMachineScaleSets", "aks-apps-41122394-vmss", "", "apps"},
		{"Microsoft.Compute/virtualMachineScaleSets", "aksnpwin", "npwin", "npwin"},
		{typeDisk, "aks-apps-41122394aks-apps-41122394-os__1_cd88", "", "apps"},
		{typeDisk, "aks-datapool-1302608aks-datapool-13026089os__1_fdda", "", "datapool"},
		{typeDisk, "pvc-1", "", ""},
		{"microsoft.network/publicipaddresses", "aks-apps-1-ip", "", ""},
	} {
		if got := poolOf(c.kind, c.name, c.tag); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPoolsOfACluster(t *testing.T) {
	month := &MonthCost{Rows: []CostRow{
		{strings.ToLower(node + "Microsoft.Compute/virtualMachineScaleSets/pool"), "", 300},
		{strings.ToLower(node + "Microsoft.Compute/disks/aks-apps-1aks-apps-1-os__1_a"), "", 20},
		{strings.ToLower(node + "Microsoft.Compute/virtualMachineScaleSets/aks-old-2-vmss"), "", 50},
		{strings.ToLower(node + "Microsoft.Network/publicIPAddresses/ip"), "", 3},
	}}
	_, items := group(testResources(), nil, []*MonthCost{month})
	aks := find(items, "aks")
	want := []Pool{{Name: "apps", VM: "D4", Nodes: 3, Autoscale: true, Min: 2, Max: 6, Listed: true}, {Name: "old"}}
	if !reflect.DeepEqual(aks.Pools, want) || !aks.Usage {
		t.Errorf("%+v", aks.Pools)
	}
	cost := map[string]float64{}
	for _, p := range aks.Parts {
		cost[p.Pool] += p.Cost[0]
	}
	if cost["apps"] != 320 || cost["old"] != 50 || cost[""] != 3 {
		t.Errorf("%v", cost)
	}
}

func TestNodePoolUsage(t *testing.T) {
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	// Two days. n1 runs all the time; n2 joins it for the second day; the other pool runs for the first day only.
	series := func(node, pool string, start, end int, average float64) string {
		data := []string{}
		for h := range 48 {
			at := from.Add(time.Duration(h) * time.Hour).Format(time.RFC3339)
			if h >= start && h < end {
				data = append(data, fmt.Sprintf(`{"timeStamp":%q,"average":%v,"maximum":%v}`, at, average, average*2))
			} else {
				data = append(data, fmt.Sprintf(`{"timeStamp":%q}`, at))
			}
		}
		return fmt.Sprintf(`{"metadatavalues":[{"name":{"value":"node"},"value":%q},{"name":{"value":"nodepool"},"value":%q}],"data":[%s]}`, node, pool, strings.Join(data, ","))
	}
	all := series("n1", "apps", 0, 48, 10) + "," + series("n2", "apps", 24, 48, 40) + "," + series("n3", "batch", 0, 24, 5) + "," + series("n4", "young", 36, 48, 5)
	a, f, _ := client(t, reply{status: 200, body: `{"value":[{"name":{"value":"` + poolCPU + `"},"timeseries":[` + all + `]},{"name":{"value":"` + poolMemory + `"},"timeseries":[` + all + `]}]}`})
	got, err := a.NodePools(t.Context(), rg+"Microsoft.ContainerService/managedClusters/aks", from, from.AddDate(0, 0, 2))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(f.got[0], "GET ") || !strings.Contains(f.got[0], "top=1000") {
		t.Errorf("asked %q", f.got[0])
	}
	apps, batch := got["apps"], got["batch"]
	// A pool made in the middle of the second day was never without a node.
	if young := got["young"]; *young.Nodes.Average != 1 || !reflect.DeepEqual(young.Daily, []float64{0, 1}) {
		t.Errorf("%v %v", *young.Nodes.Average, young.Daily)
	}
	if *apps.Nodes.Average != 1.5 || *apps.Nodes.Peak != 2 || !reflect.DeepEqual(apps.Daily, []float64{1, 2}) || *apps.CPU.Average != 20 || *apps.CPU.Peak != 80 || *apps.Memory.Average != 20 {
		b, _ := json.Marshal(apps)
		t.Errorf("%s", b)
	}
	if *batch.Nodes.Average != .5 || !reflect.DeepEqual(batch.Daily, []float64{1, 0}) {
		b, _ := json.Marshal(batch)
		t.Errorf("%s", b)
	}
}
