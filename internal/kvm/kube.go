package kvm

// kubectl helpers: discover which context reads a vault and force-sync ExternalSecrets.

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/run"
)

const kubeTimeout = 20

var schemeRE = regexp.MustCompile(`^https?://`)

func hostOf(u string) string {
	return strings.ToLower(strings.SplitN(schemeRE.ReplaceAllString(u, ""), "/", 2)[0])
}

// Kube is what the API needs from Kubernetes; tests use a fake.
type Kube interface {
	Available() bool
	// Scan looks for stores that read a vault, in one context or, when it is empty, in all of them. What was seen is
	// remembered until refresh.
	Scan(context string, refresh bool) (Scan, error)
	// Find are the ExternalSecrets that read the secret through one of stores; through any when there are none.
	Find(context, secret string, stores []Store) ([]map[string]any, error)
	ForceSync(context, namespace, name string) (map[string]any, error)
}

// Store is a ClusterSecretStore, or the SecretStore of one namespace.
type Store struct {
	Namespace string `json:"namespace,omitempty"` // empty: a ClusterSecretStore, for every namespace
	Name      string `json:"name"`
}

// Reader is a cluster with the stores through which it reads a vault.
type Reader struct {
	Context string  `json:"context"`
	Stores  []Store `json:"stores"`
}

// Scan is what the clusters say about their stores.
type Scan struct {
	Readers map[string][]Reader // by the host of the vault
	// Missed are the clusters that could not be looked at, or not completely.
	Missed
}

// Missed are the contexts that did not answer, and those whose stores the user may not list (all of).
type Missed struct {
	Unreachable []string `json:"unreachable"`
	Denied      []string `json:"denied"`
}

// of are the readers of a vault.
func (s Scan) of(vaultURI string) []Reader { return s.Readers[hostOf(vaultURI)] }

// storeRef names the store of an ExternalSecret; a kind left out is SecretStore.
type storeRef struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type sourceRef struct {
	StoreRef storeRef `json:"storeRef"`
}

