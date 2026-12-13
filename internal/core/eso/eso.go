// Package eso is the Key Vault secret naming convention that External Secrets Operator syncs:
//
//	<app>-<env>--common--<config-path>
//	<app>-<env>--<service>--<config-path>
//	platform--<component>--<secret-path>
//
// App and env are lowercase letters and digits (no dash), so `<app>-<env>--` is unambiguous.
package eso

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	// NameRE is a valid Key Vault secret name.
	NameRE = regexp.MustCompile(`^[0-9A-Za-z-]{1,127}$`)
	// PartRE is a valid app or env name.
	PartRE = regexp.MustCompile(`^[a-z0-9]{1,40}$`)
	// ScopeRE is a valid scope (service) name.
	ScopeRE = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

	AppRE      = regexp.MustCompile(`^([a-z0-9]+)-([a-z0-9]+)--([a-z0-9]+(?:-[a-z0-9]+)*)--(.+)$`)
	platformRE = regexp.MustCompile(`^platform--([A-Za-z0-9]+(?:-[A-Za-z0-9]+)*)--(.+)$`)
	dashesRE   = regexp.MustCompile(`-{3,}`)
)

// Name is a parsed secret name.
type Name struct {
	Kind      string  `json:"kind"` // app | platform | other
	Prefix    *string `json:"prefix"`
	App       string  `json:"app,omitempty"`
	Env       string  `json:"env,omitempty"`
	Scope     *string `json:"scope"`
	Path      *string `json:"path"`
	DotnetKey *string `json:"dotnet_key"`
	K8sSecret *string `json:"k8s_secret"`
}

func sp(s string) *string { return &s }

// Parse classifies a Key Vault secret name by the convention.
func Parse(name string) Name {
	if m := AppRE.FindStringSubmatch(name); m != nil && !strings.HasPrefix(name, "platform--") {
		scope, path := m[3], m[4]
		k8s := scope + "-secrets"
		if scope == "common" {
			k8s = "shared-secrets"
		}
		return Name{Kind: "app", Prefix: sp(m[1] + "-" + m[2]), App: m[1], Env: m[2], Scope: sp(scope), Path: sp(path),
			DotnetKey: sp(strings.ReplaceAll(path, "--", "__")), K8sSecret: sp(k8s)}
	}
	if m := platformRE.FindStringSubmatch(name); m != nil {
		return Name{Kind: "platform", Prefix: sp("platform"), Scope: sp(m[1]), Path: sp(m[2])}
	}
	return Name{Kind: "other"}
}

// NormalizeKey turns `ConnectionStrings:Default` or `ConnectionStrings__Default` into the `--` form.
func NormalizeKey(key string) string {
	key = strings.TrimSpace(key)
	key = strings.ReplaceAll(key, ":", "--")
	key = strings.ReplaceAll(key, "__", "--")
	return strings.Trim(dashesRE.ReplaceAllString(key, "--"), "-")
}

// Build builds `<prefix>--<scope>--<key>`; prefix is `<app>-<env>` or `platform`.
func Build(prefix, scope, key string) (string, error) {
	name := fmt.Sprintf("%s--%s--%s", prefix, strings.TrimSpace(scope), NormalizeKey(key))
	if !NameRE.MatchString(name) {
		return "", fmt.Errorf("Invalid name: letters, digits and '-' only, at most 127 characters.")
	}
	return name, nil
}

// AppSecret builds `<app>-<env>--<scope>--<key>` and checks every part.
func AppSecret(app, env, scope, key string) (string, error) {
	if !PartRE.MatchString(app) || !PartRE.MatchString(env) {
		return "", fmt.Errorf("app %q and env %q must be lowercase letters and digits", app, env)
	}
	if !ScopeRE.MatchString(scope) {
		return "", fmt.Errorf("scope %q must be lowercase letters, digits and single dashes", scope)
	}
	return Build(app+"-"+env, scope, key)
}
