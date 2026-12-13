package kvm

// Azure access through the local `az login` session (AzureCLICredential).
// Only secret metadata is cached; values are fetched on demand and never stored.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/keyvault/armkeyvault"

	"github.com/ruchany13/kube-palamar/internal/core/keyvault"
	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/core/server"
)

const bulkWorkers = 8

// Shared Key Vault types and helpers (internal/core/keyvault).
type (
	SecretProps  = keyvault.SecretProps
	DeletedProps = keyvault.DeletedProps
	secretsAPI   = keyvault.Secrets
)

// ErrNotFound marks a missing secret (HTTP 404).
var ErrNotFound = keyvault.ErrNotFound

var (
	Message   = keyvault.Message
	HTTPError = keyvault.HTTPError
	isStatus  = keyvault.IsStatus
	str       = keyvault.Str
)

// Subscription is an Azure subscription from `az account list`.
type Subscription struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Tenant  string `json:"tenant"`
	Default bool   `json:"default"`
}

// VaultInfo describes a Key Vault.
type VaultInfo struct {
	Name            string `json:"name"`
	ResourceGroup   string `json:"resource_group,omitempty"`
	Location        string `json:"location,omitempty"`
	URI             string `json:"uri"`
	RBAC            bool   `json:"rbac"`
	SoftDelete      bool   `json:"soft_delete"`
	PurgeProtection bool   `json:"purge_protection"`
	RetentionDays   *int32 `json:"retention_days"`
}

// BulkResult is the outcome for one name of a bulk action.
type BulkResult struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// Backend is what the API needs from Azure; tests use a fake.
type Backend interface {
	ListSubscriptions() ([]Subscription, error)
	ListVaults(subscription string) ([]VaultInfo, error)
	VaultInfo(vault string) VaultInfo
	ListSecrets(vault string, refresh bool) (float64, []SecretProps, error)
	CachedNames(vault string) map[string]bool
	GetSecretProps(vault, name string) (SecretProps, error)
	ListVersions(vault, name string) ([]SecretProps, error)
	GetValue(vault, name, version string) (string, error)
	SetSecret(vault, name, value string, contentType *string, tags map[string]string) (SecretProps, error)
	SetEnabled(vault, name string, enabled bool) (SecretProps, error)
	Delete(vault, name string) error
	Bulk(vault, action string, names []string) []BulkResult
	ListDeleted(vault string) ([]DeletedProps, error)
	Recover(vault, name string) (SecretProps, error)
	Purge(vault, name string) error
}

type cacheEntry struct {
	at    float64
	items []SecretProps
}

// AzureBackend talks to Azure with the az CLI login.
type AzureBackend struct {
	runner run.Runner
	cred   azcore.TokenCredential
	// newClient creates the data-plane client of a vault URI.
	newClient func(uri string) (secretsAPI, error)
	// sleep is replaced in tests.
	sleep   func(time.Duration)
	mu      sync.Mutex
	clients map[string]secretsAPI
	vaults  map[string]VaultInfo
	cache   map[string]cacheEntry
}

func NewAzureBackend(r run.Runner) (*AzureBackend, error) {
	cred, err := keyvault.Credential()
	if err != nil {
		return nil, err
	}
	b := newBackend(r, func(uri string) (secretsAPI, error) { return keyvault.NewClient(uri, cred) })
	b.cred = cred
	return b, nil
}

func newBackend(r run.Runner, newClient func(string) (secretsAPI, error)) *AzureBackend {
	return &AzureBackend{runner: r, newClient: newClient, sleep: time.Sleep, clients: map[string]secretsAPI{},
		vaults: map[string]VaultInfo{}, cache: map[string]cacheEntry{}}
}

func ctx() (context.Context, context.CancelFunc) { return keyvault.Context() }

