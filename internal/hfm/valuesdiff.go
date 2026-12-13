package hfm

// Compare a chart's default values between two versions against the Helmfile's own overrides.
//
// Paths are key lists. Lists are compared as whole values (index paths would be noise), and only non-empty
// maps are walked, so an empty map (`podAnnotations: {}`) is a leaf: keys added under it by the user are
// free-form, not unknown.

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

type path []string

func (p path) key() string { return strings.Join(p, "\x1f") }

func (p path) hasPrefix(q path) bool {
	if len(q) > len(p) {
		return false
	}
	for i := range q {
		if p[i] != q[i] {
			return false
		}
	}
	return true
}

func (p path) equal(q path) bool { return len(p) == len(q) && p.hasPrefix(q) }

func (p path) less(q path) bool {
	for i := 0; i < len(p) && i < len(q); i++ {
		if p[i] != q[i] {
			return p[i] < q[i]
		}
	}
	return len(p) < len(q)
}

var plainKeyRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

const maxRenameHints = 3

// PathText renders a path: a.b["x.y"].
func PathText(p path) string {
	var b strings.Builder
	for _, k := range p {
		if plainKeyRE.MatchString(k) {
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			b.WriteString(k)
		} else {
			fmt.Fprintf(&b, `["%s"]`, k)
		}
	}
	return b.String()
}

type missingT struct{}

var missing = missingT{}

type flat struct {
	order  []path
	values map[string]any
}

func (f *flat) has(p path) bool { _, ok := f.values[p.key()]; return ok }
func (f *flat) get(p path) any  { return f.values[p.key()] }

func flatten(data any) *flat {
	f := &flat{values: map[string]any{}}
	var walk func(v any, prefix path)
	walk = func(v any, prefix path) {
		if m, ok := v.(map[string]any); ok && len(m) > 0 {
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(m[k], append(append(path{}, prefix...), k))
			}
			return
		}
		if len(prefix) > 0 {
			f.order = append(f.order, prefix)
			f.values[prefix.key()] = v
		}
	}
	walk(data, nil)
	return f
}

func lookup(data any, p path) any {
	for _, k := range p {
		m, ok := data.(map[string]any)
		if !ok {
			return missing
		}
		v, ok := m[k]
		if !ok {
			return missing
		}
		data = v
	}
	return data
}

func isMissing(v any) bool { return v == missing }

// nearestAncestor is the longest proper prefix of p that exists in data, with its value.
func nearestAncestor(data any, p path) (path, any) {
	for n := len(p) - 1; n >= 0; n-- {
		if v := lookup(data, p[:n]); !isMissing(v) {
			return p[:n], v
		}
	}
	return path{}, data
}

func isEmptyMap(v any) bool  { m, ok := v.(map[string]any); return ok && len(m) == 0 }
func isEmptyList(v any) bool { l, ok := v.([]any); return ok && len(l) == 0 }
func isFreeForm(v any) bool  { return v == nil || isEmptyMap(v) }

