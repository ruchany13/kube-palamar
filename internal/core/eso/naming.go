package eso

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// What a name means when the `naming:` section does not say otherwise.
const (
	DefaultSharedScope   = "common"
	DefaultSharedSecret  = "shared-secrets"
	DefaultServiceSecret = "{scope}-secrets"
)

var defaultGroups = []Group{{Prefix: "platform", Label: "Infra"}}

// Group is a prefix for secrets that belong to no app, e.g. `platform--<component>--<path>`.
type Group struct {
	Prefix string `yaml:"prefix" json:"prefix"`
	Label  string `yaml:"label,omitempty" json:"label"` // what the pages call it; the prefix when empty
}

// K8sSecrets names the Kubernetes secrets an app's Key Vault secrets end up in, with {app}, {env} and {scope}.
type K8sSecrets struct {
	Shared  string `yaml:"shared,omitempty" json:"shared"`   // the shared scope
	Service string `yaml:"service,omitempty" json:"service"` // every other scope
}

// Naming is the `naming:` section as written:
//
//	naming:
//	  template: "{app}-{env}--{scope}--{key}"
//	  regex: ""
//	  shared_scope: common
//	  groups:
//	    - {prefix: platform, label: Infra}
//	  k8s_secrets: {shared: shared-secrets, service: "{scope}-secrets"}
//
// What is left out keeps the value above. Names are always built from the template; the regex, with groups
// called app, env, scope and key, only changes how they are read. `groups: []` means no groups. Use Resolve
// to work with names.
type Naming struct {
	Template    string     `yaml:"template,omitempty" json:"template"`
	Regex       string     `yaml:"regex,omitempty" json:"regex"`
	SharedScope string     `yaml:"shared_scope,omitempty" json:"shared_scope"`
	Groups      []Group    `yaml:"groups,omitempty" json:"groups"` // nil: the default group
	K8sSecrets  K8sSecrets `yaml:"k8s_secrets,omitempty" json:"k8s_secrets"`
}

// IsZero: nothing is set, so the section is left out of the file. An empty list of groups is a setting.
func (n Naming) IsZero() bool {
	return n.Template == "" && n.Regex == "" && n.SharedScope == "" && n.Groups == nil && n.K8sSecrets == K8sSecrets{}
}

// MarshalYAML keeps `groups: []`, which omitempty would drop.
func (n Naming) MarshalYAML() (any, error) {
	type plain Naming
	if n.Groups == nil || len(n.Groups) > 0 {
		return plain(n), nil
	}
	return struct {
		Template    string     `yaml:"template,omitempty"`
		Regex       string     `yaml:"regex,omitempty"`
		SharedScope string     `yaml:"shared_scope,omitempty"`
		Groups      []Group    `yaml:"groups"`
		K8sSecrets  K8sSecrets `yaml:"k8s_secrets,omitempty"`
	}{n.Template, n.Regex, n.SharedScope, n.Groups, n.K8sSecrets}, nil
}

// Clone copies n; nil stays nil.
func (n *Naming) Clone() *Naming {
	if n == nil {
		return nil
	}
	out := *n
	if n.Groups != nil {
		out.Groups = append([]Group{}, n.Groups...)
	}
	return &out
}

var (
	k8sNameRE    = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
	placeholders = []string{"{app}", "{env}", "{scope}"}
)

// AppEnv is an environment of an app in the settings.
type AppEnv struct {
	App string `json:"app"`
	Env string `json:"env"`
}

// Check validates the section together with the apps and environments of the settings: a name built for
// each of them must read back as the same parts.
func (n *Naming) Check(targets []AppEnv) error {
	c, err := n.Resolve()
	if err != nil {
		return err
	}
	for _, t := range targets {
		if _, err := c.AppSecret(t.App, t.Env, c.SharedScope, "ConnectionStrings--Default"); err != nil {
			return err
		}
	}
	return nil
}

