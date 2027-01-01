package mcp

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/kvm"
)

const maxSecrets = 300

var kvmModule = module{name: "kvm", header: kvm.APIHeader, add: addKVM, routes: []string{
	"GET /api/compare/apps",
	"GET /api/compare",
	"GET /api/vaults/{vault}/secrets",
}}

type kvmApp struct {
	App  string         `json:"app"`
	Envs []kvm.EnvVault `json:"envs"`
}

type kvmAppsOut struct {
	Apps []kvmApp `json:"apps"`
}

type kvmCompareIn struct {
	App     string `json:"app" jsonschema:"app name from kvm_apps"`
	Base    string `json:"base" jsonschema:"environment the others are compared with, e.g. stage"`
	Scope   string `json:"scope,omitempty" jsonschema:"only this scope: a service name, or the shared scope (naming.shared_scope in the answer, usually common)"`
	All     bool   `json:"all,omitempty" jsonschema:"also list secrets that are present and enabled in every environment"`
	Refresh bool   `json:"refresh,omitempty" jsonschema:"read the vaults again instead of palamar's cached names"`
}

type kvmEnv struct {
	Env      string `json:"env"`
	Vault    string `json:"vault"`
	Error    string `json:"error,omitempty"`
	Total    int    `json:"total"`
	Missing  int    `json:"missing"`
	Disabled int    `json:"disabled"`
}

type kvmRow struct {
	Key   string            `json:"key" jsonschema:"<scope>--<path>, without the app and the environment"`
	Cells map[string]string `json:"cells"`
}

type kvmCompareOut struct {
	App     string         `json:"app"`
	Base    string         `json:"base"`
	Naming  eso.Convention `json:"naming" jsonschema:"how the secret names are laid out"`
	Scopes  []string       `json:"scopes"`
	Envs    []kvmEnv       `json:"envs"`
	Rows    []kvmRow       `json:"rows" jsonschema:"secrets of the base environment; a cell is ok, disabled, missing or error"`
	Extra   []kvmRow       `json:"extra" jsonschema:"secrets that other environments have and the base does not"`
	Omitted int            `json:"omitted,omitempty" jsonschema:"rows left out; narrow with scope"`
}

type kvmListIn struct {
	Vault   string `json:"vault" jsonschema:"vault name from kvm_apps"`
	Search  string `json:"search,omitempty" jsonschema:"only names containing this text"`
	Refresh bool   `json:"refresh,omitempty" jsonschema:"read the vault again instead of palamar's cached names"`
}

// kvmSecret leaves out tags and the content type: they are free text and may hold anything.
type kvmSecret struct {
	Name      string `json:"name"`
	Enabled   *bool  `json:"enabled"`
	UpdatedOn any    `json:"updated_on,omitempty"`
	ExpiresOn any    `json:"expires_on,omitempty"`
}

type kvmListOut struct {
	Vault   string          `json:"vault"`
	Prod    bool            `json:"prod"`
	Naming  *eso.Convention `json:"naming,omitempty" jsonschema:"how to read the names: the template of an app's secrets (or the regex), the shared scope, and the prefixes of groups that belong to no app; missing when the name layout is turned off in kvm"`
	Total   int             `json:"total" jsonschema:"secrets that match"`
	Secrets []kvmSecret     `json:"secrets"`
	Omitted int             `json:"omitted,omitempty" jsonschema:"matches left out; narrow with search"`
}

func addKVM(s *sdk.Server, c *client, _ Options) {
	apps := func(ctx context.Context) ([]kvmApp, error) {
		var out []kvmApp
		err := c.call(ctx, "GET", "/kvm/api/compare/apps", nil, nil, &out)
		return out, err
	}

	sdk.AddTool(s, &sdk.Tool{Name: "kvm_apps", Annotations: reads("Apps and vaults"),
		Description: "List the apps in palamar's settings with the Azure Key Vault of each environment."},
		func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, kvmAppsOut, error) {
			list, err := apps(ctx)
			return nil, kvmAppsOut{Apps: list}, err
		})

	sdk.AddTool(s, &sdk.Tool{Name: "kvm_compare", Annotations: reads("Compare environments"),
		Description: "Compare which secrets exist in an app's environments. Names only, never values: two environments " +
			"that both have a secret may still hold different values. By default only differences are listed. Works only while the name layout is on in kvm's settings."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in kvmCompareIn) (*sdk.CallToolResult, kvmCompareOut, error) {
			q := url.Values{"app": {in.App}, "base": {in.Base}}
			if in.Scope != "" {
				q.Set("scope", in.Scope)
			}
			if in.Refresh {
				q.Set("refresh", "true")
			}
			var out kvmCompareOut
			if err := c.call(ctx, "GET", "/kvm/api/compare", q, nil, &out); err != nil {
				return nil, kvmCompareOut{}, err
			}
			if !in.All {
				out.Rows = differing(out.Rows)
			}
			for i := range out.Envs {
				out.Envs[i].Error = maskText(out.Envs[i].Error)
			}
			var a, b int
			out.Rows, a = cut(out.Rows, maxSecrets)
			out.Extra, b = cut(out.Extra, maxSecrets)
			out.Omitted = a + b
			return nil, out, nil
		})

	sdk.AddTool(s, &sdk.Tool{Name: "kvm_list_secrets", Annotations: reads("List secret names"),
		Description: "List the secret names in one vault of palamar's settings, with whether each is enabled, when it was " +
			"updated and when it expires. Never values."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in kvmListIn) (*sdk.CallToolResult, kvmListOut, error) {
			// The vault name becomes a host name that gets the user's Azure token: configured vaults only.
			list, err := apps(ctx)
			if err != nil {
				return nil, kvmListOut{}, err
			}
			if !configured(list, in.Vault) {
				return nil, kvmListOut{}, fmt.Errorf("vault %q is not in palamar's settings; kvm_apps lists the vaults", in.Vault)
			}
			q := url.Values{}
			if in.Refresh {
				q.Set("refresh", "true")
			}
			var res struct {
				Prod    bool            `json:"prod"`
				Naming  *eso.Convention `json:"naming"`
				Secrets []kvmSecret     `json:"secrets"`
			}
			if err := c.call(ctx, "GET", "/kvm/api/vaults/"+in.Vault+"/secrets", q, nil, &res); err != nil {
				return nil, kvmListOut{}, err
			}
			out := kvmListOut{Vault: in.Vault, Prod: res.Prod, Naming: res.Naming, Secrets: []kvmSecret{}}
			for _, sec := range res.Secrets {
				if strings.Contains(strings.ToLower(sec.Name), strings.ToLower(in.Search)) {
					out.Secrets = append(out.Secrets, sec)
				}
			}
			out.Total = len(out.Secrets)
			out.Secrets, out.Omitted = cut(out.Secrets, maxSecrets)
			return nil, out, nil
		})
}

func configured(apps []kvmApp, vault string) bool {
	for _, a := range apps {
		for _, e := range a.Envs {
			if e.Vault == vault {
				return true
			}
		}
	}
	return false
}

func differing(rows []kvmRow) []kvmRow {
	out := []kvmRow{}
	for _, r := range rows {
		for _, state := range r.Cells {
			if state != "ok" {
				out = append(out, r)
				break
			}
		}
	}
	return out
}
