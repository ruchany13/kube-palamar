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
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/keyvault/armkeyvault"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets"

	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/core/server"
)

const (
	bulkWorkers  = 8
	azureTimeout = 60 * time.Second
)

// SecretProps is secret metadata (never the value).
type SecretProps struct {
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Enabled     *bool             `json:"enabled"`
	CreatedOn   *time.Time        `json:"created_on"`
	UpdatedOn   *time.Time        `json:"updated_on"`
	ExpiresOn   *time.Time        `json:"expires_on"`
	NotBefore   *time.Time        `json:"not_before"`
	ContentType *string           `json:"content_type"`
	Tags        map[string]string `json:"tags"`
	Managed     bool              `json:"managed"`
}

// DeletedProps is a soft-deleted secret.
type DeletedProps struct {
	Name        string     `json:"name"`
	DeletedOn   *time.Time `json:"deleted_on"`
	PurgeOn     *time.Time `json:"purge_on"`
	ContentType *string    `json:"content_type"`
	UpdatedOn   *time.Time `json:"updated_on"`
}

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

// secretsAPI is the part of the Key Vault data plane the backend uses (one vault).
type secretsAPI interface {
	List(ctx context.Context) ([]SecretProps, error)
	Versions(ctx context.Context, name string) ([]SecretProps, error)
	Value(ctx context.Context, name, version string) (string, error)
	Set(ctx context.Context, name, value string, contentType *string, tags map[string]string) (SecretProps, error)
	SetEnabled(ctx context.Context, name string, enabled bool) (SecretProps, error)
	Delete(ctx context.Context, name string) error
	Deleted(ctx context.Context) ([]DeletedProps, error)
	Recover(ctx context.Context, name string) error
	Purge(ctx context.Context, name string) error
}

// ErrNotFound marks a missing secret (HTTP 404).
var ErrNotFound = errors.New("not found")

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
	cred, err := azidentity.NewAzureCLICredential(nil)
	if err != nil {
		return nil, err
	}
	b := newBackend(r, func(uri string) (secretsAPI, error) {
		c, err := azsecrets.NewClient(uri, cred, nil)
		if err != nil {
			return nil, err
		}
		return &sdkSecrets{c}, nil
	})
	b.cred = cred
	return b, nil
}

func newBackend(r run.Runner, newClient func(string) (secretsAPI, error)) *AzureBackend {
	return &AzureBackend{runner: r, newClient: newClient, sleep: time.Sleep, clients: map[string]secretsAPI{},
		vaults: map[string]VaultInfo{}, cache: map[string]cacheEntry{}}
}

func ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), azureTimeout)
}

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
	return VaultInfo{Name: vault, URI: "https://" + vault + ".vault.azure.net/", SoftDelete: true}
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

// ---- errors -------------------------------------------------------------------

func isStatus(err error, status int) bool {
	var re *azcore.ResponseError
	return errors.As(err, &re) && re.StatusCode == status
}

// Message is a one-line description of an Azure error.
func Message(err error) string {
	var re *azcore.ResponseError
	if errors.As(err, &re) {
		msg := re.ErrorCode
		if m := azureMessage(re.Error()); m != "" {
			if msg != "" {
				msg += ": "
			}
			msg += m
		}
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", re.StatusCode)
		}
		return msg
	}
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(err.Error()), "\n", 2)[0])
	if line == "" {
		return fmt.Sprintf("%T", err)
	}
	return line
}

// azureMessage pulls "message" out of the JSON body azcore puts in the error text.
func azureMessage(text string) string {
	i := strings.Index(text, "{")
	if i < 0 {
		return ""
	}
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	dec := json.NewDecoder(strings.NewReader(text[i:]))
	if dec.Decode(&body) != nil {
		return ""
	}
	return strings.SplitN(body.Error.Message, "\n", 2)[0]
}

func isAuthError(err error) bool {
	var af *azidentity.AuthenticationFailedError
	if errors.As(err, &af) {
		return true
	}
	for e := err; e != nil; e = errors.Unwrap(e) {
		if strings.Contains(fmt.Sprintf("%T", e), "azidentity") {
			return true
		}
	}
	msg := err.Error()
	return strings.Contains(msg, "az login") || strings.Contains(msg, "AzureCLICredential")
}

// HTTPError maps an error to the API's status and message.
func HTTPError(err error) error {
	if err == nil {
		return nil
	}
	var se *server.Error
	if errors.As(err, &se) {
		return err
	}
	if errors.Is(err, ErrNotFound) {
		return server.NotFound("%s", Message(err))
	}
	var re *azcore.ResponseError
	if errors.As(err, &re) {
		status := re.StatusCode
		if status < 400 || status >= 600 {
			status = http.StatusBadGateway
		}
		return server.Errf(status, "%s", Message(err))
	}
	if isAuthError(err) {
		return server.Errf(http.StatusUnauthorized, "Azure authentication failed. Run `az login`. %s", Message(err))
	}
	return server.Errf(http.StatusBadGateway, "%s", Message(err))
}

