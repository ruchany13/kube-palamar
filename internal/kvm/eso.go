// Package kvm is a local Azure Key Vault UI that uses the `az login` session.
package kvm

import (
	"regexp"
	"sort"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
)

var (
	kvNameRE   = eso.NameRE
	prodNameRE = regexp.MustCompile(`^[a-z0-9]+-prod--`)
	nonProdRE  = regexp.MustCompile(`(?:^|-)(?:dev|test|tst)(?:-|$)`)
)

// ESOName is a parsed secret name.
type ESOName = eso.Name

func sp(s string) *string { return &s }

// Related shows override relationships between the shared scope and service scopes.
func Related(conv eso.Convention, name string, all map[string]bool) map[string]any {
	p := conv.Parse(name)
	out := map[string]any{"overrides": nil, "overridden_by": []string{}}
	if p.Kind != eso.KindApp || !conv.Has(p.App, "scope") {
		return out
	}
	by := []string{}
	for _, n := range sortedKeys(all) {
		q := conv.Parse(n)
		if n == name || q.Kind != eso.KindApp || q.App != p.App || q.Env != p.Env || *q.Path != *p.Path {
			continue
		}
		if *p.Scope == conv.SharedScope {
			by = append(by, n)
		} else if *q.Scope == conv.SharedScope {
			out["overrides"] = n
		}
	}
	out["overridden_by"] = by
	return out
}

// scopeKey is a secret of an app without the environment: what a comparison matches.
type scopeKey struct{ scope, path string }

func (k scopeKey) String() string {
	if k.scope == "" { // the names have none
		return k.path
	}
	return k.scope + "--" + k.path
}

// envKeys maps scope and path -> enabled for the secrets of one vault that belong to an app's environment.
func envKeys(conv eso.Convention, app, env string, items []SecretProps) map[scopeKey]bool {
	out := map[scopeKey]bool{}
	for _, s := range items {
		if p := conv.Parse(s.Name); p.Kind == eso.KindApp && p.App == app && p.Env == env {
			k := scopeKey{*p.Scope, *p.Path}
			out[k] = out[k] || s.Enabled == nil || *s.Enabled
		}
	}
	return out
}

func sortedScopeKeys[V any](m map[scopeKey]V) []scopeKey {
	out := make([]scopeKey, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].String(), out[j].String()
		return a < b || a == b && out[i].scope < out[j].scope
	})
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
// never read). Rows are keyed by scope and path, whatever the layout of the names. Cells: ok | disabled |
// missing | error (vault could not be listed).
func CompareEnvs(conv eso.Convention, app string, envs []CompareEnv, base, scope string) map[string]any {
	var targets []eso.AppEnv
	for _, e := range envs {
		targets = append(targets, eso.AppEnv{App: app, Env: e.Env, Vault: e.Vault})
	}
	keys := map[string]map[scopeKey]bool{}
	scopeSet := map[string]bool{}
	for _, e := range envs {
		keys[e.Env] = envKeys(conv.In(e.Vault, targets), app, e.Env, e.Items)
		for k := range keys[e.Env] {
			if k.scope != "" {
				scopeSet[k.scope] = true
			}
		}
	}
	if scope != "" {
		for env, ks := range keys {
			filtered := map[scopeKey]bool{}
			for k, v := range ks {
				if k.scope == scope {
					filtered[k] = v
				}
			}
			keys[env] = filtered
		}
	}
	row := func(key scopeKey) map[string]any {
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
		return map[string]any{"key": key.String(), "scope": key.scope, "path": key.path, "cells": cells}
	}
	baseKeys := sortedScopeKeys(keys[base])
	inBase := keys[base]
	otherSet := map[scopeKey]bool{}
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
	for _, k := range sortedScopeKeys(otherSet) {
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
