package web_test

import (
	"fmt"
	"io/fs"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/ruchany13/kube-palamar/web"
)

// The rules of DESIGN.md that a machine can check: the tools take their colors, text sizes, corners and distances from
// kit/base.css, leave its parts alone, and text on a colored surface can be read.

// The exceptions. Keep this list short, and say why.
var (
	// From this line on bgm's style.css is the PDF export: paper is white, its text small, and @page knows no variables.
	paper = map[string]string{"bgm/style.css": "\n@page"}
	// How far a row is indented below its parent says something; it is no distance between parts.
	indent = regexp.MustCompile(`padding-left: [^;}]*`)
)

const minContrast = 4.5 // WCAG AA for normal text

var textPairs = [][2]string{ // text, surface
	{"text", "bg"}, {"text", "panel"}, {"text", "panel2"}, {"text", "accent-soft"}, {"bg", "text"}, {"bg", "warn"},
	{"muted", "bg"}, {"muted", "panel"}, {"muted", "panel2"}, {"muted", "accent-soft"},
	{"on-fill", "accent-fill"}, {"on-fill", "danger-fill"},
	{"accent", "bg"}, {"accent", "panel"}, {"danger", "bg"}, {"danger", "panel"}, {"danger", "accent-soft"}, {"warn", "bg"}, {"warn", "panel"},
	{"accent-text", "panel"}, {"warn-text", "warn-soft"}, {"danger-text", "danger-soft"}, {"danger-text", "panel"}, {"ok-text", "panel"},
	{"test-text", "panel"}, {"test-text", "panel2"}, {"kind-1", "panel"}, {"kind-2", "panel"}, {"kind-3", "panel"},
}

var (
	comment  = regexp.MustCompile(`(?s)/\*.*?\*/`)
	variable = regexp.MustCompile(`(--[\w-]+):\s*([^;]+);`)
	use      = regexp.MustCompile(`var\((--[\w-]+)`)
	color    = regexp.MustCompile(`(?i)#[0-9a-f]{3,8}\b|\b(rgb|hsl|oklch|lab)a?\(|[:\s](white|black|red|green|blue|gr[ae]y|orange|yellow|purple)\b[^-:]`)
	size     = regexp.MustCompile(`\bfont(-size)?:[^;}]*\d(px|pt|em|rem|%)`)
	corner   = regexp.MustCompile(`border(-\w+)*-radius:[^;}]*[1-9]\d*(px|%)`)
	distance = regexp.MustCompile(`\b(margin|padding|gap)(-\w+)?:[^;}]*[^\w.](4|5|6|7|8|9|1\d|2[0-4])px`)
	part     = regexp.MustCompile(`(?m)(^|[,}]\s*)\.(btn|chip|tab|tabs|seg|badge|unprotected|note|toast|field|box)\s*[,{]`)
	jsColor  = regexp.MustCompile("(?i)[\"'`: ]#([0-9a-f]{3}|[0-9a-f]{6}|[0-9a-f]{8})[\"'`; ]|\\b(rgb|hsl)a?\\(|fontSize|font-size")
)

func read(t *testing.T, name string) string {
	t.Helper()
	dir, file, _ := strings.Cut(name, "/")
	b, err := fs.ReadFile(web.Sub(dir), file)
	if err != nil {
		t.Fatal(err)
	}
	// The same number of lines, so that a message can name one.
	return comment.ReplaceAllStringFunc(string(b), func(c string) string { return strings.Repeat("\n", strings.Count(c, "\n")) })
}

func values(t *testing.T) (all map[string]string, parts string) {
	t.Helper()
	css := read(t, "kit/base.css")
	root, parts, ok := strings.Cut(css, "\n}\n")
	if !ok || !strings.Contains(root, ":root {") {
		t.Fatal("kit/base.css does not start with :root { … }")
	}
	all = map[string]string{}
	for _, m := range variable.FindAllStringSubmatch(root, -1) {
		all[m[1]] = m[2]
	}
	return all, parts
}

func TestStylesUseTheSharedValues(t *testing.T) {
	vars, parts := values(t)
	check := func(name, css string, own bool) {
		for i, line := range strings.Split(css, "\n") {
			fail := func(found, why string) {
				if found != "" {
					t.Errorf("%s:%d: %q: %s (see DESIGN.md)", name, i+1, strings.TrimSpace(found), why)
				}
			}
			for _, m := range use.FindAllStringSubmatch(line, -1) {
				if vars[m[1]] == "" && m[1] != "--c" { // --c is the color of a badge
					fail(m[1], "kit/base.css has no such value")
				}
			}
			fail(color.FindString(line), "a color of its own")
			fail(size.FindString(line), "a text size of its own; use --fs-…")
			fail(corner.FindString(line), "a corner of its own; use --r…")
			if own {
				fail(distance.FindString(indent.ReplaceAllString(line, "")), "a distance of its own; use --s1 to --s6")
				fail(part.FindString(line), "a shared part is changed here; change it in kit/base.css or add a class")
			}
		}
	}
	check("kit/base.css, after :root", parts, false)
	for _, name := range []string{"palamar/bar.css", "palamar/style.css", "hfm/style.css", "kvm/style.css", "pgp/style.css", "bgm/style.css"} {
		css := read(t, name)
		if from := paper[name]; from != "" {
			css = css[:strings.Index(css, from)]
		}
		check(name, css, true)
	}
}