func (c Convention) validate() error {
	if !c.layout.part["scope"].MatchString(c.SharedScope) || len(c.SharedScope) > maxPart {
		return fmt.Errorf("naming: shared_scope %q does not fit the template: lowercase letters and digits, and single dashes where the template allows them, at most 40 characters.", c.SharedScope)
	}
	seen := map[string]bool{}
	for _, g := range c.Groups {
		switch {
		case g.Prefix == "":
			return fmt.Errorf("naming: every group needs a prefix.")
		case !ScopeRE.MatchString(g.Prefix) || len(g.Prefix) > maxPart:
			return fmt.Errorf("naming: group prefix %q: lowercase letters, digits and single dashes, at most 40 characters.", g.Prefix)
		case c.layout.takesPrefix(g.Prefix):
			return fmt.Errorf("naming: group prefix %q looks like the start of an app's secret name (%s), so the two could not be told apart. Use another prefix, e.g. one without a dash.", g.Prefix, c.Template)
		case seen[g.Prefix]:
			return fmt.Errorf("naming: group prefix %q is listed twice.", g.Prefix)
		case len([]rune(g.Label)) > maxPart || strings.ContainsAny(g.Label, "\n\r\t"):
			return fmt.Errorf("naming: the label of group %q must be one line of at most 40 characters.", g.Prefix)
		}
		seen[g.Prefix] = true
	}
	for _, f := range []struct{ key, tmpl string }{{"shared", c.K8sSecrets.Shared}, {"service", c.K8sSecrets.Service}} {
		for _, p := range braceRE.FindAllString(f.tmpl, -1) {
			if !slices.Contains(placeholders, p) {
				return fmt.Errorf("naming: k8s_secrets.%s: %s is not a placeholder here; use {app}, {env} or {scope}.", f.key, p)
			}
		}
		if s := fillSecret(f.tmpl, "a", "e", "s"); !k8sNameRE.MatchString(s) || len(f.tmpl) > 253 {
			return fmt.Errorf("naming: k8s_secrets.%s %q is not a Kubernetes secret name: lowercase letters, digits, '-' and '.', with {app}, {env} and {scope}.", f.key, f.tmpl)
		}
	}
	return nil
}

// takesPrefix reports whether `<prefix>--…` reads as an app's name whatever the apps are called. Where one part
// alone stands before the first `--`, any word does: there the names of the apps decide (Check), and a
// group comes first.
func (l *layout) takesPrefix(prefix string) bool {
	if l.head() < 2 {
		return false
	}
	for _, rest := range []string{"x--y", "x--y--z", "x-y--z", "x-y-z"} {
		if _, ok := match(l.derived, prefix+"--"+rest); ok {
			return true
		}
	}
	return false
}

func fillSecret(tmpl, app, env, scope string) string {
	return strings.NewReplacer("{app}", app, "{env}", env, "{scope}", scope).Replace(tmpl)
}

// Convention is Naming with every default filled in: it reads and builds secret names. Get one from
// Naming.Resolve or Default.
type Convention struct {
	Template    string     `json:"template"`
	Regex       string     `json:"regex"`
	SharedScope string     `json:"shared_scope"`
	Groups      []Group    `json:"groups"`
	K8sSecrets  K8sSecrets `json:"k8s_secrets"`
	layout      *layout
}

// Default is the convention without a `naming:` section.
func Default() Convention {
	c, _ := (*Naming)(nil).Resolve()
	return c
}

