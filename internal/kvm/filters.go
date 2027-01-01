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
}

const maxFound = 8

// FoundFilters are the beginnings that several names of a vault share, e.g. mail-*. There are at most
// maxFound, in alphabetical order, and no name is under two of them.
func FoundFilters(names []string) []string {
	least := 2
	if len(names) >= 50 {
		least = 3
	}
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
			case len(inner) > 1 && 2*len(g.names) > len(names):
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
		if len(g.names) < len(names) {
			out = append(out, g.prefix+"*")
		}
	}
	sort.Strings(out)
	return out
}

func patternPreset(f shared.Filter, names []string) Preset {
	p := Preset{Kind: "filter", ID: f.Match, Label: f.Label, Regex: sp(f.Regex()), Match: f.Match}
	if p.Label == "" {
		p.Label = f.Match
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
// apps and environments view (conv), common beginnings without it. Saved names and "hidden" apply to both.
func Presets(conv *eso.Convention, saved []shared.Filter, names []string) []Preset {
	var found []Preset
	if conv != nil {
		found = DiscoverPresets(*conv, names)
	} else {
		for _, m := range FoundFilters(names) {
			p := patternPreset(shared.Filter{Match: m, Label: strings.TrimRight(m, "-*")}, names)
			p.Found = true
			found = append(found, p)
		}
	}
	out, rest := []Preset{}, []Preset{}
	byMatch := map[string]shared.Filter{}
	for _, f := range saved {
		byMatch[strings.ToLower(f.Match)] = f
	}
	taken := map[string]bool{}
	for _, p := range found {
		key := strings.ToLower(p.Match)
		if f, ok := byMatch[key]; ok && key != "" {
			taken[key] = true
			if f.Hidden {
				continue
			}
			if f.Label != "" {
				p.Label = f.Label
			}
		}
		rest = append(rest, p)
	}
	for _, f := range saved {
		if f.Hidden || taken[strings.ToLower(f.Match)] {
			continue
		}
		if p := patternPreset(f, names); p.Count > 0 {
			out = append(out, p)
		}
	}
	return append(out, rest...)
}

// DiscoverPresets derives the buttons of the apps and environments view from the names in a vault.
func DiscoverPresets(conv eso.Convention, names []string) []Preset {
	groups, apps, other := map[string]int{}, map[string]*Preset{}, 0
	for _, n := range names {
		if g, ok := conv.GroupOf(n); ok {
			groups[g.Prefix]++
		} else if p := conv.Parse(n); p.Kind == eso.KindApp {
			id := *p.Prefix
			if apps[id] == nil {
				apps[id] = &Preset{Kind: p.Kind, ID: id, Label: id, App: p.App, Env: p.Env, Found: true}
				if conv.DefaultLayout() { // also lists names that only start like the app's
					apps[id].Regex, apps[id].Match = startsWith(id), id+"--*"
				}
			}
			apps[id].Count++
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
