package shared

import (
	"regexp"
	"strings"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
)

// Filter is a chip of kvm's own list: the secrets whose whole name matches, under a label.
type Filter struct {
	Match string `yaml:"match" json:"match"`                     // the beginning of a name; with a *, which stands for any text, the whole name
	Label string `yaml:"label,omitempty" json:"label,omitempty"` // what the page calls it; the pattern when empty
	// Hidden: kvm finds this one by itself, and the user does not want to see it.
	Hidden bool `yaml:"hidden,omitempty" json:"hidden,omitempty"`
}

const maxFilters = 200

var filterRE = regexp.MustCompile(`^[0-9A-Za-z*-]{1,127}$`)

// Pattern is Match with the * of "starts with" written out.
func (f Filter) Pattern() string {
	if strings.Contains(f.Match, "*") {
		return f.Match
	}
	return f.Match + "*"
}

// Key is the same for filters that mean the same: mail-, mail-* and Mail-*.
func (f Filter) Key() string { return strings.ToLower(f.Pattern()) }

// Regex is the pattern as a regular expression. Key Vault names ignore case, so use it that way.
func (f Filter) Regex() string {
	return "^" + strings.ReplaceAll(regexp.QuoteMeta(f.Pattern()), `\*`, ".*") + "$"
}

// ValidateFilters checks kvm's filters.
func ValidateFilters(list []Filter) error {
	if len(list) > maxFilters {
		return invalid("Filters: at most %d.", maxFilters)
	}
	seen := map[string]bool{}
	for _, f := range list {
		if f.Match == "" {
			return invalid("A filter needs the text to look for.")
		}
		if !filterRE.MatchString(f.Match) || strings.Trim(f.Match, "*") == "" {
			return invalid("Filter %q: secret names hold letters, digits and '-' only.", f.Match)
		}
		id := f.Key()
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
	ExternalSecrets *bool `yaml:"external_secrets,omitempty" json:"external_secrets"`
	// ShowFilters: the buttons above the list, the user's and the ones kvm finds.
	ShowFilters *bool    `yaml:"show_filters,omitempty" json:"show_filters"`
	Filters     []Filter `yaml:"filters,omitempty" json:"filters"`
	// ProdConfirmation false: kvm does not ask for the vault's name before it changes a production vault.
	// Left out means true. Only kvm's own page may turn it off, after a warning.
	ProdConfirmation *bool `yaml:"prod_confirmation,omitempty" json:"prod_confirmation,omitempty"`
}

// NamingOn: a file from before the setting had everything on, so only an explicit false turns it off.
func (f Features) NamingOn() bool { return f.UseNaming == nil || *f.UseNaming }

// ExternalSecretsOn reports whether kvm may look for ExternalSecrets.
func (f Features) ExternalSecretsOn() bool { return f.ExternalSecrets == nil || *f.ExternalSecrets }

// FiltersOn reports whether the page shows filter buttons.
func (f Features) FiltersOn() bool { return f.ShowFilters == nil || *f.ShowFilters }

// ProdConfirmationOn reports whether a change to a production vault has to be confirmed.
func (f Features) ProdConfirmationOn() bool { return f.ProdConfirmation == nil || *f.ProdConfirmation }

// Or fills what f does not set from g.
func (f Features) Or(g Features) Features {
	if f.UseNaming == nil {
		f.UseNaming = g.UseNaming
	}
	if f.ExternalSecrets == nil {
		f.ExternalSecrets = g.ExternalSecrets
	}
	if f.ShowFilters == nil {
		f.ShowFilters = g.ShowFilters
	}
	if f.Filters == nil {
		f.Filters = g.Filters
	}
	if f.ProdConfirmation == nil {
		f.ProdConfirmation = g.ProdConfirmation
	}
	return f.Clone()
}

// Clone copies f; an empty list of filters stays one.
func (f Features) Clone() Features {
	for _, p := range []**bool{&f.UseNaming, &f.ExternalSecrets, &f.ShowFilters, &f.ProdConfirmation} {
		if *p != nil {
			*p = Bool(**p)
		}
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

// EarlierNaming is the naming section a file means: one from before use_naming has the platform (Infra) group
// although it does not say so. It is spelled out as soon as the file is read, so it survives every save and
// turning the view off and on.
func EarlierNaming(n *eso.Naming, f Features) *eso.Naming {
	if f.UseNaming != nil || (n != nil && n.Groups != nil) {
		return n
	}
	if n = n.Clone(); n == nil {
		n = &eso.Naming{}
	}
	n.Groups = eso.EarlierGroups()
	return n
}
