package eso

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// DefaultTemplate is the layout of an app's secret names without a `naming:` section.
const DefaultTemplate = "{app}-{env}--{scope}--{key}"

// The parts of an app's secret name. app and key are always in it; env and scope may be missing.
var fields = []string{"app", "env", "scope", "key"}

const (
	maxPart  = 40
	maxRegex = 500
	word     = `[a-z0-9]+`
	words    = `[a-z0-9]+(?:-[a-z0-9]+)*`
)

// parts are the values that make up an app's secret name.
type parts struct{ app, env, scope, key string }

func (p parts) get(field string) string {
	return map[string]string{"app": p.app, "env": p.env, "scope": p.scope, "key": p.key}[field]
}

// layout is a compiled template, and the regex that reads names instead of it when one is given.
type layout struct {
	template string
	app      string // the only app it reads; "": any
	pieces   []piece
	derived  *regexp.Regexp            // reads what the template builds
	read     *regexp.Regexp            // reads names: derived, or the regex of the settings
	part     map[string]*regexp.Regexp // what an app, env and scope may be called
}

// piece is a field of a template, or the text before, between and after them.
type piece struct{ field, text string }

func (l *layout) build(p parts) string {
	var b strings.Builder
	for _, x := range l.pieces {
		b.WriteString(x.text)
		if x.field != "" {
			b.WriteString(p.get(x.field))
		}
	}
	return b.String()
}

func match(re *regexp.Regexp, name string) (parts, bool) {
	m := re.FindStringSubmatch(name)
	if m == nil {
		return parts{}, false
	}
	var v [4]string
	for i, f := range fields {
		if at := re.SubexpIndex(f); at >= 0 {
			if v[i] = m[at]; v[i] == "" {
				return parts{}, false
			}
		}
	}
	return parts{v[0], v[1], v[2], v[3]}, true
}

// has reports whether the names say field.
func (l *layout) has(field string) bool {
	return slices.ContainsFunc(l.pieces, func(x piece) bool { return x.field == field })
}

// loose: single dashes only. Then any name with enough dashes would read as an app's.
func (l *layout) loose() bool { return l.read == l.derived && !strings.Contains(l.template, "--") }

// label names an app's environment the way the template writes it (shop-test), or app/env when they are apart.
func (l *layout) label(app, env string) string {
	if !l.has("env") {
		return app
	}
	for i, x := range l.pieces {
		if x.field != "app" && x.field != "env" {
			continue
		}
		// pieces alternate: field, text, field…
		if i+2 < len(l.pieces) && (l.pieces[i+2].field == "app" || l.pieces[i+2].field == "env") {
			p := parts{app: app, env: env}
			return p.get(x.field) + l.pieces[i+1].text + p.get(l.pieces[i+2].field)
		}
		break
	}
	return app + "/" + env
}

// start is what the names of an app's environment begin with, when nothing else comes first.
func (l *layout) start(app, env string) (string, bool) {
	out, left := "", 1
	if l.has("env") {
		left = 2
	}
	for _, x := range l.pieces {
		switch {
		case x.field == "":
			out += x.text
			if left == 0 {
				return out, true
			}
		case x.field == "app" || x.field == "env":
			out += parts{app: app, env: env}.get(x.field)
			left--
		default:
			return "", false
		}
	}
	return "", false
}

// head is how many fields stand before the first `--` of the template.
func (l *layout) head() int {
	n := 0
	for _, x := range l.pieces {
		if strings.Contains(x.text, "--") {
			break
		}
		if x.field != "" {
			n++
		}
	}
	return n
}

var (
	braceRE   = regexp.MustCompile(`\{[^{}]*\}`)
	literalRE = regexp.MustCompile(`^[0-9A-Za-z-]*$`)
	anyPartRE = regexp.MustCompile(`^[A-Za-z0-9]+(?:-[A-Za-z0-9]+)*$`)

	layoutMu sync.Mutex
	layouts  = map[[3]string]*layout{}
)

// compileLayout checks a template and a regex ("" reads what the template builds). With an app the layout reads
// the names of that app only.
func compileLayout(template, regex, app string) (*layout, error) {
	id := [3]string{template, regex, app}
	layoutMu.Lock()
	defer layoutMu.Unlock()
	if l := layouts[id]; l != nil {
		return l, nil
	}
	l, err := newLayout(template, regex, app)
	if err != nil {
		return nil, err
	}
	if len(layouts) > 64 { // the Settings page tries a template with every key typed
		clear(layouts)
	}
	layouts[id] = l
	return l, nil
}

