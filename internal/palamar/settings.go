package palamar

import (
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

type settingsState struct {
	File         string        `json:"file"`
	Exists       bool          `json:"exists"`
	SHA          string        `json:"sha"`
	Config       shared.Config `json:"config"`
	LegacyPath   string        `json:"legacy_path"`
	LegacyExists bool          `json:"legacy_exists"`
}

func (set Settings) legacy() string {
	if set.Legacy != nil {
		return set.Legacy()
	}
	return shared.LegacyPath()
}

func (set Settings) state() (any, error) {
	_, sha, err := set.Store.Raw()
	if err != nil {
		return nil, err
	}
	c, exists := set.Store.Get()
	c = shared.Clone(c)
	c.Port, c.Hosts = 0, nil
	legacy := set.legacy()
	_, lerr := os.Stat(legacy)
	return settingsState{File: set.Store.File(), Exists: exists, SHA: sha, Config: c, LegacyPath: legacy, LegacyExists: lerr == nil}, nil
}

// checkTools rejects tool names palamar does not have; known is palamar's tools in order.
func checkTools(tools, known []string) error {
	for _, t := range tools {
		if !slices.Contains(known, t) {
			return server.BadRequest("There is no tool called %q; palamar has %s.", t, strings.Join(known, ", "))
		}
	}
	return nil
}

func (set Settings) routes(mux *http.ServeMux, known []string) {
	mux.Handle("GET /_palamar/api/settings", server.Handler(500, func(*http.Request) (any, error) { return set.state() }))
	mux.Handle("PUT /_palamar/api/settings", server.Handler(500, func(r *http.Request) (any, error) {
		var body struct {
			SHA    string        `json:"sha"`
			Config shared.Config `json:"config"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		// pgp's own page turns its protection off, with a warning; here it stays as the file has it.
		had, _ := set.Store.Get()
		body.Config.PGP.ProdConfirmation = had.PGP.ProdConfirmation
		if err := checkTools(body.Config.Tools, known); err != nil {
			return nil, err
		}
		// hfm's own page asks for these, with its warnings; here they stay as the file has them.
		cur, _ := set.Store.Get()
		h := cur.Helmfile.Clone()
		if !set.Store.Active() {
			h = body.Config.Helmfile
			h.ProdConfirmation = nil
		}
		body.Config.Helmfile.Environments, body.Config.Helmfile.ProdConfirmation, body.Config.Helmfile.TestEnvs = h.Environments, h.ProdConfirmation, h.TestEnvs
		if err := set.Store.Save(body.Config, body.SHA); err != nil {
			var inv *shared.Invalid
			if errors.As(err, &inv) {
				return nil, server.BadRequest("%s", inv.Msg)
			}
			return nil, err
		}
		return set.state()
	}))
	mux.Handle("GET /_palamar/api/settings/seed", server.Handler(500, func(*http.Request) (any, error) {
		if set.Seed == nil {
			return map[string]any{"config": shared.Config{}}, nil
		}
		c, err := set.Seed()
		if err != nil {
			return nil, server.BadRequest("%v", err)
		}
		return map[string]any{"config": c}, nil
	}))
	mux.Handle("GET /_palamar/api/settings/legacy", server.Handler(500, func(*http.Request) (any, error) {
		path := set.legacy()
		c, found, err := shared.ImportLegacy(path)
		if err != nil {
			return nil, server.BadRequest("%s: %v", path, err)
		}
		if !found {
			return nil, server.NotFound("%s does not exist.", config.ExpandHome(path))
		}
		return map[string]any{"path": path, "config": c}, nil
	}))
}

// Seed builds a first palamar.yaml from the tools' own files: kvm's apps and vaults, pgp's product and
// products, servers and services, and hfm's Helmfile with its settings.
func Seed(kv shared.KVMView, pg shared.PGPView, helmfile shared.Helmfile) (shared.Config, error) {
	var c shared.Config
	c.ApplyKVM(kv)
	if len(pg.Products) > 0 || !pg.PGP.Empty() {
		// pgp.yaml without Key Vault has no vaults: keep kvm's, and its prod flags.
		pg = shared.Clone(pg.Config()).PGPView()
		pg.ProdConfirmation = nil // a new file starts with the protection on
		for pi, vp := range pg.Products {
			p, ok := c.Products.Find(vp.Name)
			if !ok {
				continue
			}
			for i, e := range vp.Envs {
				if have, ok := p.Envs.Find(e.Name); ok {
					if e.Vault == "" {
						pg.Products[pi].Envs[i].Vault = have.Vault
					}
					pg.Products[pi].Envs[i].Prod = e.Prod || have.Prod
				}
			}
		}
		if err := c.ApplyPGP(pg); err != nil {
			return shared.Config{}, err
		}
	}
	// An environment whose vault kvm treats as production is a production environment.
	for i := range c.Products {
		for j := range c.Products[i].Envs {
			e := &c.Products[i].Envs[j]
			e.Prod = e.Prod || (e.Vault != "" && slices.Contains(kv.ProdVaults, e.Vault))
		}
	}
	c.ApplyKVM(c.KVM()) // keeps only the production vaults no environment names
	c.Helmfile = helmfile
	c.Helmfile.ProdConfirmation = nil // a new file starts with the confirmation on
	if err := c.Validate(); err != nil {
		return shared.Config{}, err
	}
	return c, nil
}
