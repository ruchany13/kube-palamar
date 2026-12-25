package demo

import (
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/keyvault"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/kvm"
)

type azureFile struct {
	Subscriptions []struct {
		ID      string      `yaml:"id"`
		Name    string      `yaml:"name"`
		Tenant  string      `yaml:"tenant"`
		Default bool        `yaml:"default"`
		Vaults  []vaultFile `yaml:"vaults"`
	} `yaml:"subscriptions"`
}

type vaultFile struct {
	Name            string       `yaml:"name"`
	ResourceGroup   string       `yaml:"resource_group"`
	Location        string       `yaml:"location"`
	RBAC            bool         `yaml:"rbac"`
	PurgeProtection bool         `yaml:"purge_protection"`
	RetentionDays   int32        `yaml:"retention_days"`
	Denied          bool         `yaml:"denied"`
	Secrets         []secretFile `yaml:"secrets"`
	Deleted         []secretFile `yaml:"deleted"`
}

type secretFile struct {
	Name           string            `yaml:"name"`
	Value          string            `yaml:"value"`
	OldValues      []string          `yaml:"old_values"` // newest first
	ContentType    string            `yaml:"content_type"`
	Tags           map[string]string `yaml:"tags"`
	AgeDays        int               `yaml:"age_days"`
	ExpiresInDays  *int              `yaml:"expires_in_days"`
	Disabled       bool              `yaml:"disabled"`
	DeletedDaysAgo int               `yaml:"deleted_days_ago"`
}

type version struct {
	props kvm.SecretProps
	value string
}

type secret struct {
	versions  []*version // newest first
	deletedOn *time.Time
}

type vault struct {
	info    kvm.VaultInfo
	denied  bool
	secrets map[string]*secret
}

// azure is kvm's Backend in memory. It refuses what Azure refuses: reading a disabled secret, writing to a
// soft-deleted name, purging a vault with purge protection.
type azure struct {
	mu     sync.Mutex
	subs   []kvm.Subscription
	bySub  map[string][]string
	vaults map[string]*vault
	serial int
}

var _ kvm.Backend = (*azure)(nil)

func ptr[T any](v T) *T { return &v }

func loadAzure(path string) (*azure, error) {
	var f azureFile
	if err := load(path, &f); err != nil {
		return nil, err
	}
	a := &azure{bySub: map[string][]string{}, vaults: map[string]*vault{}}
	now := time.Now().UTC().Truncate(time.Second)
	for _, s := range f.Subscriptions {
		a.subs = append(a.subs, kvm.Subscription{ID: s.ID, Name: s.Name, Tenant: s.Tenant, Default: s.Default})
		for _, vf := range s.Vaults {
			v := &vault{denied: vf.Denied, secrets: map[string]*secret{}, info: kvm.VaultInfo{
				Name: vf.Name, ResourceGroup: vf.ResourceGroup, Location: vf.Location, URI: keyvault.URI(vf.Name), RBAC: vf.RBAC,
				SoftDelete: true, PurgeProtection: vf.PurgeProtection, RetentionDays: ptr(vf.RetentionDays)}}
			for _, sf := range vf.Secrets {
				v.secrets[sf.Name] = a.secret(sf, now)
			}
			for _, sf := range vf.Deleted {
				d := a.secret(sf, now.AddDate(0, 0, -sf.DeletedDaysAgo))
				d.deletedOn = ptr(now.AddDate(0, 0, -sf.DeletedDaysAgo))
				v.secrets[sf.Name] = d
			}
			a.vaults[vf.Name] = v
			a.bySub[s.ID] = append(a.bySub[s.ID], vf.Name)
		}
	}
	return a, nil
}

func (a *azure) secret(f secretFile, now time.Time) *secret {
	s := &secret{}
	var contentType *string
	if f.ContentType != "" {
		contentType = ptr(f.ContentType)
	}
	for i, value := range append([]string{f.Value}, f.OldValues...) {
		v := a.version(f.Name, value, contentType, f.Tags, now.AddDate(0, 0, -f.AgeDays-30*i))
		v.props.Enabled = ptr(!f.Disabled)
		if f.ExpiresInDays != nil && i == 0 {
			v.props.ExpiresOn = ptr(now.AddDate(0, 0, *f.ExpiresInDays))
		}
		s.versions = append(s.versions, v)
	}
	return s
}

func (a *azure) version(name, value string, contentType *string, tags map[string]string, at time.Time) *version {
	a.serial++
	if tags == nil {
		tags = map[string]string{}
	}
	return &version{value: value, props: kvm.SecretProps{Name: name, Version: fmt.Sprintf("%032x", a.serial), Enabled: ptr(true),
		CreatedOn: ptr(at), UpdatedOn: ptr(at), ContentType: contentType, Tags: tags}}
}

// open returns a readable vault; mu must be held.
func (a *azure) open(name string) (*vault, error) {
	v := a.vaults[name]
	if v == nil {
		return nil, server.Errf(http.StatusBadGateway, "dial tcp: lookup %s.vault.azure.net: no such host", name)
	}
	if v.denied {
		return nil, server.Errf(http.StatusForbidden, "Forbidden: Caller is not authorized to perform action on resource (%s).", name)
	}
	return v, nil
}

// find returns a secret that is (deleted) or is not soft-deleted; mu must be held.
func (a *azure) find(vaultName, name string, deleted bool) (*vault, *secret, error) {
	v, err := a.open(vaultName)
	if err != nil {
		return nil, nil, err
	}
	s := v.secrets[name]
	if s == nil || (s.deletedOn != nil) != deleted {
		return nil, nil, fmt.Errorf("A secret with (name/id) %s was not found in this key vault: %w", name, kvm.ErrNotFound)
	}
	return v, s, nil
}