func (b *AzureBackend) ListSubscriptions() ([]Subscription, error) {
	res := b.runner.Run([]string{"az", "account", "list", "--only-show-errors", "-o", "json"}, "", 60*time.Second)
	if res.Code == 127 {
		return nil, server.Errf(http.StatusServiceUnavailable, "Azure CLI (az) not found. Install it and run `az login`.")
	}
	if res.Code != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = "az account list failed; run `az login`."
		}
		return nil, server.Errf(http.StatusUnauthorized, "%s", msg)
	}
	var raw []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		TenantID  string `json:"tenantId"`
		IsDefault bool   `json:"isDefault"`
		State     string `json:"state"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &raw); err != nil {
		return nil, fmt.Errorf("could not parse az account list: %w", err)
	}
	subs := []Subscription{}
	for _, s := range raw {
		if s.State == "" || s.State == "Enabled" {
			subs = append(subs, Subscription{ID: s.ID, Name: s.Name, Tenant: s.TenantID, Default: s.IsDefault})
		}
	}
	sort.SliceStable(subs, func(i, j int) bool {
		if subs[i].Default != subs[j].Default {
			return subs[i].Default
		}
		return strings.ToLower(subs[i].Name) < strings.ToLower(subs[j].Name)
	})
	return subs, nil
}

func (b *AzureBackend) ListVaults(subscription string) ([]VaultInfo, error) {
	client, err := armkeyvault.NewVaultsClient(subscription, b.cred, nil)
	if err != nil {
		return nil, err
	}
	c, cancel := ctx()
	defer cancel()
	vaults := []VaultInfo{}
	pager := client.NewListBySubscriptionPager(nil)
	for pager.More() {
		page, err := pager.NextPage(c)
		if err != nil {
			return nil, err
		}
		for _, v := range page.Value {
			if v == nil || v.Name == nil {
				continue
			}
			info := VaultInfo{Name: *v.Name, Location: str(v.Location)}
			if v.ID != nil {
				if _, after, ok := strings.Cut(*v.ID, "/resourceGroups/"); ok {
					info.ResourceGroup = strings.SplitN(after, "/", 2)[0]
				}
			}
			if p := v.Properties; p != nil {
				info.URI = str(p.VaultURI)
				info.RBAC = p.EnableRbacAuthorization != nil && *p.EnableRbacAuthorization
				info.SoftDelete = p.EnableSoftDelete == nil || *p.EnableSoftDelete
				info.PurgeProtection = p.EnablePurgeProtection != nil && *p.EnablePurgeProtection
				info.RetentionDays = p.SoftDeleteRetentionInDays
			}
			vaults = append(vaults, info)
		}
	}
	sort.Slice(vaults, func(i, j int) bool { return vaults[i].Name < vaults[j].Name })
	b.mu.Lock()
	for _, v := range vaults {
		b.vaults[v.Name] = v
	}
	b.mu.Unlock()
	return vaults, nil
}

func (b *AzureBackend) VaultInfo(vault string) VaultInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	if v, ok := b.vaults[vault]; ok && v.URI != "" {
		return v
	}
	return VaultInfo{Name: vault, URI: keyvault.URI(vault), SoftDelete: true}
}

func (b *AzureBackend) client(vault string) (secretsAPI, error) {
	uri := b.VaultInfo(vault).URI
	b.mu.Lock()
	defer b.mu.Unlock()
	if c, ok := b.clients[uri]; ok {
		return c, nil
	}
	c, err := b.newClient(uri)
	if err != nil {
		return nil, err
	}
	b.clients[uri] = c
	return c, nil
}

func sortByName(items []SecretProps) {
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
}

func (b *AzureBackend) ListSecrets(vault string, refresh bool) (float64, []SecretProps, error) {
	b.mu.Lock()
	cached, ok := b.cache[vault]
	b.mu.Unlock()
	if ok && !refresh {
		return cached.at, cached.items, nil
	}
	c, err := b.client(vault)
	if err != nil {
		return 0, nil, err
	}
	cx, cancel := ctx()
	defer cancel()
	items, err := c.List(cx)
	if err != nil {
		return 0, nil, err
	}
	sortByName(items)
	entry := cacheEntry{at: float64(time.Now().UnixNano()) / 1e9, items: items}
	b.mu.Lock()
	b.cache[vault] = entry
	b.mu.Unlock()
	return entry.at, items, nil
}

func (b *AzureBackend) CachedNames(vault string) map[string]bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]bool{}
	for _, s := range b.cache[vault].items {
		out[s.Name] = true
	}
	return out
}

func (b *AzureBackend) cacheUpsert(vault string, props *SecretProps, name string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cached, ok := b.cache[vault]
	if !ok {
		return
	}
	items := make([]SecretProps, 0, len(cached.items)+1)
	for _, s := range cached.items {
		if s.Name != name {
			items = append(items, s)
		}
	}
	if props != nil {
		items = append(items, *props)
		sortByName(items)
	}
	b.cache[vault] = cacheEntry{at: cached.at, items: items}
}

// GetSecretProps returns the latest version's metadata; it never reads the value, so it also works for
// disabled secrets.
func (b *AzureBackend) GetSecretProps(vault, name string) (SecretProps, error) {
	versions, err := b.ListVersions(vault, name)
	if err != nil {
		return SecretProps{}, err
	}
	if len(versions) == 0 {
		return SecretProps{}, fmt.Errorf("Secret metadata not found: %s: %w", name, ErrNotFound)
	}
	return versions[0], nil
}

func (b *AzureBackend) ListVersions(vault, name string) ([]SecretProps, error) {
	c, err := b.client(vault)
	if err != nil {
		return nil, err
	}
	cx, cancel := ctx()
	defer cancel()
	versions, err := c.Versions(cx, name)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(versions, func(i, j int) bool {
		a, z := versions[i].CreatedOn, versions[j].CreatedOn
		if a == nil || z == nil {
			return a != nil
		}
		return a.After(*z)
	})
	return versions, nil
}

func (b *AzureBackend) GetValue(vault, name, version string) (string, error) {
	c, err := b.client(vault)
	if err != nil {
		return "", err
	}
	cx, cancel := ctx()
	defer cancel()
	return c.Value(cx, name, version)
}

func (b *AzureBackend) SetSecret(vault, name, value string, contentType *string, tags map[string]string) (SecretProps, error) {
	c, err := b.client(vault)
	if err != nil {
		return SecretProps{}, err
	}
	cx, cancel := ctx()
	defer cancel()
	props, err := c.Set(cx, name, value, contentType, tags)
	if err != nil {
		return SecretProps{}, err
	}
	b.cacheUpsert(vault, &props, name)
	return props, nil
}

func (b *AzureBackend) SetEnabled(vault, name string, enabled bool) (SecretProps, error) {
	c, err := b.client(vault)
	if err != nil {
		return SecretProps{}, err
	}
	cx, cancel := ctx()
	defer cancel()
	props, err := c.SetEnabled(cx, name, enabled)
	if err != nil {
		return SecretProps{}, err
	}
	b.cacheUpsert(vault, &props, name)
	return props, nil
}

func (b *AzureBackend) Delete(vault, name string) error {
	c, err := b.client(vault)
	if err != nil {
		return err
	}
	cx, cancel := ctx()
	defer cancel()
	if err := c.Delete(cx, name); err != nil {
		return err
	}
	b.cacheUpsert(vault, nil, name)
	return nil
}

func (b *AzureBackend) Bulk(vault, action string, names []string) []BulkResult {
	results := make([]BulkResult, len(names))
	var wg sync.WaitGroup
	sem := make(chan struct{}, bulkWorkers)
	for i, name := range names {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			var err error
			if action == "delete" {
				err = b.Delete(vault, name)
			} else {
				_, err = b.SetEnabled(vault, name, action == "enable")
			}
			results[i] = BulkResult{Name: name, OK: err == nil}
			if err != nil {
				results[i].Error = Message(err)
			}
		}(i, name)
	}
	wg.Wait()
	return results
}

func (b *AzureBackend) ListDeleted(vault string) ([]DeletedProps, error) {
	c, err := b.client(vault)
	if err != nil {
		return nil, err
	}
	cx, cancel := ctx()
	defer cancel()
	items, err := c.Deleted(cx)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, z := items[i].DeletedOn, items[j].DeletedOn
		if a == nil || z == nil {
			return a != nil
		}
		return a.After(*z)
	})
	return items, nil
}

// Recover undeletes a secret and waits until its metadata is readable (also for a disabled version).
func (b *AzureBackend) Recover(vault, name string) (SecretProps, error) {
	c, err := b.client(vault)
	if err != nil {
		return SecretProps{}, err
	}
	cx, cancel := ctx()
	err = c.Recover(cx, name)
	cancel()
	if err != nil {
		return SecretProps{}, err
	}
	for i := 0; i < 15; i++ {
		props, err := b.GetSecretProps(vault, name)
		if err == nil {
			b.cacheUpsert(vault, &props, name)
			return props, nil
		}
		if !errors.Is(err, ErrNotFound) && !isStatus(err, http.StatusNotFound) {
			return SecretProps{}, err
		}
		b.sleep(2 * time.Second)
	}
	return SecretProps{}, fmt.Errorf("Recovery accepted but metadata is not yet visible: %s. Refresh before retrying.", name)
}

func (b *AzureBackend) Purge(vault, name string) error {
	c, err := b.client(vault)
	if err != nil {
		return err
	}
	cx, cancel := ctx()
	defer cancel()
	return c.Purge(cx, name)
}
