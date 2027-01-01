package kvm

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// The layout of the secret names, explained on the page with an example name instead of a template.

type layoutRequest struct {
	Vault  string      `json:"vault"`
	Name   string      `json:"name"`   // "": kvm picks one
	Pieces []eso.Piece `json:"pieces"` // none: kvm guesses
	// Replace: the user knows that a regex of the settings file goes.
	Replace bool `json:"replace"`
}

type layoutPreview struct {
	Name    string      `json:"name"`
	Pieces  []eso.Piece `json:"pieces"`
	Error   string      `json:"error"`
	Samples []builtName `json:"samples"`
	Regex   bool        `json:"regex"` // the settings have a regex, which this would replace
}

func (c Config) envNames() []string {
	var out []string
	for _, t := range c.targets() {
		out = append(out, t.Env)
	}
	return out
}

// exampleOf picks the name that stands for the most common kind of app secret in a vault; "" when there is none.
func exampleOf(names, envs []string) string {
	count, first, best := map[string]int{}, map[string]string{}, ""
	for _, n := range slices.Sorted(slices.Values(names)) {
		ps, ok := eso.Guess(n, envs)
		if !ok {
			continue
		}
		t, err := eso.FromExample(ps)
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

// withLayout is c with the layout of the example, and its app and environment in the settings.
func (c Config) withLayout(vault string, pieces []eso.Piece) (Config, error) {
	t, err := eso.FromExample(pieces)
	if err != nil {
		return c, err
	}
	n := c.Naming.Clone()
	if n == nil {
		n = &eso.Naming{}
	}
	n.Template, n.Regex = t, ""
	if t == eso.DefaultTemplate {
		n.Template = ""
	}
	c.Naming, c.UseNaming = n, shared.Bool(true)
	app, env := eso.Value(pieces, "app"), eso.Value(pieces, "env")
	if env != "" && vault != "" {
		c.Apps = slices.Clone(c.Apps)
		i := slices.IndexFunc(c.Apps, func(a App) bool { return a.Name == app })
		if i < 0 {
			i, c.Apps = len(c.Apps), append(c.Apps, App{Name: app})
		}
		if !slices.ContainsFunc(c.Apps[i].Envs, func(e EnvVault) bool { return e.Env == env }) {
			c.Apps[i].Envs = append(slices.Clone(c.Apps[i].Envs), EnvVault{Env: env, Vault: vault})
		}
	}
	conv, err := n.Resolve()
	if err != nil {
		return c, fmt.Errorf("This does not go with the rest of naming: in your settings file.")
	}
	for _, t := range c.targets() {
		if _, err := conv.AppSecret(t.App, t.Env, conv.SharedScope, "Key"); err != nil {
			return c, fmt.Errorf("%s/%s from your settings does not fit names like this.", t.App, t.Env)
		}
	}
	return c, n.Check(c.targets())
}

func (c Config) previewLayout(req layoutRequest, names []string) layoutPreview {
	out := layoutPreview{Name: req.Name, Pieces: req.Pieces, Samples: []builtName{}, Regex: c.Naming != nil && c.Naming.Regex != ""}
	if out.Name == "" {
		out.Name = exampleOf(names, c.envNames())
	}
	if len(out.Pieces) == 0 {
		out.Pieces, _ = eso.Guess(out.Name, c.envNames())
	}
	if out.Name == "" {
		return out
	}
	d, err := c.withLayout(req.Vault, out.Pieces)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	conv, _ := d.Naming.Resolve()
	conv = conv.In(req.Vault, d.targets())
	// Six names from all over the vault.
	sorted := slices.Sorted(slices.Values(names))
	for i := range min(len(sorted), 6) {
		name := sorted[i*len(sorted)/min(len(sorted), 6)]
		n := conv.Parse(name)
		out.Samples = append(out.Samples, builtName{Name: name, ESO: &n})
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
	if c.Naming != nil && c.Naming.Regex != "" && !req.Replace {
		return server.Conflict("Your settings file reads the names with a regex. Saving this replaces it.")
	}
	c, err = c.withLayout(req.Vault, req.Pieces)
	if err != nil {
		return invalid("%v", err)
	}
	return store.Save(c, sha)
}
