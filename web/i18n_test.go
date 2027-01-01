package web_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/i18n"
	"github.com/ruchany13/kube-palamar/web"
)

// dictionary is what a tool's pages load: its own texts and the shared ones.
func dictionary(t *testing.T, tool string) map[string]string {
	t.Helper()
	all := map[string]string{}
	for _, dir := range []string{"kit", tool} {
		texts, err := i18n.Texts(dir)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range texts {
			all[k] = v
		}
	}
	return all
}

var tools = []string{"palamar", "hfm", "kvm", "pgp", "bgm"}

// jsTexts finds the keys of T("…") and T`…`, also inside the values of another template.
func jsTexts(t *testing.T, src string) []string {
	var out []string
	start := regexp.MustCompile("\\bT(\\(\"|`)")
	for _, m := range start.FindAllStringIndex(src, -1) {
		i := m[1]
		if src[m[1]-1] == '"' {
			from := i - 1
			for ; src[i] != '"'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
			s, err := strconv.Unquote(src[from : i+1])
			if err != nil {
				t.Fatalf("%s: %v", src[from:i+1], err)
			}
			out = append(out, s)
			continue
		}
		var b strings.Builder
		for n := 0; src[i] != '`'; i++ {
			switch {
			case src[i] == '\\':
				i++
				if src[i] == 'n' {
					b.WriteByte('\n')
				} else {
					b.WriteByte(src[i])
				}
			case strings.HasPrefix(src[i:], "${"):
				b.WriteString("{" + strconv.Itoa(n) + "}")
				n++
				i = skipValue(src, i+2)
			default:
				b.WriteByte(src[i])
			}
		}
		out = append(out, b.String())
	}
	return out
}

// skipValue returns the index of the } that ends the ${ whose value starts at i.
func skipValue(src string, i int) int {
	for depth := 0; ; i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			if depth == 0 {
				return i
			}
			depth--
		case '"':
			for i++; src[i] != '"'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case '`':
			for i++; src[i] != '`'; i++ {
				if src[i] == '\\' {
					i++
				} else if strings.HasPrefix(src[i:], "${") {
					i = skipValue(src, i+2)
				}
			}
		}
	}
}

func TestEveryPageTextIsTurkish(t *testing.T) {
	for _, tool := range tools {
		dict := dictionary(t, tool)
		for _, file := range []string{"app.js", "bar.js"} {
			b, err := fs.ReadFile(web.Sub(tool), file)
			if err != nil {
				continue
			}
			texts := jsTexts(t, string(b))
			if file == "app.js" && len(texts) < 50 {
				t.Errorf("%s: only %d texts found", tool, len(texts))
			}
			for _, s := range texts {
				if dict[s] == "" {
					t.Errorf("web/%s/tr.js has no %q", tool, s)
				}
			}
		}
	}
}

// What is the same in both languages.
var same = regexp.MustCompile(`^(palamar|bgm|Helmfile Manager|Helmfile|Release|Chart|KV Manager|PG Provision Manager|PG Provision|Budget Manager|` +
	`Scope|Content-Type|regex|<app>.*|infra|Provision|Admin|Key Vault|PDF|Excel|\(.*orders.*|kube context|[^A-Za-z]*)$`)

