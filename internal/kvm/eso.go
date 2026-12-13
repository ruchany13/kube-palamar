// Package kvm is a local Azure Key Vault UI that uses the `az login` session.
package kvm

// ESO naming convention:
//
//	<app>-<env>--common--<config-path>
//	<app>-<env>--<service>--<config-path>
//	platform--<component>--<secret-path>

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var (
	kvNameRE   = regexp.MustCompile(`^[0-9A-Za-z-]{1,127}$`)
	appRE      = regexp.MustCompile(`^([a-z0-9]+)-([a-z0-9]+)--([a-z0-9]+(?:-[a-z0-9]+)*)--(.+)$`)
	platformRE = regexp.MustCompile(`^platform--([A-Za-z0-9]+(?:-[A-Za-z0-9]+)*)--(.+)$`)
	prefixRE   = regexp.MustCompile(`^([a-z0-9]+-[a-z0-9]+)--`)
	prodNameRE = regexp.MustCompile(`^[a-z0-9]+-prod--`)
	nonProdRE  = regexp.MustCompile(`(?:^|-)(?:dev|test|tst)(?:-|$)`)
	dashesRE   = regexp.MustCompile(`-{3,}`)
)

// ESOName is a parsed secret name.
type ESOName struct {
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

// ParseName classifies a Key Vault secret name by the ESO naming convention.
func ParseName(name string) ESOName {
	if m := appRE.FindStringSubmatch(name); m != nil && !strings.HasPrefix(name, "platform--") {
		scope, path := m[3], m[4]
		k8s := scope + "-secrets"
		if scope == "common" {
			k8s = "shared-secrets"
		}
		return ESOName{Kind: "app", Prefix: sp(m[1] + "-" + m[2]), App: m[1], Env: m[2], Scope: sp(scope), Path: sp(path),
			DotnetKey: sp(strings.ReplaceAll(path, "--", "__")), K8sSecret: sp(k8s)}
	}
	if m := platformRE.FindStringSubmatch(name); m != nil {
		return ESOName{Kind: "platform", Prefix: sp("platform"), Scope: sp(m[1]), Path: sp(m[2])}
	}
	return ESOName{Kind: "other"}
}

// Preset is a filter chip derived from the names in a vault.
type Preset struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Regex *string `json:"regex"`
	Count int     `json:"count"`
}

