package hfm

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// What marks a test environment when no setting says otherwise: `tier: test`.
const (
	DefaultTestKey   = "tier"
	DefaultTestValue = "test"
)

// TestRule says which environments are test environments. Every other one is production, so a setting that
// is empty, misspelt or broken only ever adds PROD confirmations.
type TestRule struct {
	Key    string   // the environment value that marks a test environment
	Values []string // what Key has to be, any of them
	Envs   []string // environments that are test ones whatever their values say
	// custom: Key or Values comes from a settings file. The value is then looked up as helmfile resolves it,
	// values files included. Without it only values written in the Helmfile itself count.
	custom bool
}

// NewTestRule takes each setting from the first source that has it. Key and values belong together, so they
// come from one source.
func NewTestRule(sources ...shared.Helmfile) TestRule {
	r := TestRule{}
	for _, s := range sources {
		if !r.custom && (s.TestKey != "" || len(s.TestValues) > 0) {
			r.Key, r.Values, r.custom = s.TestKey, s.TestValues, true
		}
		if len(r.Envs) == 0 {
			r.Envs = s.TestEnvs
		}
	}
	if r.Key == "" {
		r.Key = DefaultTestKey
	}
	if len(r.Values) == 0 {
		r.Values = []string{DefaultTestValue}
	}
	return r
}

// matches: v is a plain value and one of r.Values. Empty text never matches.
func (r TestRule) matches(v any) bool {
	switch v.(type) {
	case string, bool, int64, float64:
		s := str(v)
		return strings.TrimSpace(s) != "" && slices.Contains(r.Values, s)
	}
	return false
}

// isTest decides for one environment. inline are the values written in the Helmfile, b its build output and
// dir the Helmfile's directory.
func (r TestRule) isTest(env string, inline map[string]any, b *envBuild, dir string) bool {
	if env != "" && slices.Contains(r.Envs, env) {
		return true
	}
	if !r.custom {
		return inline[r.Key] == DefaultTestValue
	}
	if b.resolved == nil { // a helmfile that does not print the resolved values
		return r.matches(inline[r.Key])
	}
	if !r.matches(b.resolved[r.Key]) {
		return false
	}
	// The Helmfile's own `values:` are defaults of every environment, production ones too: there the
	// environment has to set the value itself.
	return !b.defaults || r.matches(ownValue(b.envs[env], r.Key, dir))
}

// ownValue is the value an environment gives key, in the Helmfile or in a plain values file. Templated and
// unreadable files are skipped: what they say is not known here.
func ownValue(env any, key, dir string) any {
	m, _ := env.(map[string]any)
	list, _ := m["values"].([]any)
	var out any
	for _, item := range list {
		if file, ok := item.(string); ok {
			if strings.HasSuffix(file, ".gotmpl") {
				continue
			}
			if !filepath.IsAbs(file) {
				file = filepath.Join(dir, file)
			}
			data, err := os.ReadFile(file)
			var doc any
			if err != nil || yaml.Unmarshal(data, &doc) != nil {
				continue
			}
			item = normalize(doc)
		}
		if d, ok := item.(map[string]any); ok {
			if v, ok := d[key]; ok {
				out = v
			}
		}
	}
	return out
}
