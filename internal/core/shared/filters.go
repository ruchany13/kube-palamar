package shared

import (
	"regexp"
	"strings"
)

// Filter is a chip of kvm's own list: the secrets whose whole name matches, under a label.
type Filter struct {
	Match string `yaml:"match" json:"match"`                     // a secret name in which * stands for any text
	Label string `yaml:"label,omitempty" json:"label,omitempty"` // what the page calls it; the pattern when empty
}

const maxFilters = 50

var filterRE = regexp.MustCompile(`^[0-9A-Za-z*-]{1,127}$`)

// Regex is the pattern as a regular expression. Key Vault names ignore case, so use it that way.
func (f Filter) Regex() string {
	return "^" + strings.ReplaceAll(regexp.QuoteMeta(f.Match), `\*`, ".*") + "$"
}

// ValidateFilters checks kvm's filters.
func ValidateFilters(list []Filter) error {
	if len(list) > maxFilters {
		return invalid("Filters: at most %d.", maxFilters)
	}
	seen := map[string]bool{}
	for _, f := range list {
		if f.Match == "" {
			return invalid("Every filter needs a pattern, e.g. abc-def*.")
		}
		if !filterRE.MatchString(f.Match) || strings.Trim(f.Match, "*") == "" {
			return invalid("Filter %q: letters, digits, '-' and * (any text), e.g. abc-def*.", f.Match)
		}
		id := strings.ToLower(f.Match)
		if seen[id] {
			return invalid("Filter %q is listed twice.", f.Match)
		}
		seen[id] = true
		if len([]rune(f.Label)) > 40 || strings.ContainsAny(f.Label, "\n\r\t") {
			return invalid("The label of filter %q must be one line of at most 40 characters.", f.Match)
		}
	}
	return nil
}

// Features are the parts of kvm that can be turned off, and its filters. They change what kvm shows only:
// the naming section, the production guard and pgp do not depend on them. What is nil is not set.
type Features struct {
	// UseNaming: read the names by the naming settings (app, env and scope, comparison, names built from parts).
	UseNaming *bool `yaml:"use_naming,omitempty" json:"use_naming"`
	// ExternalSecrets: find and sync the ExternalSecrets that read a secret, with kubectl.
	ExternalSecrets *bool    `yaml:"external_secrets,omitempty" json:"external_secrets"`
	Filters         []Filter `yaml:"filters,omitempty" json:"filters"`
}

// NamingOn: a file from before the setting had everything on, so only an explicit false turns it off.
func (f Features) NamingOn() bool { return f.UseNaming == nil || *f.UseNaming }

// ExternalSecretsOn reports whether kvm may look for ExternalSecrets.
func (f Features) ExternalSecretsOn() bool { return f.ExternalSecrets == nil || *f.ExternalSecrets }

// Or fills what f does not set from g.
func (f Features) Or(g Features) Features {
	if f.UseNaming == nil {
		f.UseNaming = g.UseNaming
	}
	if f.ExternalSecrets == nil {
		f.ExternalSecrets = g.ExternalSecrets
	}
	if f.Filters == nil {
		f.Filters = g.Filters
	}
	return f.Clone()
}

// Clone copies f; an empty list of filters stays one.
func (f Features) Clone() Features {
	if f.UseNaming != nil {
		f.UseNaming = Bool(*f.UseNaming)
	}
	if f.ExternalSecrets != nil {
		f.ExternalSecrets = Bool(*f.ExternalSecrets)
	}
	if f.Filters != nil {
		f.Filters = append([]Filter{}, f.Filters...)
	}
	return f
}

// Simple is kvm without any file: a plain view of the vaults, until the user picks more.
func Simple() Features { return Features{UseNaming: Bool(false)} }

// Bool is a pointer to b.
func Bool(b bool) *bool { return &b }
