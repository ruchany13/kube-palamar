package kvm

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// The layout of the secret names, explained on the page with an example name instead of a template.

type layoutRequest struct {
	Vault  string      `json:"vault"`
	App    string      `json:"app"`    // the app it is about; "": the example's
	Name   string      `json:"name"`   // "": kvm picks one
	Pieces []eso.Piece `json:"pieces"` // none: kvm guesses
	// Own: for this app only. Left out: when the settings have other apps.
	Own *bool `json:"own"`
	// Replace: the user knows that a regex of the settings file goes.
	Replace bool `json:"replace"`
}

type layoutPreview struct {
	Name    string      `json:"name"`
	App     string      `json:"app"`
	Own     bool        `json:"own"`
	Pieces  []eso.Piece `json:"pieces"`
	Error   string      `json:"error"`
	Samples []builtName `json:"samples"`
	Regex   bool        `json:"regex"` // the settings have a regex, which this would replace
	Known   bool        `json:"known"` // kvm reads the name already
}

func (c Config) envNames() []string {
	var out []string
	for _, t := range c.targets() {
		out = append(out, t.Env)
	}
	return out
}

// guess splits a name; app is the app it belongs to when that is known.
func (c Config) guess(name, app string, names []string) ([]eso.Piece, bool) {
	if app == "" { // an app of the settings, the longest that fits
		for _, a := range c.Apps {
			if _, ok := eso.GuessApp(name, a.Name, c.envNames(), names); ok && len(a.Name) > len(app) {
				app = a.Name
			}
		}
	}
	if app != "" {
		if ps, ok := eso.GuessApp(name, app, c.envNames(), names); ok {
			return ps, true
		}
	}
	return eso.Guess(name, c.envNames())
}

// exampleOf picks the name that stands for the most common kind of app secret in a vault, of one app when it is
// given; "" when there is none.
func (c Config) exampleOf(names []string, app string) string {
	count, first, best := map[string]int{}, map[string]string{}, ""
	for _, n := range slices.Sorted(slices.Values(names)) {
		ps, ok := c.guess(n, app, names)
		if !ok || app != "" && eso.Value(ps, "app") != app {
			continue
		}
		t, err := eso.FromExample(ps, app != "")
		if err != nil {
			continue
		}
		if count[t]++; first[t] == "" {
			first[t] = n
		}
		if best == "" || count[t] > count[best] {
			best = t
		}
	}
	return first[best]
}

// envOf names the environment a vault is for: as the other apps call it, or as its name says.
func (c Config) envOf(vault string) string {
	for _, t := range c.targets() {
		if t.Vault == vault {
			return t.Env
		}
	}
	for _, p := range eso.Pieces(vault) {
		if eso.IsEnvWord(p.Text) {
			return p.Text
		}
	}
	return "prod"
}

// withLayout is c with the layout of the example, for its app only (own) or for every app without one of its own.
// An app that is not in the settings is added.
func (c Config) withLayout(vault string, pieces []eso.Piece, own bool) (Config, error) {
	t, err := eso.FromExample(pieces, own)
	if err != nil {
		return c, err
	}
	n := c.Naming.Clone()
	if n == nil {
		n = &eso.Naming{}
	}
	app, env := eso.Value(pieces, "app"), eso.Value(pieces, "env")
	delete(n.Apps, app)
	if !own {
		n.Template, n.Regex = t, ""
		if t == eso.DefaultTemplate {
			n.Template = ""
		}
	} else if t != n.Template && (t != eso.DefaultTemplate || n.Template != "") || n.Regex != "" {
		if n.Apps == nil {
			n.Apps = map[string]string{}
		}
		n.Apps[app] = t
	}
	c.Naming, c.UseNaming = n, shared.Bool(true)
	if vault != "" && !slices.ContainsFunc(c.Apps, func(a App) bool { return a.Name == app }) {
		if env == "" {
			env = c.envOf(vault)
		}
		c.Apps = append(slices.Clone(c.Apps), App{Name: app, Envs: []EnvVault{{Env: env, Vault: vault}}})
	}
	conv, err := n.Resolve()
	if err != nil {
		return c, fmt.Errorf("This does not go with the rest of naming: in your settings file.")
	}
	for _, t := range c.targets() {
		if own && t.App != app {
			continue
		}
		if _, err := conv.AppSecret(t.App, t.Env, "a", "Key"); err != nil {
			return c, fmt.Errorf("%s/%s from your settings does not fit names like this.", t.App, t.Env)
		}
	}
	return c, n.Check(c.targets())
}

func (c Config) previewLayout(req layoutRequest, names []string) layoutPreview {
	out := layoutPreview{Name: req.Name, Pieces: req.Pieces, Samples: []builtName{}}
	if out.Name == "" {
		// With apps in the settings, the names kvm cannot read yet are the ones to explain.
		if conv, err := c.Naming.Resolve(); err == nil && len(c.Apps) > 0 && req.App == "" {
			conv = conv.In(req.Vault, c.targets())
			out.Name = c.exampleOf(slices.DeleteFunc(slices.Clone(names), func(n string) bool { return conv.Parse(n).Kind != eso.KindOther }), "")
		}
		if out.Name == "" {
			out.Name = c.exampleOf(names, req.App)
		}
	}
	if out.Name == "" {
		return out
	}
	if len(out.Pieces) == 0 {
		out.Pieces, _ = c.guess(out.Name, req.App, names)
	}
	out.App = eso.Value(out.Pieces, "app")
	out.Own = slices.ContainsFunc(c.Apps, func(a App) bool { return a.Name != out.App })
	if req.Own != nil {
		out.Own = *req.Own
	}
	out.Regex = !out.Own && c.Naming != nil && c.Naming.Regex != ""
	if conv, err := c.Naming.Resolve(); err == nil {
		out.Known = conv.In(req.Vault, c.targets()).Parse(out.Name).Kind == eso.KindApp
	}
	d, err := c.withLayout(req.Vault, out.Pieces, out.Own)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	conv, _ := d.Naming.Resolve()
	conv = conv.In(req.Vault, d.targets())
	// A few names of the app, and of the rest of the vault when this is about every app.
	var its, rest []string
	for _, n := range slices.Sorted(slices.Values(names)) {
		if conv.Parse(n).App == out.App || strings.HasPrefix(n, out.App+"-") {
			its = append(its, n)
		} else if !out.Own {
			rest = append(rest, n)
		}
	}
	for _, list := range [][]string{its, rest} {
		for i := range min(len(list), 4) {
			name := list[i*len(list)/min(len(list), 4)]
			n := conv.Parse(name)
			out.Samples = append(out.Samples, builtName{Name: name, ESO: &n})
		}
	}
	return out
}

// saveLayout writes the layout of the example to the settings.
func saveLayout(store SettingsStore, req layoutRequest) error {
	if store == nil {
		return server.Errf(http.StatusNotImplemented, "Settings are read-only here.")
	}
	if store.Problem() != nil {
		return server.Conflict("%s cannot be read, so nothing was saved. Fix the file first.", fileOf(store))
	}
	_, sha, err := store.Raw()
	if err != nil {
		return err
	}
	c := store.Get()
	own := req.Own != nil && *req.Own
	if !own && c.Naming != nil && c.Naming.Regex != "" && !req.Replace {
		return server.Conflict("Your settings file reads the names with a regex. Saving this replaces it.")
	}
	c, err = c.withLayout(req.Vault, req.Pieces, own)
	if err != nil {
		return invalid("%v", err)
	}
	return store.Save(c, sha)
}