func newLayout(template, regex, app string) (*layout, error) {
	l := &layout{template: template, app: app}
	if err := l.split(); err != nil {
		return nil, err
	}
	// A part may hold single dashes only where nothing but `--` or an end of the name stands next to it.
	pattern := map[string]string{}
	for i, x := range l.pieces {
		if x.field == "app" || x.field == "env" {
			before, after := i == 0 || strings.HasSuffix(l.pieces[i-1].text, "--"), i+1 == len(l.pieces) || strings.HasPrefix(l.pieces[i+1].text, "--")
			pattern[x.field] = word
			if before && after {
				pattern[x.field] = words
			}
		}
	}
	if app != "" {
		pattern["app"] = regexp.QuoteMeta(app)
	}
	// A scope often has dashes (billing-api), so it may have them wherever they can be read back.
	for _, pattern["scope"] = range []string{words, word} {
		if l.derive(pattern); l.reversible(pattern) {
			break
		}
		l.derived = nil
	}
	if l.derived == nil {
		return nil, fmt.Errorf("naming: template %q is ambiguous: a name built from it cannot be split into the same parts again. Separate them with `--`.", template)
	}
	l.read = l.derived
	if regex == "" {
		return l, nil
	}
	if len(regex) > maxRegex || strings.ContainsAny(regex, "\n\r") {
		return nil, fmt.Errorf("naming: regex must be one line of at most 500 characters.")
	}
	if _, err := regexp.Compile(regex); err != nil {
		return nil, fmt.Errorf("naming: regex: %v", err)
	}
	re, err := regexp.Compile(`^(?:` + regex + `)$`)
	if err != nil {
		return nil, fmt.Errorf("naming: regex: %v", err)
	}
	for _, f := range fields {
		if (re.SubexpIndex(f) >= 0) != l.has(f) {
			return nil, fmt.Errorf("naming: the regex needs a group (?P<name>…) for each part of the template and no other; look at %s.", f)
		}
	}
	l.read = re
	// The regex decides what a part may be; every name is read back before it is used.
	l.part = map[string]*regexp.Regexp{"app": anyPartRE, "env": anyPartRE, "scope": anyPartRE}
	return l, nil
}

// split cuts the template into pieces: text and fields in turn.
func (l *layout) split() error {
	t, at := l.template, 0
	seen := map[string]bool{}
	for _, m := range braceRE.FindAllStringIndex(t, -1) {
		field := t[m[0]+1 : m[1]-1]
		if !slices.Contains(fields, field) {
			return fmt.Errorf("naming: template: %s is not a placeholder here; use {app}, {env}, {scope} and {key}.", t[m[0]:m[1]])
		}
		if seen[field] {
			return fmt.Errorf("naming: template has %s twice.", t[m[0]:m[1]])
		}
		text := t[at:m[0]]
		if len(seen) > 0 && (!strings.HasPrefix(text, "-") || !strings.HasSuffix(text, "-")) || text != "" && !strings.HasSuffix(text, "-") {
			return fmt.Errorf("naming: template: %s must be separated from what stands before it by a dash.", t[m[0]:m[1]])
		}
		if text != "" {
			l.pieces = append(l.pieces, piece{text: text})
		}
		l.pieces = append(l.pieces, piece{field: field})
		seen[field], at = true, m[1]
	}
	for _, f := range fields {
		if !seen[f] && (f == "app" || f == "key") {
			return fmt.Errorf("naming: template has no {%s}; it needs {app} and {key}.", f)
		}
	}
	if tail := t[at:]; tail != "" {
		if !strings.HasPrefix(tail, "-") {
			return fmt.Errorf("naming: template: the text after the last placeholder must start with a dash.")
		}
		l.pieces = append(l.pieces, piece{text: tail})
	}
	for _, x := range l.pieces {
		if !literalRE.MatchString(x.text) {
			return fmt.Errorf("naming: template %q: a Key Vault name holds letters, digits and '-' only.", t)
		}
	}
	return nil
}

func (l *layout) derive(pattern map[string]string) {
	var b strings.Builder
	l.part = map[string]*regexp.Regexp{}
	for i, x := range l.pieces {
		b.WriteString(regexp.QuoteMeta(x.text))
		switch {
		case x.field == "":
		case x.field != "key":
			b.WriteString(`(?P<` + x.field + `>` + pattern[x.field] + `)`)
			l.part[x.field] = regexp.MustCompile(`^` + pattern[x.field] + `$`)
		case i+1 == len(l.pieces) && (i == 0 || strings.HasSuffix(l.pieces[i-1].text, "--")):
			b.WriteString(`(?P<key>.+)`)
		default:
			b.WriteString(`(?P<key>[0-9A-Za-z](?:.*[0-9A-Za-z])?)`)
		}
	}
	l.derived = regexp.MustCompile(`^` + b.String() + `$`)
}

// reversible builds names from parts that are easily mistaken for each other and reads them back.
func (l *layout) reversible(pattern map[string]string) bool {
	values := func(field string, dashed ...string) []string {
		if !l.has(field) {
			return []string{""}
		}
		if field == "app" && l.app != "" {
			return []string{l.app}
		}
		v := []string{"a", "shop", "b2"}
		if pattern[field] == words {
			v = append(v, dashed...)
		}
		return v
	}
	for _, app := range values("app", "a-b", "my-shop") {
		for _, env := range values("env", "a-b", "pre-prod") {
			for _, scope := range values("scope", "a-b", "billing-api-v2") {
				for _, key := range []string{"Key", "a", "a-b", "A--B", "a--b--c", "a-b--c-d--e", "shop-a--b2--a"} {
					p := parts{app, env, scope, key}
					if got, ok := match(l.derived, l.build(p)); !ok || got != p {
						return false
					}
				}
			}
		}
	}
	return true
}
