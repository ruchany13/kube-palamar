package bgm

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/run"
)

// Volume is a PersistentVolume that is an Azure disk.
type Volume struct {
	Claim, Namespace string
	Phase            string // Bound, Released, Available, Failed
	Context          string
}

// Kube tells which claim a disk belongs to. The disks' own tags usually say it too; the cluster also knows
// disks that were attached by hand and volumes whose claim is gone. It runs only `kubectl get pv`.
type Kube struct {
	Runner   run.Runner
	Contexts func() []string
}

// Volumes maps lowercase disk IDs to their volumes, and says which clusters could not be read.
func (k *Kube) Volumes() (map[string]Volume, []string) {
	out := map[string]Volume{}
	if k == nil {
		return out, nil
	}
	contexts := k.Contexts()
	notes := make([]string, len(contexts))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i, c := range contexts {
		wg.Add(1)
		go func(i int, c string) {
			defer wg.Done()
			found, err := k.read(c)
			if err != nil {
				notes[i] = fmt.Sprintf("Cluster %s could not be read, so its volumes are named from the disks' tags: %v", c, err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for id, v := range found {
				out[id] = v
			}
		}(i, c)
	}
	wg.Wait()
	var said []string
	for _, n := range notes {
		if n != "" {
			said = append(said, n)
		}
	}
	return out, said
}

func (k *Kube) read(context string) (map[string]Volume, error) {
	res := k.Runner.Run([]string{"kubectl", "--context", context, "--request-timeout=10s", "get", "pv", "-o", "json"}, "", 20*time.Second)
	if res.Code != 0 {
		lines := strings.Split(strings.TrimSpace(res.Stderr), "\n")
		msg := lines[len(lines)-1]
		if msg == "" {
			msg = fmt.Sprintf("kubectl exit code %d", res.Code)
		}
		return nil, fmt.Errorf("%s", msg)
	}
	var list struct {
		Items []struct {
			Spec struct {
				CSI struct {
					Driver string `json:"driver"`
					Handle string `json:"volumeHandle"`
				} `json:"csi"`
				AzureDisk struct {
					URI string `json:"diskURI"`
				} `json:"azureDisk"`
				ClaimRef struct {
					Name      string `json:"name"`
					Namespace string `json:"namespace"`
				} `json:"claimRef"`
			} `json:"spec"`
			Status struct {
				Phase string `json:"phase"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &list); err != nil {
		return nil, fmt.Errorf("could not parse kubectl output: %w", err)
	}
	out := map[string]Volume{}
	for _, pv := range list.Items {
		id := pv.Spec.AzureDisk.URI
		if pv.Spec.CSI.Driver == "disk.csi.azure.com" {
			id = pv.Spec.CSI.Handle
		}
		if id != "" {
			out[strings.ToLower(id)] = Volume{Claim: pv.Spec.ClaimRef.Name, Namespace: pv.Spec.ClaimRef.Namespace,
				Phase: pv.Status.Phase, Context: context}
		}
	}
	return out, nil
}