// DiscoverPresets derives filter presets from the secret names actually present in a vault.
func DiscoverPresets(names []string) []Preset {
	counts := map[string]int{}
	platform, other := 0, 0
	for _, n := range names {
		if strings.HasPrefix(n, "platform--") {
			platform++
			continue
		}
		if m := prefixRE.FindStringSubmatch(n); m != nil && appRE.MatchString(n) {
			counts[m[1]]++
		} else {
			other++
		}
	}
	presets := []Preset{}
	if platform > 0 {
		presets = append(presets, Preset{ID: "platform", Label: "Infra", Regex: sp("^platform--"), Count: platform})
	}
	prefixes := make([]string, 0, len(counts))
	for p := range counts {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	for _, p := range prefixes {
		presets = append(presets, Preset{ID: p, Label: p, Regex: sp("^" + regexp.QuoteMeta(p) + "--"), Count: counts[p]})
	}
	if other > 0 {
		presets = append(presets, Preset{ID: "other", Label: "Non-standard", Count: other})
	}
	return presets
}

// IsProdVault guesses whether a vault is production; unknown vaults count as production.
func IsProdVault(vault string, names []string) bool {
	lower := strings.ToLower(vault)
	if strings.Contains(lower, "prod") {
		return true
	}
	for _, n := range names {
		if prodNameRE.MatchString(n) {
			return true
		}
	}
	return !nonProdRE.MatchString(lower)
}

// NormalizeKey turns `ConnectionStrings:Default` or `ConnectionStrings__Default` into the `--` form.
func NormalizeKey(key string) string {
	key = strings.TrimSpace(key)
	key = strings.ReplaceAll(key, ":", "--")
	key = strings.ReplaceAll(key, "__", "--")
	return strings.Trim(dashesRE.ReplaceAllString(key, "--"), "-")
}

// BuildName builds `<prefix>--<scope>--<key>`; prefix is `<app>-<env>` or `platform`.
func BuildName(prefix, scope, key string) (string, error) {
	name := fmt.Sprintf("%s--%s--%s", prefix, strings.TrimSpace(scope), NormalizeKey(key))
	if !kvNameRE.MatchString(name) {
		return "", fmt.Errorf("Invalid name: letters, digits and '-' only, at most 127 characters.")
	}
	return name, nil
}

// Related shows override relationships between the common scope and service scopes.
func Related(name string, all map[string]bool) map[string]any {
	p := ParseName(name)
	out := map[string]any{"overrides": nil, "overridden_by": []string{}}
	if p.Kind != "app" {
		return out
	}
	if *p.Scope == "common" {
		suffix, head := "--"+*p.Path, *p.Prefix+"--"
		by := []string{}
		for n := range all {
			if n != name && strings.HasPrefix(n, head) && strings.HasSuffix(n, suffix) {
				if q := ParseName(n); q.Path != nil && *q.Path == *p.Path {
					by = append(by, n)
				}
			}
		}
		sort.Strings(by)
		out["overridden_by"] = by
		return out
	}
	if common := *p.Prefix + "--common--" + *p.Path; all[common] {
		out["overrides"] = common
	}
	return out
}

// envKeys maps `<scope>--<config-path>` -> enabled for the `<app>-<env>--` secrets of one vault.
func envKeys(app, env string, items []SecretProps) map[string]bool {
	head := app + "-" + env + "--"
	out := map[string]bool{}
	for _, s := range items {
		if strings.HasPrefix(s.Name, head) && appRE.MatchString(s.Name) {
			out[s.Name[len(head):]] = s.Enabled == nil || *s.Enabled
		}
	}
	return out
}

// CompareEnv is one column of a comparison.
type CompareEnv struct {
	Env   string
	Vault string
	Items []SecretProps
	Error string
}

// CompareEnvs reports which secrets of base exist in the other envs of an app (names only, values are
// never read). Rows are keyed by the name without the `<app>-<env>--` prefix. Cells: ok | disabled |
// missing | error (vault could not be listed).
func CompareEnvs(app string, envs []CompareEnv, base, scope string) map[string]any {
	keys := map[string]map[string]bool{}
	scopeSet := map[string]bool{}
	for _, e := range envs {
		keys[e.Env] = envKeys(app, e.Env, e.Items)
		for k := range keys[e.Env] {
			scopeSet[strings.SplitN(k, "--", 2)[0]] = true
		}
	}
	if scope != "" {
		for env, ks := range keys {
			filtered := map[string]bool{}
			for k, v := range ks {
				if strings.SplitN(k, "--", 2)[0] == scope {
					filtered[k] = v
				}
			}
			keys[env] = filtered
		}
	}
	row := func(key string) map[string]any {
		sc, path, _ := strings.Cut(key, "--")
		cells := map[string]string{}
		for _, e := range envs {
			switch {
			case e.Error != "":
				cells[e.Env] = "error"
			default:
				enabled, ok := keys[e.Env][key]
				switch {
				case !ok:
					cells[e.Env] = "missing"
				case enabled:
					cells[e.Env] = "ok"
				default:
					cells[e.Env] = "disabled"
				}
			}
		}
		return map[string]any{"key": key, "scope": sc, "path": path, "cells": cells}
	}
	baseKeys := sortedKeys(keys[base])
	inBase := keys[base]
	otherSet := map[string]bool{}
	for _, ks := range keys {
		for k := range ks {
			if _, ok := inBase[k]; !ok {
				otherSet[k] = true
			}
		}
	}
	rows, extra := []map[string]any{}, []map[string]any{}
	for _, k := range baseKeys {
		rows = append(rows, row(k))
	}
	for _, k := range sortedKeys(otherSet) {
		extra = append(extra, row(k))
	}
	summary := []map[string]any{}
	for _, e := range envs {
		missing, disabled := 0, 0
		for _, r := range rows {
			if r["cells"].(map[string]string)[e.Env] == "missing" {
				missing++
			}
		}
		for _, r := range append(append([]map[string]any{}, rows...), extra...) {
			if r["cells"].(map[string]string)[e.Env] == "disabled" {
				disabled++
			}
		}
		var errVal any
		if e.Error != "" {
			errVal = e.Error
		}
		summary = append(summary, map[string]any{"env": e.Env, "vault": e.Vault, "error": errVal, "base": e.Env == base,
			"total": len(keys[e.Env]), "missing": missing, "disabled": disabled})
	}
	var scopeVal any
	if scope != "" {
		scopeVal = scope
	}
	return map[string]any{"app": app, "base": base, "scope": scopeVal, "scopes": sortedKeys(scopeSet), "envs": summary,
		"rows": rows, "extra": extra}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
