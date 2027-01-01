// Package i18n writes the server's texts in the language of the page. The dictionaries are the pages' own
// (web/*/tr.js), with the English text as the key, so a text is translated once for both.
//
// Errors and notes stay English here: the page translates them as it shows them (M in web/kit/i18n.js). This package
// is for what the server composes itself, such as bgm's report and its Excel file.
package i18n

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ruchany13/kube-palamar/web"
)

// Cookie holds the language the user picked; web/kit/i18n.js writes it.
const Cookie = "palamar_lang"

// Lang is a language. The nil *Lang is English.
type Lang struct {
	texts   map[string]string
	formats []format // server messages with values, the most specific first
}

type format struct {
	key    string
	quoted []bool // which values are %q
	re     *regexp.Regexp
	len    int
}

var (
	mu     sync.Mutex
	loaded = map[string]*Lang{}

	verbs  = regexp.MustCompile(`%\d*[sdqvw]`)
	fields = regexp.MustCompile(`\{(\d+)\}`)
	months = strings.Fields("Oca Şub Mar Nis May Haz Tem Ağu Eyl Eki Kas Ara")
)

// Of returns the language of a request for a tool, "bgm" for instance.
func Of(r *http.Request, tool string) *Lang {
	if c, err := r.Cookie(Cookie); err != nil || c.Value != "tr" {
		return nil
	}
	return Turkish(tool)
}

// Turkish is Turkish with a tool's texts and the shared ones.
func Turkish(tool string) *Lang {
	mu.Lock()
	defer mu.Unlock()
	if loaded[tool] == nil {
		l := &Lang{texts: map[string]string{}}
		for _, dir := range []string{"kit", tool} {
			texts, err := Texts(dir)
			if err != nil {
				panic(err) // embedded, and read by the tests
			}
			for k, v := range texts {
				l.texts[k] = v
			}
		}
		for k := range l.texts {
			if !verbs.MatchString(k) {
				continue
			}
			parts, n := verbs.Split(k, -1), 0
			for i, p := range parts {
				p = strings.ReplaceAll(p, "%%", "%")
				n += len(p)
				parts[i] = regexp.QuoteMeta(p)
			}
			if n < 10 {
				continue // "%s to %s" would match, and spoil, half of what Azure says
			}
			var quoted []bool
			for _, v := range verbs.FindAllString(k, -1) {
				quoted = append(quoted, strings.HasSuffix(v, "q"))
			}
			l.formats = append(l.formats, format{k, quoted, regexp.MustCompile(`(?s)^` + strings.Join(parts, `(.*?)`) + `$`), n})
		}
		sort.Slice(l.formats, func(a, b int) bool {
			if l.formats[a].len != l.formats[b].len {
				return l.formats[a].len > l.formats[b].len
			}
			return l.formats[a].key < l.formats[b].key
		})
		loaded[tool] = l
	}
	return loaded[tool]
}

// Texts reads the dictionary of a directory of web: the JSON object in its tr.js.
func Texts(dir string) (map[string]string, error) {
	b, err := fs.ReadFile(web.Sub(dir), "tr.js")
	if err != nil {
		return nil, err
	}
	s := string(b)
	from, to := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if from < 0 || to < from {
		return nil, fmt.Errorf("web/%s/tr.js has no dictionary", dir)
	}
	out := map[string]string{}
	if err := json.Unmarshal([]byte(s[from:to+1]), &out); err != nil {
		return nil, fmt.Errorf("web/%s/tr.js: %w", dir, err)
	}
	return out, nil
}

func fill(text string, value func(i int) (string, bool)) string {
	return fields.ReplaceAllStringFunc(text, func(f string) string {
		i, _ := strconv.Atoi(f[1 : len(f)-1])
		if v, ok := value(i); ok {
			return v
		}
		return f
	})
}

// T is fmt.Sprintf in the language. A format without a translation stays English.
func (l *Lang) T(format string, args ...any) string {
	if l != nil {
		if text, ok := l.texts[format]; ok {
			return fill(text, func(i int) (string, bool) {
				if i >= len(args) {
					return "", false
				}
				return fmt.Sprint(args[i]), true
			})
		}
	}
	if len(args) == 0 {
		return format
	}
	return fmt.Sprintf(format, args...)
}

// M translates a message that is already written, by finding the values of its format again.
func (l *Lang) M(message string) string {
	if l == nil || message == "" {
		return message
	}
	if text, ok := l.texts[message]; ok {
		return text
	}
	for _, f := range l.formats {
		if m := f.re.FindStringSubmatch(message); m != nil {
			return fill(l.texts[f.key], func(i int) (string, bool) {
				if i+1 >= len(m) {
					return "", false
				}
				if f.quoted[i] { // %q wrote the value in quotes; the translation has its own
					if v, err := strconv.Unquote(m[i+1]); err == nil {
						return v, true
					}
				}
				return l.M(m[i+1]), true
			})
		}
	}
	return message
}

// Month is "Nov 2026".
func (l *Lang) Month(t time.Time) string {
	if l == nil {
		return t.Format("Jan 2006")
	}
	return fmt.Sprintf("%s %d", months[t.Month()-1], t.Year())
}

// Day is "2 Nov 2026".
func (l *Lang) Day(t time.Time) string { return fmt.Sprintf("%d %s", t.Day(), l.Month(t)) }

// Percent puts the sign where the language has it: "34%", "%34".
func (l *Lang) Percent(number string) string {
	if l == nil {
		return number + "%"
	}
	return "%" + number
}

// Separators are the thousands and the decimal separator.
func (l *Lang) Separators() (thousands, decimal string) {
	if l == nil {
		return ",", "."
	}
	return ".", ","
}