func TestEveryStaticTextIsTurkish(t *testing.T) {
	tag := regexp.MustCompile(`(?s)<(script|style|code|pre)[ >].*?</(script|style|code|pre)>|<!--.*?-->|<[^>]*>`)
	attr := regexp.MustCompile(`(?s)(?:title|placeholder|aria-label)="([^"]*)"`)
	unescape := strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&", "&quot;", `"`)
	for _, tool := range tools {
		dict := dictionary(t, tool)
		b, err := fs.ReadFile(web.Sub(tool), "index.html")
		if err != nil {
			t.Fatal(err)
		}
		texts := tag.Split(string(b), -1)
		for _, m := range attr.FindAllStringSubmatch(string(b), -1) {
			texts = append(texts, m[1])
		}
		for _, s := range texts {
			s = unescape.Replace(strings.Join(strings.Fields(s), " "))
			if s != "" && dict[s] == "" && !same.MatchString(s) {
				t.Errorf("web/%s/tr.js has no %q", tool, s)
			}
		}
	}
}

// Every error a tool answers with, and every text the server writes in the page's language.
func TestEveryServerTextIsTurkish(t *testing.T) {
	calls := map[string]bool{"BadRequest": true, "Conflict": true, "NotFound": true, "Errf": true, "T": true, "say": true, "add": true}
	n := 0
	for dir, tool := range map[string]string{"palamar": "palamar", "hfm": "hfm", "kvm": "kvm", "pgp": "pgp", "bgm": "bgm", "core/server": "kit", "core/shared": "kit", "core/keyvault": "kit", "core/eso": "kit"} {
		dict := dictionary(t, tool)
		files, _ := filepath.Glob(filepath.Join("..", "internal", filepath.FromSlash(dir), "*.go"))
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			tree, err := parser.ParseFile(token.NewFileSet(), file, src, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(tree, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				name := ""
				switch f := call.Fun.(type) {
				case *ast.Ident:
					name = f.Name
				case *ast.SelectorExpr:
					name = f.Sel.Name
				}
				at := 0
				if name == "Errf" {
					at = 1
				}
				if !calls[name] && (dir != "core/eso" || name != "Errorf") || len(call.Args) <= at {
					return true
				}
				if lit, ok := call.Args[at].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					s, _ := strconv.Unquote(lit.Value)
					n++
					if dict[s] == "" && regexp.MustCompile(`[A-Za-z]{3}`).MatchString(strings.ReplaceAll(s, "%s", "")) {
						t.Errorf("web/%s/tr.js has no %q (%s)", tool, s, filepath.Base(file))
					}
				}
				return true
			})
		}
	}
	if n < 150 {
		t.Errorf("only %d texts found", n)
	}
}

// A value must not get lost, and none may be invented.
// Two buttons of one dialog would have the same name.
func TestNothingElseIsCalledCancel(t *testing.T) {
	for _, tool := range tools {
		dict := dictionary(t, tool)
		for key, text := range dict {
			if key != "Cancel" && text != "" && text == dict["Cancel"] {
				t.Errorf("web/%s/tr.js: %q is %q, like Cancel", tool, key, text)
			}
		}
	}
}

func TestValuesAreKept(t *testing.T) {
	field, verb := regexp.MustCompile(`\{(\d)\}`), regexp.MustCompile(`%\d*[sdqvw]`)
	for _, dir := range append([]string{"kit"}, tools...) {
		texts, err := i18n.Texts(dir)
		if err != nil {
			t.Fatal(err)
		}
		for key, text := range texts {
			n := len(verb.FindAllString(strings.ReplaceAll(key, "%%", ""), -1))
			if n == 0 {
				for _, m := range field.FindAllStringSubmatch(key, -1) {
					i, _ := strconv.Atoi(m[1])
					n = max(n, i+1)
				}
			}
			used := map[int]bool{}
			for _, m := range field.FindAllStringSubmatch(text, -1) {
				i, _ := strconv.Atoi(m[1])
				used[i] = true
				if i >= n {
					t.Errorf("%s: %q has no value %d", dir, key, i)
				}
			}
			for i := range n {
				if !used[i] && !plural[key] {
					t.Errorf("%s: %q loses value %d", dir, key, i)
				}
			}
		}
	}
}

// A translation quotes the value of %q itself: the page takes the quotes of the message off.
func TestQuotedValuesKeepTheirQuotes(t *testing.T) {
	verb := regexp.MustCompile(`%\d*[sdqvw]`)
	for _, dir := range append([]string{"kit"}, tools...) {
		texts, err := i18n.Texts(dir)
		if err != nil {
			t.Fatal(err)
		}
		for key, text := range texts {
			for i, v := range verb.FindAllString(key, -1) {
				if v == "%q" && !strings.Contains(text, `"{`+strconv.Itoa(i)+`}"`) {
					t.Errorf("%s: %q needs quotes around value %d", dir, key, i)
				}
			}
		}
	}
	tr := i18n.Turkish("kvm")
	if got := tr.M(`App "shop" is listed twice.`); got != `Uygulama "shop" iki kez yazılmış.` {
		t.Error(got)
	}
}

// Turkish needs no plural after a number, so the value with the "s" is dropped.
var plural = map[string]bool{"{0} generated value{1}": true, "{0} release{1} selected": true, "{0} target{1}": true, " → {0} installation{1}": true, "{0} {1} now": true,
	"Fill the form with the {0} unfinished step{1}": true}