func TestScriptsHaveNoColors(t *testing.T) {
	for _, dir := range append([]string{"kit"}, tools...) {
		files, err := fs.Glob(web.Sub(dir), "*.js")
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			for i, line := range strings.Split(read(t, dir+"/"+f), "\n") {
				if m := jsColor.FindString(line); m != "" {
					t.Errorf("%s/%s:%d: %q: set a class instead (see DESIGN.md)", dir, f, i+1, m)
				}
			}
		}
	}
}

// Symbols that a system may draw as colored emoji, or not at all. The arrows, ✓ and ✗ of a sentence are fine.
var symbol = regexp.MustCompile(`[⚙⚠⏳⤓⎈☆★✎✏✔✕✖❌↻⇄←\x{FE0F}\x{1F000}-\x{1FAFF}]|"\+ [\p{L} ]+"\)|>\+ `)

func TestIconsComeFromTheKit(t *testing.T) {
	ui := read(t, "kit/ui.js")
	_, list, _ := strings.Cut(ui, "const ICONS = {")
	list, _, _ = strings.Cut(list, "};")
	all := strings.Replace(ui, list, "", 1)
	for _, tool := range tools {
		for _, name := range []string{"index.html", "app.js", "tr.js"} {
			page := read(t, tool+"/"+name)
			all += page
			for i, line := range strings.Split(page, "\n") {
				if m := symbol.FindString(line); m != "" && !strings.Contains(line, "__manual") && !strings.Contains(line, `"+ new scope…"`) {
					t.Errorf("%s/%s:%d: %q: use icon() or data-icon (see DESIGN.md)", tool, name, i+1, m)
				}
			}
		}
	}
	all += read(t, "palamar/bar.js")
	icons := map[string]bool{"hfm": true, "kvm": true, "pgp": true, "bgm": true}
	for _, m := range regexp.MustCompile(`(?m)^  "?([\w-]+)"?: "M`).FindAllStringSubmatch(list, -1) {
		icons[m[1]] = true
		if !strings.Contains(all, `"`+m[1]+`"`) {
			t.Errorf("kit/ui.js: no page uses the icon %q", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`(?:\bicon\(|data-icon=)"([\w-]+)"`).FindAllStringSubmatch(all, -1) {
		if !icons[m[1]] {
			t.Errorf("kit/ui.js has no icon %q", m[1])
		}
	}
}

// bgm's tables use a plain looking .link for names and for rows that open.
func TestActionsAreButtons(t *testing.T) {
	linked := regexp.MustCompile(`h\("button", \{ class: "[^"]*\blink\b|<button[^>]*class="[^"]*\blink\b|h\("a", \{[^}]*href: "#", onclick`)
	for _, tool := range []string{"palamar", "hfm", "kvm", "pgp"} {
		for _, name := range []string{"index.html", "app.js"} {
			for i, line := range strings.Split(read(t, tool+"/"+name), "\n") {
				if m := linked.FindString(line); m != "" {
					t.Errorf("%s/%s:%d: %q: what does something is a btn (see DESIGN.md)", tool, name, i+1, m)
				}
			}
		}
	}
}

func TestTextCanBeRead(t *testing.T) {
	vars, _ := values(t)
	for _, p := range textPairs {
		a, err1 := luminance(vars["--"+p[0]])
		b, err2 := luminance(vars["--"+p[1]])
		if err1 != nil || err2 != nil {
			t.Errorf("--%s on --%s: %v %v", p[0], p[1], err1, err2)
			continue
		}
		if c := (math.Max(a, b) + .05) / (math.Min(a, b) + .05); c < minContrast {
			t.Errorf("--%s on --%s has a contrast of %.2f, less than %v", p[0], p[1], c, minContrast)
		}
	}
}

func luminance(hex string) (float64, error) {
	if len(hex) == 4 {
		hex = "#" + strings.Repeat(hex[1:2], 2) + strings.Repeat(hex[2:3], 2) + strings.Repeat(hex[3:4], 2)
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if err != nil || len(hex) != 7 {
		return 0, fmt.Errorf("%q is not a #rrggbb color", hex)
	}
	part := func(v uint64) float64 {
		c := float64(v&255) / 255
		if c <= .04045 {
			return c / 12.92
		}
		return math.Pow((c+.055)/1.055, 2.4)
	}
	return .2126*part(n>>16) + .7152*part(n>>8) + .0722*part(n), nil
}
