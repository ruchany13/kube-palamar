// Package eso is the Key Vault secret naming convention that External Secrets Operator syncs:
//
//	<app>-<env>--common--<config-path>
//	<app>-<env>--<service>--<config-path>
//	platform--<component>--<secret-path>
//
// This is the default. The layout of the first two, the shared scope (`common`), the groups (`platform`) and
// the Kubernetes secret names are settings: Naming, the `naming:` section. Naming.Resolve gives the
// Convention that reads (Parse) and builds (AppSecret, GroupSecret) names.
package eso

import (
	"regexp"
	"strings"
)

var (
	// NameRE is a valid Key Vault secret name.
	NameRE = regexp.MustCompile(`^[0-9A-Za-z-]{1,127}$`)
	// ScopeRE is a valid scope (service) name.
	ScopeRE = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

	componentRE = regexp.MustCompile(`^([A-Za-z0-9]+(?:-[A-Za-z0-9]+)*)--(.+)$`)
	dashesRE    = regexp.MustCompile(`-{3,}`)
)

// The kinds of a secret name.
const (
	KindApp   = "app"
	KindGroup = "platform" // a name of any group; called after the default one
	KindOther = "other"
)

// Name is a parsed secret name.
type Name struct {
	Kind      string  `json:"kind"`
	Prefix    *string `json:"prefix"`
	App       string  `json:"app,omitempty"`
	Env       string  `json:"env,omitempty"`
	Scope     *string `json:"scope"`
	Path      *string `json:"path"`
	DotnetKey *string `json:"dotnet_key"`
	K8sSecret *string `json:"k8s_secret"`
}

func sp(s string) *string { return &s }

// NormalizeKey turns `ConnectionStrings:Default` or `ConnectionStrings__Default` into the `--` form.
func NormalizeKey(key string) string {
	key = strings.TrimSpace(key)
	key = strings.ReplaceAll(key, ":", "--")
	key = strings.ReplaceAll(key, "__", "--")
	return strings.Trim(dashesRE.ReplaceAllString(key, "--"), "-")
}

// AppSecret is Default().AppSecret: the name of an app's secret in the default layout.
func AppSecret(app, env, scope, key string) (string, error) {
	return Default().AppSecret(app, env, scope, key)
}