func (a *azure) ListSubscriptions() ([]kvm.Subscription, error) { return a.subs, nil }

func (a *azure) ListVaults(subscription string) ([]kvm.VaultInfo, error) {
	out := []kvm.VaultInfo{}
	for _, name := range a.bySub[subscription] {
		out = append(out, a.vaults[name].info)
	}
	return out, nil
}

func (a *azure) VaultInfo(name string) kvm.VaultInfo {
	if v := a.vaults[name]; v != nil {
		return v.info
	}
	return kvm.VaultInfo{Name: name, URI: keyvault.URI(name), SoftDelete: true}
}

func (a *azure) ListSecrets(name string, _ bool) (float64, []kvm.SecretProps, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v, err := a.open(name)
	if err != nil {
		return 0, nil, err
	}
	out := []kvm.SecretProps{}
	for _, s := range v.secrets {
		if s.deletedOn == nil {
			out = append(out, s.versions[0].props)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return float64(time.Now().UnixNano()) / 1e9, out, nil
}

func (a *azure) CachedNames(name string) map[string]bool {
	out := map[string]bool{}
	_, items, _ := a.ListSecrets(name, false)
	for _, s := range items {
		out[s.Name] = true
	}
	return out
}

func (a *azure) GetSecretProps(vault, name string) (kvm.SecretProps, error) {
	versions, err := a.ListVersions(vault, name)
	if err != nil {
		return kvm.SecretProps{}, err
	}
	return versions[0], nil
}

func (a *azure) ListVersions(vault, name string) ([]kvm.SecretProps, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, s, err := a.find(vault, name, false)
	if err != nil {
		return nil, err
	}
	out := make([]kvm.SecretProps, len(s.versions))
	for i, v := range s.versions {
		out[i] = v.props
	}
	return out, nil
}

func (a *azure) GetValue(vault, name, id string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, s, err := a.find(vault, name, false)
	if err != nil {
		return "", err
	}
	for _, v := range s.versions {
		if id != "" && v.props.Version != id {
			continue
		}
		if !*v.props.Enabled {
			return "", server.Errf(http.StatusForbidden, "Forbidden: Operation get is not allowed on a disabled secret.")
		}
		return v.value, nil
	}
	return "", fmt.Errorf("Version %s of %s: %w", id, name, kvm.ErrNotFound)
}

func (a *azure) SetSecret(vault, name, value string, contentType *string, tags map[string]string) (kvm.SecretProps, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v, err := a.open(vault)
	if err != nil {
		return kvm.SecretProps{}, err
	}
	s := v.secrets[name]
	if s == nil {
		s = &secret{}
		v.secrets[name] = s
	}
	if s.deletedOn != nil {
		return kvm.SecretProps{}, server.Conflict("Conflict: Secret %s is currently in a deleted but recoverable state, and its name cannot be reused.", name)
	}
	next := a.version(name, value, contentType, tags, time.Now().UTC())
	s.versions = append([]*version{next}, s.versions...)
	return next.props, nil
}

func (a *azure) SetEnabled(vault, name string, enabled bool) (kvm.SecretProps, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, s, err := a.find(vault, name, false)
	if err != nil {
		return kvm.SecretProps{}, err
	}
	p := &s.versions[0].props
	p.Enabled, p.UpdatedOn = ptr(enabled), ptr(time.Now().UTC())
	return *p, nil
}

func (a *azure) Delete(vault, name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, s, err := a.find(vault, name, false)
	if err != nil {
		return err
	}
	s.deletedOn = ptr(time.Now().UTC())
	return nil
}

func (a *azure) Bulk(vault, action string, names []string) []kvm.BulkResult {
	out := make([]kvm.BulkResult, len(names))
	for i, name := range names {
		var err error
		if action == "delete" {
			err = a.Delete(vault, name)
		} else {
			_, err = a.SetEnabled(vault, name, action == "enable")
		}
		out[i] = kvm.BulkResult{Name: name, OK: err == nil}
		if err != nil {
			out[i].Error = kvm.Message(err)
		}
	}
	return out
}

func (a *azure) ListDeleted(name string) ([]kvm.DeletedProps, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v, err := a.open(name)
	if err != nil {
		return nil, err
	}
	out := []kvm.DeletedProps{}
	for name, s := range v.secrets {
		if s.deletedOn != nil {
			p := s.versions[0].props
			out = append(out, kvm.DeletedProps{Name: name, DeletedOn: s.deletedOn, ContentType: p.ContentType, UpdatedOn: p.UpdatedOn,
				PurgeOn: ptr(s.deletedOn.AddDate(0, 0, int(*v.info.RetentionDays)))})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeletedOn.After(*out[j].DeletedOn) })
	return out, nil
}

func (a *azure) Recover(vault, name string) (kvm.SecretProps, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, s, err := a.find(vault, name, true)
	if err != nil {
		return kvm.SecretProps{}, err
	}
	s.deletedOn = nil
	return s.versions[0].props, nil
}

func (a *azure) Purge(vault, name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	v, _, err := a.find(vault, name, true)
	if err != nil {
		return err
	}
	if v.info.PurgeProtection {
		return server.Errf(http.StatusForbidden, "Forbidden: Operation purge is not allowed because purge protection is enabled for this vault.")
	}
	delete(v.secrets, name)
	return nil
}
