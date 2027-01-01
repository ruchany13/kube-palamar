package kvm

import (
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// Preset is a filter button above the list.
type Preset struct {
	Kind  string  `json:"kind"` // filter (a pattern), app, platform (a group) or other
	ID    string  `json:"id"`
	Label string  `json:"label"`
	App   string  `json:"app,omitempty"`
	Env   string  `json:"env,omitempty"`
	Regex *string `json:"regex"` // nil: the page compares kind, app and env
	Count int     `json:"count"`
	// Match is the pattern a name or "hidden" is saved under; empty when the button cannot be changed.
	Match string `json:"match,omitempty"`
	// Found: kvm found it in the names. The others the user made.
	Found bool `json:"found,omitempty"`
	// Named: the label is the user's.
	Named bool `json:"named,omitempty"`
}

// A beginning gets a button when at least leastFound secrets and one in leastShare of the vault have it, and there
// are at most maxFound buttons.
const (
	maxFound   = 8
	leastFound = 5
	leastShare = 20
)

// FoundFilters are the beginnings that several names share, e.g. mail-*; names are all or a part of the total
// names of a vault. There are few of them, in alphabetical order, and no name is under two of them.
func FoundFilters(names []string, total int) []string {
	least := max(leastFound, (total+leastShare-1)/leastShare)
	type group struct {
		prefix string
		names  []string
	}
	// next is name's beginning up to and with the dashes after the next part behind from; "" when there are none.
	next := func(name string, from int) string {
		i := strings.IndexByte(name[from:], '-')
		if i <= 0 {
			return ""
		}
		end := from + i
		for end < len(name) && name[end] == '-' {
			end++
		}
		if end == len(name) {
			return ""
		}
		return name[:end]
	}
	var split func(names []string, from int) []group
	split = func(in []string, from int) []group {
		by := map[string][]string{}
		for _, n := range in {
			if p := next(n, from); p != "" {
				by[strings.ToLower(p)] = append(by[strings.ToLower(p)], n)
			}
		}
		var out []group
		for _, key := range sortedKeys(by) {
			g := group{next(by[key][0], from), by[key]}
			if len(g.names) < least {
				continue
			}
			inner := split(g.names, len(g.prefix))
			switch {
			case len(inner) == 1 && len(inner[0].names) == len(g.names):
				out = append(out, inner[0]) // all of them go on the same way: name the longer beginning
			case len(inner) > 1 && (len(g.names) == total || 2*len(g.names) > total && len(inner) <= maxFound):
				out = append(out, inner...) // most of the vault in one button says little
			default:
				out = append(out, g)
			}
		}
		return out
	}
	groups := split(slices.Sorted(slices.Values(names)), 0)
	sort.SliceStable(groups, func(i, j int) bool { return len(groups[i].names) > len(groups[j].names) })
	out := []string{}
	for _, g := range groups[:min(len(groups), maxFound)] {
		if len(g.names) < total {
			out = append(out, g.prefix+"*")
		}
	}
	sort.Strings(out)
	return out
}

func patternPreset(f shared.Filter, names []string) Preset {
	p := Preset{Kind: "filter", ID: f.Match, Label: f.Label, Regex: sp(f.Regex()), Match: f.Match, Named: f.Label != ""}
	if p.Label == "" { // the text without the * at its ends; one in the middle stays
		p.Label = strings.Trim(f.Match, "*")
	}
	re := regexp.MustCompile("(?i)" + f.Regex())
	for _, n := range names {
		if re.MatchString(n) {
			p.Count++
		}
	}
	return p
}

// Presets are the buttons for a vault: the user's own filters, then what kvm finds: apps and groups with the
// apps and environments view (conv), and the beginnings the other names share. Saved names and "hidden" apply to both.
func Presets(conv *eso.Convention, saved []shared.Filter, names []string) []Preset {
	var found []Preset
	rest := names // what the apps and groups leave over
	if conv != nil {
		found = DiscoverPresets(*conv, names)
		rest = slices.DeleteFunc(slices.Clone(names), func(n string) bool {
			_, group := conv.GroupOf(n)
			return group || conv.Parse(n).Kind != eso.KindOther
		})
	}
	var beginnings []Preset
	// An app of the settings whose names kvm cannot read yet: what starts with its name.
	if conv != nil {
		for _, app := range conv.KnownApps() {
			if slices.ContainsFunc(found, func(p Preset) bool { return p.App == app }) {
				continue
			}
			if p := patternPreset(shared.Filter{Match: app + "-*"}, rest); p.Count > 0 {
				p.Label, p.Found = app, true
				beginnings = append(beginnings, p)
				rest = slices.DeleteFunc(rest, func(n string) bool { return strings.HasPrefix(n, app+"-") })
			}
		}
	}
	for _, m := range FoundFilters(rest, len(names)) {
		p := patternPreset(shared.Filter{Match: m}, names)
		p.Label, p.Found = strings.TrimRight(m, "-*"), true
		beginnings = append(beginnings, p)
	}
	if i := len(found) - 1; i >= 0 && found[i].Kind == eso.KindOther {
		found = append(found[:i:i], append(beginnings, found[i])...) // the other names stay last
	} else {
		found = append(found, beginnings...)
	}
	out, auto := []Preset{}, []Preset{}
	byMatch := map[string]shared.Filter{}
	for _, f := range saved {
		byMatch[f.Key()] = f
	}
	taken := map[string]bool{}
	for _, p := range found {
		key := shared.Filter{Match: p.Match}.Key()
		if f, ok := byMatch[key]; ok && p.Match != "" {
			taken[key] = true
			if f.Hidden {
				continue
			}
			if f.Label != "" {
				p.Label, p.Named = f.Label, true
			}
		}
		auto = append(auto, p)
	}
	for _, f := range saved {
		if f.Hidden || taken[f.Key()] {
			continue
		}
		if p := patternPreset(f, names); p.Count > 0 {
			out = append(out, p)
		}
	}
	return append(out, auto...)
}

// DiscoverPresets derives the buttons of the apps and environments view from the names in a vault.
func DiscoverPresets(conv eso.Convention, names []string) []Preset {
	groups, apps, other := map[string]int{}, map[string]*Preset{}, 0
	for _, n := range names {
		if p := conv.Parse(n); p.Kind == eso.KindApp {
			id := *p.Prefix
			if apps[id] == nil {
				apps[id] = &Preset{Kind: p.Kind, ID: id, Label: id, App: p.App, Env: p.Env, Found: true}
				if start, ok := conv.Start(p.App, p.Env); ok {
					apps[id].Match = start + "*"
				}
				if conv.DefaultLayout(p.App) { // also lists names that only start like the app's
					apps[id].Regex = startsWith(id)
				}
			}
			apps[id].Count++
		} else if g, ok := conv.GroupOf(n); ok {
			groups[g.Prefix]++
		} else {
			other++
		}
	}
	presets := []Preset{}
	for _, g := range conv.Groups {
		if groups[g.Prefix] > 0 {
			presets = append(presets, Preset{Kind: eso.KindGroup, ID: g.Prefix, Label: g.Label, Regex: startsWith(g.Prefix), Count: groups[g.Prefix], Match: g.Prefix + "--*", Found: true})
		}
	}
	for _, id := range sortedKeys(apps) {
		presets = append(presets, *apps[id])
	}
	if other > 0 {
		presets = append(presets, Preset{Kind: eso.KindOther, ID: "other", Label: "Other names", Count: other, Found: true})
	}
	return presets
}

func startsWith(prefix string) *string { return sp("^" + regexp.QuoteMeta(prefix) + "--") }
