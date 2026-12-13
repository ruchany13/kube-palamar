// Package keyvault is the Azure Key Vault data plane through the local `az login` session
// (AzureCLICredential), shared by kvm and pgp. Values are returned to the caller and never stored.
package keyvault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets"

	"github.com/ruchany13/kube-palamar/internal/core/server"
)

// Timeout bounds one data-plane call.
const Timeout = 60 * time.Second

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

// Secrets is the part of the Key Vault data plane the tools use (one vault). Tests use fakes.
type Secrets interface {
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

// Credential is the `az login` session.
func Credential() (azcore.TokenCredential, error) { return azidentity.NewAzureCLICredential(nil) }

// URI is the default data-plane URI of a vault name.
func URI(vault string) string { return "https://" + vault + ".vault.azure.net/" }

// NewClient returns the data-plane client of a vault URI.
func NewClient(uri string, cred azcore.TokenCredential) (Secrets, error) {
	c, err := azsecrets.NewClient(uri, cred, nil)
	if err != nil {
		return nil, err
	}
	return &sdkSecrets{c}, nil
}

// Context is a context with Timeout.
func Context() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), Timeout)
}

// ---- errors -------------------------------------------------------------------

func IsStatus(err error, status int) bool {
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

func IsAuthError(err error) bool {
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
	if IsAuthError(err) {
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
			if IsStatus(err, http.StatusNotFound) {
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
	return Str(res.Value), nil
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
		if _, err := s.c.GetDeletedSecret(c, name, nil); err == nil || !IsStatus(err, http.StatusNotFound) {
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

func Str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
