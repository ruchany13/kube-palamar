package pgp

import (
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"

	"github.com/ruchany13/kube-palamar/internal/core/keyvault"
)

// Vault is what pgp needs from Key Vault; only used when key_vault is on. Tests use a fake.
type Vault interface {
	// Names lists secret names with their enabled flag (never values); cached per vault.
	Names(vault string, refresh bool) (float64, map[string]bool, error)
	// Get reads a value; found is false when the secret does not exist.
	Get(vault, name string) (value string, found bool, err error)
	// Set writes value unless the current value is the same; changed reports whether it wrote.
	Set(vault, name, value string) (changed bool, err error)
	// Forget drops a vault's cached names (after a run wrote to it).
	Forget(vault string)
}

// AzureVault uses the `az login` session.
type AzureVault struct {
	mu        sync.Mutex
	cred      azcore.TokenCredential
	newClient func(uri string) (keyvault.Secrets, error)
	clients   map[string]keyvault.Secrets
	names     map[string]namesEntry
}

type namesEntry struct {
	at    float64
	names map[string]bool
}

// NewAzureVault creates the credential lazily, on the first Key Vault call.
func NewAzureVault() *AzureVault {
	return &AzureVault{clients: map[string]keyvault.Secrets{}, names: map[string]namesEntry{}}
}

func (v *AzureVault) client(vault string) (keyvault.Secrets, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if c, ok := v.clients[vault]; ok {
		return c, nil
	}
	if v.newClient == nil {
		cred, err := keyvault.Credential()
		if err != nil {
			return nil, err
		}
		v.cred = cred
		v.newClient = func(uri string) (keyvault.Secrets, error) { return keyvault.NewClient(uri, cred) }
	}
	c, err := v.newClient(keyvault.URI(vault))
	if err != nil {
		return nil, err
	}
	v.clients[vault] = c
	return c, nil
}

func (v *AzureVault) Names(vault string, refresh bool) (float64, map[string]bool, error) {
	v.mu.Lock()
	e, ok := v.names[vault]
	v.mu.Unlock()
	if ok && !refresh {
		return e.at, e.names, nil
	}
	c, err := v.client(vault)
	if err != nil {
		return 0, nil, err
	}
	ctx, cancel := keyvault.Context()
	defer cancel()
	items, err := c.List(ctx)
	if err != nil {
		return 0, nil, err
	}
	e = namesEntry{at: float64(time.Now().UnixNano()) / 1e9, names: map[string]bool{}}
	for _, s := range items {
		e.names[s.Name] = s.Enabled == nil || *s.Enabled
	}
	v.mu.Lock()
	v.names[vault] = e
	v.mu.Unlock()
	return e.at, e.names, nil
}

func (v *AzureVault) Get(vault, name string) (string, bool, error) {
	c, err := v.client(vault)
	if err != nil {
		return "", false, err
	}
	ctx, cancel := keyvault.Context()
	defer cancel()
	value, err := c.Value(ctx, name, "")
	if keyvault.IsStatus(err, http.StatusNotFound) || errors.Is(err, keyvault.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

func (v *AzureVault) Set(vault, name, value string) (bool, error) {
	cur, found, err := v.Get(vault, name)
	if err != nil {
		return false, err
	}
	if found && cur == value {
		return false, nil
	}
	c, err := v.client(vault)
	if err != nil {
		return false, err
	}
	ctx, cancel := keyvault.Context()
	defer cancel()
	if _, err := c.Set(ctx, name, value, nil, nil); err != nil {
		return false, err
	}
	return true, nil
}

func (v *AzureVault) Forget(vault string) {
	v.mu.Lock()
	delete(v.names, vault)
	v.mu.Unlock()
}