// ---- azsecrets ------------------------------------------------------------------

type sdkSecrets struct{ c *azsecrets.Client }

func tagsOf(t map[string]*string) map[string]string {
	out := map[string]string{}
	for k, v := range t {
		if v != nil {
			out[k] = *v
		}
	}
	return out
}

func propsOf(id *azsecrets.ID, a *azsecrets.SecretAttributes, contentType *string, tags map[string]*string, managed *bool) SecretProps {
	p := SecretProps{ContentType: contentType, Tags: tagsOf(tags), Managed: managed != nil && *managed}
	if id != nil {
		p.Name, p.Version = id.Name(), id.Version()
	}
	if a != nil {
		p.Enabled, p.CreatedOn, p.UpdatedOn, p.ExpiresOn, p.NotBefore = a.Enabled, a.Created, a.Updated, a.Expires, a.NotBefore
	}
	return p
}

func secretProps(s azsecrets.Secret) SecretProps {
	return propsOf(s.ID, s.Attributes, s.ContentType, s.Tags, s.Managed)
}

func (s *sdkSecrets) List(c context.Context) ([]SecretProps, error) {
	out := []SecretProps{}
	pager := s.c.NewListSecretPropertiesPager(nil)
	for pager.More() {
		page, err := pager.NextPage(c)
		if err != nil {
			return nil, err
		}
		for _, p := range page.Value {
			out = append(out, propsOf(p.ID, p.Attributes, p.ContentType, p.Tags, p.Managed))
		}
	}
	return out, nil
}

func (s *sdkSecrets) Versions(c context.Context, name string) ([]SecretProps, error) {
	out := []SecretProps{}
	pager := s.c.NewListSecretPropertiesVersionsPager(name, nil)
	for pager.More() {
		page, err := pager.NextPage(c)
		if err != nil {
			if isStatus(err, http.StatusNotFound) {
				return out, nil
			}
			return nil, err
		}
		for _, p := range page.Value {
			out = append(out, propsOf(p.ID, p.Attributes, p.ContentType, p.Tags, p.Managed))
		}
	}
	return out, nil
}

func (s *sdkSecrets) Value(c context.Context, name, version string) (string, error) {
	res, err := s.c.GetSecret(c, name, version, nil)
	if err != nil {
		return "", err
	}
	return str(res.Value), nil
}

func (s *sdkSecrets) Set(c context.Context, name, value string, contentType *string, tags map[string]string) (SecretProps, error) {
	params := azsecrets.SetSecretParameters{Value: &value, ContentType: contentType}
	if tags != nil {
		params.Tags = map[string]*string{}
		for k, v := range tags {
			params.Tags[k] = to.Ptr(v)
		}
	}
	res, err := s.c.SetSecret(c, name, params, nil)
	if err != nil {
		return SecretProps{}, err
	}
	return secretProps(res.Secret), nil
}

func (s *sdkSecrets) SetEnabled(c context.Context, name string, enabled bool) (SecretProps, error) {
	res, err := s.c.UpdateSecretProperties(c, name, "", azsecrets.UpdateSecretPropertiesParameters{
		SecretAttributes: &azsecrets.SecretAttributes{Enabled: &enabled}}, nil)
	if err != nil {
		return SecretProps{}, err
	}
	return secretProps(res.Secret), nil
}

// Delete soft-deletes and waits until the deletion is complete (like the SDK pollers of other languages),
// so a recover or purge right after works.
func (s *sdkSecrets) Delete(c context.Context, name string) error {
	if _, err := s.c.DeleteSecret(c, name, nil); err != nil {
		return err
	}
	for i := 0; i < 30; i++ {
		if _, err := s.c.GetDeletedSecret(c, name, nil); err == nil || !isStatus(err, http.StatusNotFound) {
			return nil
		}
		select {
		case <-c.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
	return nil
}

func (s *sdkSecrets) Deleted(c context.Context) ([]DeletedProps, error) {
	out := []DeletedProps{}
	pager := s.c.NewListDeletedSecretPropertiesPager(nil)
	for pager.More() {
		page, err := pager.NextPage(c)
		if err != nil {
			return nil, err
		}
		for _, d := range page.Value {
			item := DeletedProps{DeletedOn: d.DeletedDate, PurgeOn: d.ScheduledPurgeDate, ContentType: d.ContentType}
			if d.ID != nil {
				item.Name = d.ID.Name()
			}
			if d.Attributes != nil {
				item.UpdatedOn = d.Attributes.Updated
			}
			out = append(out, item)
		}
	}
	return out, nil
}

func (s *sdkSecrets) Recover(c context.Context, name string) error {
	_, err := s.c.RecoverDeletedSecret(c, name, nil)
	return err
}

func (s *sdkSecrets) Purge(c context.Context, name string) error {
	_, err := s.c.PurgeDeletedSecret(c, name, nil)
	return err
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