func or(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// Resolve checks n and fills in what it leaves out; nil is a missing section. Do not read or write secrets
// by name when it fails: the file was edited by hand and the names would not be the ones it means.
func (n *Naming) Resolve() (Convention, error) {
	if n == nil {
		n = &Naming{}
	}
	groups := n.Groups
	if groups == nil {
		groups = defaultGroups
	}
	c := Convention{Template: or(n.Template, DefaultTemplate), Regex: n.Regex, SharedScope: or(n.SharedScope, DefaultSharedScope),
		Groups:     append([]Group{}, groups...),
		K8sSecrets: K8sSecrets{Shared: or(n.K8sSecrets.Shared, DefaultSharedSecret), Service: or(n.K8sSecrets.Service, DefaultServiceSecret)}}
	for i := range c.Groups {
		c.Groups[i].Label = or(c.Groups[i].Label, c.Groups[i].Prefix)
	}
	var err error
	if c.layout, err = compileLayout(c.Template, c.Regex); err != nil {
		return Convention{}, err
	}
	if err := c.validate(); err != nil {
		return Convention{}, err
	}
	return c, nil
}

// DefaultLayout: names are laid out as `<app>-<env>--<scope>--<key>`.
func (c Convention) DefaultLayout() bool { return c.Template == DefaultTemplate && c.Regex == "" }

// CheckPart reports why value cannot be an app, env or scope (field) of a secret name.
func (c Convention) CheckPart(field, value string) error {
	if !c.layout.part[field].MatchString(value) || len(value) > maxPart {
		return fmt.Errorf("%s %q does not fit the naming template %s: lowercase letters and digits, and single dashes where the template allows them, at most 40 characters.", field, value, c.Template)
	}
	return nil
}

// GroupOf returns the group whose prefix name starts with.
func (c Convention) GroupOf(name string) (Group, bool) {
	prefix, _, ok := strings.Cut(name, "--")
	for _, g := range c.Groups {
		if ok && g.Prefix == prefix {
			return g, true
		}
	}
	return Group{}, false
}

// K8sSecret is the Kubernetes secret that holds the secrets of an app's scope.
func (c Convention) K8sSecret(app, env, scope string) string {
	tmpl := c.K8sSecrets.Service
	if scope == c.SharedScope {
		tmpl = c.K8sSecrets.Shared
	}
	return fillSecret(tmpl, app, env, scope)
}

// Parse classifies a Key Vault secret name. A group comes before an app.
func (c Convention) Parse(name string) Name {
	if g, ok := c.GroupOf(name); ok {
		if m := componentRE.FindStringSubmatch(name[len(g.Prefix)+2:]); m != nil {
			return Name{Kind: KindGroup, Prefix: sp(g.Prefix), Scope: sp(m[1]), Path: sp(m[2])}
		}
		return Name{Kind: KindOther}
	}
	if p, ok := match(c.layout.read, name); ok {
		return Name{Kind: KindApp, Prefix: sp(c.layout.label(p.app, p.env)), App: p.app, Env: p.env, Scope: sp(p.scope), Path: sp(p.key),
			DotnetKey: sp(strings.ReplaceAll(p.key, "--", "__")), K8sSecret: sp(c.K8sSecret(p.app, p.env, p.scope))}
	}
	return Name{Kind: KindOther}
}

// AppSecret builds the name of an app's secret from the template. It fails when the name would not read back
// as the same app, env, scope and key, so that nothing is written under a name that means something else.
func (c Convention) AppSecret(app, env, scope, key string) (string, error) {
	for _, p := range [][2]string{{"app", app}, {"env", env}, {"scope", scope}} {
		if err := c.CheckPart(p[0], p[1]); err != nil {
			return "", err
		}
	}
	want := parts{app, env, scope, NormalizeKey(key)}
	return c.readBack(c.layout.build(want), want.key, func(n Name) bool {
		return n.Kind == KindApp && parts{n.App, n.Env, *n.Scope, *n.Path} == want
	})
}

// GroupSecret builds `<prefix>--<component>--<key>`; prefix must be one of the groups.
func (c Convention) GroupSecret(prefix, component, key string) (string, error) {
	if _, ok := c.GroupOf(prefix + "--"); !ok {
		return "", fmt.Errorf("%q is not a group of the naming settings.", prefix)
	}
	key = NormalizeKey(key)
	return c.readBack(prefix+"--"+component+"--"+key, key, func(n Name) bool {
		return n.Kind == KindGroup && *n.Prefix == prefix && *n.Scope == component && *n.Path == key
	})
}

func (c Convention) readBack(name, key string, same func(Name) bool) (string, error) {
	if key == "" {
		return "", fmt.Errorf("The key must not be empty.")
	}
	if !NameRE.MatchString(name) {
		return "", fmt.Errorf("Invalid name: letters, digits and '-' only, at most 127 characters.")
	}
	n := c.Parse(name)
	switch {
	case same(n):
		return name, nil
	case n.Kind == KindApp:
		return "", fmt.Errorf("%q would read back as app %s, env %s, scope %s and key %s, so it is not used. Check naming.template and naming.regex.", name, n.App, n.Env, *n.Scope, *n.Path)
	case n.Kind == KindGroup:
		return "", fmt.Errorf("%q would read back as a secret of group %s, component %s, so it is not used.", name, *n.Prefix, *n.Scope)
	}
	return "", fmt.Errorf("%q would not be recognised when it is read back, so it is not used. Check the parts, naming.template and naming.regex.", name)
}