// externalSecret is the part of an ExternalSecret we read.
type externalSecret struct {
	Metadata struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
	Spec struct {
		Target struct {
			Name string `json:"name"`
		} `json:"target"`
		StoreRef storeRef `json:"secretStoreRef"`
		Data     []struct {
			SourceRef sourceRef `json:"sourceRef"` // instead of StoreRef
			RemoteRef struct {
				Key string `json:"key"`
			} `json:"remoteRef"`
		} `json:"data"`
		DataFrom []struct {
			SourceRef sourceRef `json:"sourceRef"`
			Extract   struct {
				Key string `json:"key"`
			} `json:"extract"`
			Find struct {
				Name struct {
					Regexp string `json:"regexp"`
				} `json:"name"`
			} `json:"find"`
		} `json:"dataFrom"`
	} `json:"spec"`
	Status struct {
		RefreshTime any `json:"refreshTime"`
		Conditions  []struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"conditions"`
	} `json:"status"`
}

func (es *externalSecret) status() map[string]any {
	out := map[string]any{"ready": nil, "reason": nil, "message": nil, "refresh_time": es.Status.RefreshTime}
	for _, c := range es.Status.Conditions {
		if c.Type == "Ready" {
			out["ready"], out["reason"], out["message"] = c.Status, c.Reason, c.Message
			break
		}
	}
	return out
}

// Matches reports whether the ExternalSecret reads the vault secret (data keys, extract keys or a find
// regexp) through one of stores; no stores: through any. Regexps Go cannot compile are skipped.
func (es *externalSecret) Matches(secret string, stores []Store) bool {
	reads := func(source sourceRef) bool {
		ref := source.StoreRef
		if ref.Name == "" {
			ref = es.Spec.StoreRef
		}
		want := Store{Name: ref.Name}
		if ref.Kind != "ClusterSecretStore" {
			want.Namespace = es.Metadata.Namespace // a SecretStore serves only its own namespace
		}
		return len(stores) == 0 || slices.Contains(stores, want)
	}
	for _, d := range es.Spec.Data {
		if d.RemoteRef.Key == secret && reads(d.SourceRef) {
			return true
		}
	}
	for _, d := range es.Spec.DataFrom {
		if !reads(d.SourceRef) {
			continue
		}
		if d.Extract.Key == secret {
			return true
		}
		if p := d.Find.Name.Regexp; p != "" {
			if re, err := regexp.Compile(p); err == nil && re.MatchString(secret) {
				return true
			}
		}
	}
	return false
}

// Kubectl is the real Kube.
type Kubectl struct {
	runner run.Runner
	mu     sync.Mutex
	seen   map[string]seenStores // by context
}

// seenStores are the stores of one context, by the host of their vault.
type seenStores struct {
	stores              map[string][]Store
	unreachable, denied bool
}

func NewKubectl(r run.Runner) *Kubectl { return &Kubectl{runner: r, seen: map[string]seenStores{}} }

func (k *Kubectl) Available() bool {
	_, err := exec.LookPath("kubectl")
	return err == nil
}

func (k *Kubectl) kubectl(args []string, context string, timeout int) (string, error) {
	cmd := []string{"kubectl"}
	if context != "" {
		cmd = append(cmd, "--context", context)
	}
	cmd = append(cmd, fmt.Sprintf("--request-timeout=%ds", timeout))
	cmd = append(cmd, args...)
	res := k.runner.Run(cmd, "", time.Duration(timeout+10)*time.Second)
	if res.Code != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("kubectl exit code %d", res.Code)
		}
		return "", fmt.Errorf("%s", msg)
	}
	return res.Stdout, nil
}

// stores lists the stores of one context that read an Azure Key Vault.
func (k *Kubectl) stores(context string) seenStores {
	seen := seenStores{stores: map[string][]Store{}}
	// Two calls: without the right to list one kind, the other one still answers.
	for _, args := range [][]string{{"get", "clustersecretstore"}, {"get", "secretstore", "-A"}} {
		out, err := k.kubectl(append(args, "-o", "json"), context, 10)
		if err != nil {
			switch text := err.Error(); {
			case noOperator(err):
			case strings.Contains(strings.ToLower(text), "forbidden"), strings.Contains(text, "Unauthorized"):
				seen.denied = true
				continue
			default:
				seen.unreachable = true
			}
			break
		}
		var list struct {
			Items []struct {
				Metadata Store `json:"metadata"`
				Spec     struct {
					Provider struct {
						AzureKV struct {
							VaultURL string `json:"vaultUrl"`
						} `json:"azurekv"`
					} `json:"provider"`
				} `json:"spec"`
			} `json:"items"`
		}
		if json.Unmarshal([]byte(out), &list) != nil {
			seen.unreachable = true
			break
		}
		for _, item := range list.Items {
			if host := hostOf(item.Spec.Provider.AzureKV.VaultURL); host != "" {
				seen.stores[host] = append(seen.stores[host], item.Metadata)
			}
		}
	}
	return seen
}

// noOperator: the cluster has no External Secrets Operator.
func noOperator(err error) bool { return strings.Contains(err.Error(), "doesn't have a resource type") }

func (k *Kubectl) Scan(context string, refresh bool) (Scan, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	contexts := []string{context}
	if context == "" {
		out, err := k.kubectl([]string{"config", "get-contexts", "-o", "name"}, "", kubeTimeout)
		if err != nil {
			return Scan{}, err
		}
		contexts = strings.Fields(out)
	}
	found := make([]seenStores, len(contexts))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, c := range contexts {
		seen, ok := k.seen[c]
		// One context is asked again when it did not answer before; all of them only with refresh, which can take long.
		if ok && !refresh && (context == "" || !seen.unreachable) {
			found[i] = seen
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			found[i] = k.stores(c)
		}()
	}
	wg.Wait()
	scan := Scan{Readers: map[string][]Reader{}, Missed: Missed{Unreachable: []string{}, Denied: []string{}}}
	for i, c := range contexts {
		seen := found[i]
		k.seen[c] = seen
		for host, stores := range seen.stores {
			scan.Readers[host] = append(scan.Readers[host], Reader{Context: c, Stores: stores})
		}
		if seen.unreachable {
			scan.Unreachable = append(scan.Unreachable, c)
		}
		if seen.denied {
			scan.Denied = append(scan.Denied, c)
		}
	}
	return scan, nil
}

func (k *Kubectl) Find(context, secret string, stores []Store) ([]map[string]any, error) {
	// A SecretStore serves only its namespace, so nothing else is read when there are only such stores.
	places := [][]string{{"-A"}}
	if len(stores) > 0 && !slices.ContainsFunc(stores, func(s Store) bool { return s.Namespace == "" }) {
		places = nil
		for _, s := range stores {
			if place := []string{"-n", s.Namespace}; !slices.ContainsFunc(places, func(p []string) bool { return slices.Equal(p, place) }) {
				places = append(places, place)
			}
		}
	}
	items := []map[string]any{}
	for _, place := range places {
		found, err := k.find(context, secret, stores, place)
		if err != nil {
			return nil, err
		}
		items = append(items, found...)
	}
	return items, nil
}

func (k *Kubectl) find(context, secret string, stores []Store, place []string) ([]map[string]any, error) {
	out, err := k.kubectl(append(append([]string{"get", "externalsecret"}, place...), "-o", "json"), context, kubeTimeout)
	if err != nil {
		if noOperator(err) {
			return nil, nil
		}
		return nil, err
	}
	var list struct {
		Items []externalSecret `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, fmt.Errorf("could not parse kubectl output: %w", err)
	}
	var items []map[string]any
	for i := range list.Items {
		es := &list.Items[i]
		if !es.Matches(secret, stores) {
			continue
		}
		target := es.Spec.Target.Name
		if target == "" {
			target = es.Metadata.Name
		}
		item := map[string]any{"context": context, "namespace": es.Metadata.Namespace, "name": es.Metadata.Name, "target": target}
		for k, v := range es.status() {
			item[k] = v
		}
		items = append(items, item)
	}
	return items, nil
}

// ForceSync sets the force-sync annotation, waits a moment and returns the new status.
func (k *Kubectl) ForceSync(context, namespace, name string) (map[string]any, error) {
	if _, err := k.kubectl([]string{"annotate", "externalsecret", name, "-n", namespace,
		fmt.Sprintf("force-sync=%d", time.Now().Unix()), "--overwrite"}, context, kubeTimeout); err != nil {
		return nil, err
	}
	time.Sleep(3 * time.Second)
	out, err := k.kubectl([]string{"get", "externalsecret", name, "-n", namespace, "-o", "json"}, context, kubeTimeout)
	if err != nil {
		return nil, err
	}
	var es externalSecret
	if err := json.Unmarshal([]byte(out), &es); err != nil {
		return nil, fmt.Errorf("could not parse kubectl output: %w", err)
	}
	item := map[string]any{"context": context, "namespace": namespace, "name": name}
	for k, v := range es.status() {
		item[k] = v
	}
	return item, nil
}
