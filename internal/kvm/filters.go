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
	Kind  string `json:"kind"` // filter (a pattern), app, platform (a group) or other
	ID    string `json:"id"`
	Label string `json:"label"`
	App   string `json:"app,omitempty"`
	Env   string `json:"env,omitempty"`
	// Names are the secrets behind the button. The page counts and lists these, and has no rule of its own.
	Names []string `json:"names"`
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
	p := Preset{Kind: "filter", ID: f.Match, Label: f.Label, Match: f.Match, Named: f.Label != ""}
	if p.Label == "" { // the text without the * at its ends; one in the middle stays
		p.Label = strings.Trim(f.Match, "*")
	}
	re := regexp.MustCompile("(?i)" + f.Regex())
	p.Names = keep(names, re.MatchString)
	return p
}

// keep are the names that ok accepts.
func keep(names []string, ok func(string) bool) []string {
	return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return !ok(n) })
}

// Presets are the buttons for a vault: the user's own filters, then what kvm finds: apps and groups with the
// apps and environments view (conv), and the beginnings the other names share. Saved names and "hidden" apply to both.
// That view starts from its buttons, so a last one has the names that are behind none of them.
func Presets(conv *eso.Convention, saved []shared.Filter, names []string) []Preset {
	var found []Preset
	rest := names // what the apps and groups leave over
	if conv != nil {
		found = DiscoverPresets(*conv, names)
		rest = keep(names, func(n string) bool {
			_, group := conv.GroupOf(n)
			return !group && conv.Parse(n).Kind == eso.KindOther
		})
	}
	// An app of the settings whose names kvm cannot read yet: what starts with its name.
	if conv != nil {
		for _, app := range conv.KnownApps() {
			if slices.ContainsFunc(found, func(p Preset) bool { return p.App == app }) {
				continue
			}
			if p := patternPreset(shared.Filter{Match: app + "-*"}, rest); len(p.Names) > 0 {
				p.Label, p.Found = app, true
				found = append(found, p)
				rest = keep(rest, func(n string) bool { return !strings.HasPrefix(n, app+"-") })
			}
		}
	}
	for _, m := range FoundFilters(rest, len(names)) {
		p := patternPreset(shared.Filter{Match: m}, names)
		p.Label, p.Found = strings.TrimRight(m, "-*"), true
		found = append(found, p)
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
		if p := patternPreset(f, names); len(p.Names) > 0 {
			out = append(out, p)
		}
	}
	out = append(out, auto...)
	if conv != nil {
		covered := map[string]bool{}
		for _, p := range out {
			for _, n := range p.Names {
				covered[n] = true
			}
		}
		if left := keep(names, func(n string) bool { return !covered[n] }); len(left) > 0 {
			out = append(out, Preset{Kind: eso.KindOther, ID: "other", Label: "Not in a filter", Names: left, Found: true})
		}
	}
	return out
}

// DiscoverPresets derives the buttons of the apps and environments view from the names in a vault.
func DiscoverPresets(conv eso.Convention, names []string) []Preset {
	presets := []Preset{}
	for _, g := range conv.Groups {
		if in := keep(names, startsWith(g.Prefix)); len(in) > 0 {
			presets = append(presets, Preset{Kind: eso.KindGroup, ID: g.Prefix, Label: g.Label, Names: in, Match: g.Prefix + "--*", Found: true})
		}
	}
	apps := map[string]*Preset{}
	for _, n := range names {
		p := conv.Parse(n)
		if p.Kind != eso.KindApp {
			continue
		}
		id := *p.Prefix
		if apps[id] == nil {
			apps[id] = &Preset{Kind: p.Kind, ID: id, Label: id, App: p.App, Env: p.Env, Found: true}
			if start, ok := conv.Start(p.App, p.Env); ok {
				apps[id].Match = start + "*"
			}
		}
		apps[id].Names = append(apps[id].Names, n)
	}
	for _, id := range sortedKeys(apps) {
		if conv.DefaultLayout(apps[id].App) { // also the names that only start like the app's
			apps[id].Names = keep(names, startsWith(id))
		}
		presets = append(presets, *apps[id])
	}
	return presets
}

func startsWith(prefix string) func(string) bool {
	return func(name string) bool { return strings.HasPrefix(name, prefix+"--") }
}