// equal compares YAML values; numbers compare by value (1 == 1.0).
func equal(a, b any) bool {
	if fa, ok := number(a); ok {
		fb, ok := number(b)
		return ok && fa == fb
	}
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !equal(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equal(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

// covers: whether a user leaf decides the effective value at defaultPath. Helm deep-merges maps, so a
// user {} replaces nothing; any other value set at the same path or an ancestor replaces the default.
func covers(userPath path, userValue any, defaultPath path) bool {
	if isEmptyMap(userValue) {
		return false
	}
	return defaultPath.hasPrefix(userPath)
}

type grouped struct {
	order  []path
	counts map[string]int
}

// group collapses paths whose whole subtree is missing from other to that subtree's root.
func group(paths []path, other any) grouped {
	g := grouped{counts: map[string]int{}}
	for _, p := range paths {
		root := p
		for n := 1; n <= len(p); n++ {
			if isMissing(lookup(other, p[:n])) {
				root = p[:n]
				break
			}
		}
		if _, ok := g.counts[root.key()]; !ok {
			g.order = append(g.order, root)
		}
		g.counts[root.key()]++
	}
	return g
}

// renameHints are added parameters that may replace a removed one: same key, same parent or same default.
func renameHints(p path, oldValue any, added []path, newValues any) []string {
	score := func(q path) int {
		s := 0
		if q[len(q)-1] == p[len(p)-1] {
			s += 4
		}
		if len(p) > 1 && q[:len(q)-1].equal(p[:len(p)-1]) {
			s += 2
		}
		if oldValue != nil && !isEmptyMap(oldValue) && !isEmptyList(oldValue) && equal(lookup(newValues, q), oldValue) {
			s++
		}
		return s
	}
	type ranked struct {
		p path
		s int
	}
	var rs []ranked
	for _, q := range added {
		if s := score(q); s > 0 {
			rs = append(rs, ranked{q, s})
		}
	}
	sort.SliceStable(rs, func(i, j int) bool {
		if rs[i].s != rs[j].s {
			return rs[i].s > rs[j].s
		}
		return rs[i].p.less(rs[j].p)
	})
	out := []string{}
	for i := 0; i < len(rs) && i < maxRenameHints; i++ {
		out = append(out, PathText(rs[i].p))
	}
	return out
}

// Source is one values file of the release.
type Source struct {
	File   string
	Envs   []string
	Values map[string]any
}

type override struct {
	File  string   `json:"file"`
	Envs  []string `json:"envs"`
	Value any      `json:"value"`
}

func groupedOverrides(g grouped, sources []Source) []map[string]any {
	out := []map[string]any{}
	for _, root := range g.order {
		sets := []override{}
		for _, src := range sources {
			if v := lookup(src.Values, root); !isMissing(v) {
				sets = append(sets, override{src.File, src.Envs, v})
			}
		}
		out = append(out, map[string]any{"path": PathText(root), "leaves": g.counts[root.key()], "overrides": sets})
	}
	sortByPath(out)
	return out
}

func sortByPath(items []map[string]any) {
	sort.SliceStable(items, func(i, j int) bool { return items[i]["path"].(string) < items[j]["path"].(string) })
}

func jsonValue(v any) any {
	if isMissing(v) {
		return nil
	}
	return v
}

// Classify sorts every difference between old and new chart defaults by how it affects the release values.
func Classify(oldV, newV any, sources []Source, subcharts []string) map[string]any {
	if _, ok := oldV.(map[string]any); !ok {
		oldV = map[string]any{}
	}
	if _, ok := newV.(map[string]any); !ok {
		newV = map[string]any{}
	}
	// `global` is shared with subcharts, so keys under it are not expected in the parent defaults.
	sub := map[string]bool{"global": true}
	for _, s := range subcharts {
		sub[s] = true
	}
	oldFlat, newFlat := flatten(oldV), flatten(newV)

	overrides := map[string][]override{}
	var overridePaths []path
	for _, src := range sources {
		f := flatten(src.Values)
		for _, p := range f.order {
			if _, ok := overrides[p.key()]; !ok {
				overridePaths = append(overridePaths, p)
			}
			overrides[p.key()] = append(overrides[p.key()], override{src.File, src.Envs, f.get(p)})
		}
	}

	// Leaves that became maps (or maps that became leaves) are reported once, as a changed default at that
	// path, not again as added/removed keys below it.
	toMap, toLeaf := map[string]path{}, map[string]path{}
	for _, p := range oldFlat.order {
		if !newFlat.has(p) && !isMissing(lookup(newV, p)) {
			toMap[p.key()] = p
		}
	}
	for _, p := range newFlat.order {
		if !oldFlat.has(p) && !isMissing(lookup(oldV, p)) {
			toLeaf[p.key()] = p
		}
	}
	under := func(p path, roots map[string]path) bool {
		for n := 1; n < len(p); n++ {
			if _, ok := roots[p[:n].key()]; ok {
				return true
			}
		}
		return false
	}

	var addedLeaves []path
	for _, p := range newFlat.order {
		if !oldFlat.has(p) && isMissing(lookup(oldV, p)) && !under(p, toMap) {
			addedLeaves = append(addedLeaves, p)
		}
	}
	removedOverrides, overrideChanged := []map[string]any{}, []map[string]any{}
	unknown := grouped{counts: map[string]int{}}
	subchartKeys := grouped{counts: map[string]int{}}
	add := func(g *grouped, p path) {
		if _, ok := g.counts[p.key()]; !ok {
			g.order = append(g.order, p)
		}
		g.counts[p.key()]++
	}
	redundant := func(sets []override, v any) bool {
		for _, s := range sets {
			if !equal(s.Value, v) {
				return false
			}
		}
		return true
	}
	for _, p := range overridePaths {
		sets := overrides[p.key()]
		oldVal, newVal := lookup(oldV, p), lookup(newV, p)
		item := func(extra map[string]any) map[string]any {
			m := map[string]any{"path": PathText(p), "overrides": sets}
			for k, v := range extra {
				m[k] = v
			}
			return m
		}
		switch {
		case sub[p[0]] && isMissing(newVal):
			add(&subchartKeys, p[:1])
		case isMissing(newVal) && !isMissing(oldVal):
			removedOverrides = append(removedOverrides, item(map[string]any{"old": oldVal, "hints": renameHints(p, oldVal, addedLeaves, newV)}))
		case isMissing(newVal):
			ancPath, ancOld := nearestAncestor(oldV, p)
			if len(ancPath) > 0 && isMissing(lookup(newV, ancPath)) {
				// Set under a free-form map (e.g. podAnnotations: {}) that the new version dropped.
				removedOverrides = append(removedOverrides, item(map[string]any{"old": ancOld, "removed_parent": PathText(ancPath),
					"hints": renameHints(ancPath, nil, addedLeaves, newV)}))
			} else if _, ancNew := nearestAncestor(newV, p); !(isFreeForm(ancNew) || isFreeForm(ancOld)) {
				for n := 1; n <= len(p); n++ {
					if isMissing(lookup(oldV, p[:n])) && isMissing(lookup(newV, p[:n])) {
						add(&unknown, p[:n])
						break
					}
				}
			}
		case isMissing(oldVal):
			// Ignored (or free-form) before; a real chart parameter now.
			overrideChanged = append(overrideChanged, item(map[string]any{"old": nil, "old_missing": true, "new": newVal, "redundant": redundant(sets, newVal)}))
		case !equal(oldVal, newVal):
			overrideChanged = append(overrideChanged, item(map[string]any{"old": oldVal, "old_missing": false, "new": newVal, "redundant": redundant(sets, newVal)}))
		}
	}

	overridden := func(p path) bool {
		for _, up := range overridePaths {
			for _, s := range overrides[up.key()] {
				if covers(up, s.Value, p) {
					return true
				}
			}
		}
		return false
	}

	changedDefaults := []map[string]any{}
	for _, p := range oldFlat.order {
		if newFlat.has(p) && !equal(oldFlat.get(p), newFlat.get(p)) && !overridden(p) {
			changedDefaults = append(changedDefaults, map[string]any{"path": PathText(p), "old": oldFlat.get(p), "new": newFlat.get(p)})
		}
	}
	reshaped := []path{}
	for _, p := range toMap {
		reshaped = append(reshaped, p)
	}
	for k, p := range toLeaf {
		if _, ok := toMap[k]; !ok {
			reshaped = append(reshaped, p)
		}
	}
	for _, p := range reshaped {
		if _, isOverride := overrides[p.key()]; !overridden(p) && !isOverride {
			changedDefaults = append(changedDefaults, map[string]any{"path": PathText(p), "old": jsonValue(lookup(oldV, p)), "new": jsonValue(lookup(newV, p))})
		}
	}

	userParents := map[string]bool{}
	for _, up := range overridePaths {
		for n := 1; n < len(up); n++ {
			userParents[up[:n].key()] = true
		}
	}
	added := []map[string]any{}
	ga := group(addedLeaves, oldV)
	for _, root := range ga.order {
		added = append(added, map[string]any{"path": PathText(root), "new": jsonValue(lookup(newV, root)),
			"leaves": ga.counts[root.key()], "under_override": len(root) > 1 && userParents[root[:len(root)-1].key()]})
	}
	sort.SliceStable(added, func(i, j int) bool {
		ui, uj := added[i]["under_override"].(bool), added[j]["under_override"].(bool)
		if ui != uj {
			return ui
		}
		return added[i]["path"].(string) < added[j]["path"].(string)
	})

	var removedLeaves []path
	for _, p := range oldFlat.order {
		if !isMissing(lookup(newV, p)) || under(p, toLeaf) {
			continue
		}
		if _, ok := overrides[p.key()]; ok {
			continue
		}
		covered := false
		for _, up := range overridePaths {
			if up.hasPrefix(p) {
				covered = true
				break
			}
		}
		if !covered {
			removedLeaves = append(removedLeaves, p)
		}
	}
	removed := []map[string]any{}
	gr := group(removedLeaves, newV)
	for _, root := range gr.order {
		removed = append(removed, map[string]any{"path": PathText(root), "old": jsonValue(lookup(oldV, root)), "leaves": gr.counts[root.key()]})
	}

	sortByPath(removedOverrides)
	sortByPath(overrideChanged)
	sortByPath(changedDefaults)
	sortByPath(removed)
	return map[string]any{
		"removed_overrides":  removedOverrides,
		"override_changed":   overrideChanged,
		"changed_defaults":   changedDefaults,
		"added":              added,
		"removed":            removed,
		"unknown_overrides":  groupedOverrides(unknown, sources),
		"subchart_overrides": groupedOverrides(subchartKeys, sources),
	}
}
