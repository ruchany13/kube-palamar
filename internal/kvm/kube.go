package kvm

// kubectl helpers: discover which context reads a vault and force-sync ExternalSecrets.

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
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
	// ContextsFor are the contexts to look in: the one chosen for the vault, else its Readers.
	ContextsFor(vaultURI, vault string, refresh bool) ([]string, error)
	// Readers are the contexts whose ClusterSecretStores read the vault.
	Readers(vaultURI string, refresh bool) ([]string, error)
	Find(context, secret string) ([]map[string]any, error)
	ForceSync(context, namespace, name string) (map[string]any, error)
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
		Data []struct {
			RemoteRef struct {
				Key string `json:"key"`
			} `json:"remoteRef"`
		} `json:"data"`
		DataFrom []struct {
			Extract struct {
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
// regexp). Regexps Go cannot compile are skipped.
func (es *externalSecret) Matches(secret string) bool {
	for _, d := range es.Spec.Data {
		if d.RemoteRef.Key == secret {
			return true
		}
	}
	for _, d := range es.Spec.DataFrom {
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
	runner    run.Runner
	overrides func() map[string]string // vault -> context, re-read on every lookup
	mu        sync.Mutex
	mapping   map[string][]string
}

func NewKubectl(r run.Runner, overrides func() map[string]string) *Kubectl {
	return &Kubectl{runner: r, overrides: overrides}
}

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

// discover maps vault hosts to the contexts whose ClusterSecretStores read them.
func (k *Kubectl) discover() (map[string][]string, error) {
	out, err := k.kubectl([]string{"config", "get-contexts", "-o", "name"}, "", kubeTimeout)
	if err != nil {
		return nil, err
	}
	contexts := strings.Fields(out)
	hosts := make([][]string, len(contexts))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, c := range contexts {
		wg.Add(1)
		go func(i int, c string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out, err := k.kubectl([]string{"get", "clustersecretstore", "-o", "json"}, c, 10)
			if err != nil {
				return // unreachable clusters are skipped
			}
			var list struct {
				Items []struct {
					Spec struct {
						Provider struct {
							AzureKV struct {
								VaultURL string `json:"vaultUrl"`
							} `json:"azurekv"`
						} `json:"provider"`
					} `json:"spec"`
				} `json:"items"`
			}
			if json.Unmarshal([]byte(out), &list) != nil {
				return
			}
			for _, item := range list.Items {
				if h := hostOf(item.Spec.Provider.AzureKV.VaultURL); h != "" {
					hosts[i] = append(hosts[i], h)
				}
			}
		}(i, c)
	}
	wg.Wait()
	mapping := map[string][]string{}
	for i, c := range contexts {
		for _, h := range hosts[i] {
			mapping[h] = append(mapping[h], c)
		}
	}
	return mapping, nil
}

func (k *Kubectl) ContextsFor(vaultURI, vault string, refresh bool) ([]string, error) {
	if k.overrides != nil {
		if c, ok := k.overrides()[vault]; ok {
			return []string{c}, nil
		}
	}
	return k.Readers(vaultURI, refresh)
}

func (k *Kubectl) Readers(vaultURI string, refresh bool) ([]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.mapping == nil || refresh {
		m, err := k.discover()
		if err != nil {
			return nil, err
		}
		k.mapping = m
	}
	return append([]string{}, k.mapping[hostOf(vaultURI)]...), nil
}

func (k *Kubectl) Find(context, secret string) ([]map[string]any, error) {
	out, err := k.kubectl([]string{"get", "externalsecret", "-A", "-o", "json"}, context, kubeTimeout)
	if err != nil {
		if strings.Contains(err.Error(), "doesn't have a resource type") { // no External Secrets Operator there
			return []map[string]any{}, nil
		}
		return nil, err
	}
	var list struct {
		Items []externalSecret `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, fmt.Errorf("could not parse kubectl output: %w", err)
	}
	items := []map[string]any{}
	for i := range list.Items {
		es := &list.Items[i]
		if !es.Matches(secret) {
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
