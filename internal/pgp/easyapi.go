package pgp

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/pgp/saved"
)

// routes adds the API of the Databases page.
func (e *Easy) routes(h func(pattern string, fallback int, f func(r *http.Request) (any, error))) {
	const internal = http.StatusInternalServerError
	state := func() (any, error) { return e.state(), nil }

	h("GET /api/servers", internal, func(*http.Request) (any, error) { return state() })
	h("POST /api/servers", internal, func(r *http.Request) (any, error) {
		var b connectBody
		if err := server.Decode(r, &b); err != nil {
			return nil, err
		}
		return e.connect(b)
	})
	h("POST /api/servers/{name}/connect", internal, func(r *http.Request) (any, error) {
		var b connectBody
		if err := server.Decode(r, &b); err != nil {
			return nil, err
		}
		return e.reopen(r.PathValue("name"), b)
	})
	h("POST /api/servers/{name}/disconnect", internal, func(r *http.Request) (any, error) {
		s, err := e.find(e.src.guard(), r.PathValue("name"))
		if err != nil {
			return nil, err
		}
		e.close(s)
		return state()
	})

	// Test or production, and the address apps use.
	h("PUT /api/servers/{name}", internal, func(r *http.Request) (any, error) {
		var b struct {
			Prod       *bool   `json:"prod"`
			AppAddress *string `json:"app_address"`
		}
		if err := server.Decode(r, &b); err != nil {
			return nil, err
		}
		name := r.PathValue("name")
		g := e.src.guard()
		s, err := e.find(g, name)
		if err != nil {
			return nil, err
		}
		if b.Prod != nil && !*b.Prod {
			if _, prod := g.usedBy(name); len(prod) > 0 {
				return nil, server.Conflict("%s uses this server and is a production environment, so the server is production too.", prod[0])
			}
		}
		host, port := s.AppHost, s.AppPort
		if b.AppAddress != nil {
			host, port = s.AdminHost, s.AdminPort
			if *b.AppAddress != "" {
				if host, port, err = address(*b.AppAddress); err != nil {
					return nil, err
				}
			}
		}
		err = e.src.Change(func(p *shared.PGP) {
			for i := range p.Servers {
				if x := &p.Servers[i]; x.Name == name {
					if b.Prod != nil {
						x.Prod = b.Prod
					}
					if b.AppAddress != nil {
						x.AppHost, x.AppPort = host, port
					}
				}
			}
		})
		if err != nil {
			return nil, err
		}
		return state()
	})
	// Takes a server off the list; nothing happens on the server itself.
	h("DELETE /api/servers/{name}", internal, func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		g := e.src.guard()
		s, err := e.find(g, name)
		if err != nil {
			return nil, err
		}
		if envs, _ := g.usedBy(name); len(envs) > 0 {
			return nil, server.Conflict("%s uses this server. Change that in Settings first.", envs[0])
		}
		if err := e.src.Change(func(p *shared.PGP) {
			p.Servers = slices.DeleteFunc(p.Servers, func(x shared.Server) bool { return x.Name == name })
		}); err != nil {
			return nil, err
		}
		e.close(s)
		if e.jobs.Saved != nil {
			_ = e.jobs.Saved.Delete(saved.Key(name, s.AdminUser, s.AdminHost, s.AdminPort)) // locked: Settings lists it
		}
		return state()
	})

	h("GET /api/servers/{name}/databases", internal, func(r *http.Request) (any, error) {
		g := e.src.guard()
		s, err := e.find(g, r.PathValue("name"))
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		admin, version, err := e.session(ctx, g, s)
		if err != nil {
			return nil, err
		}
		defer admin.Close()
		list, err := e.databases(ctx, g, s, admin, version)
		if err != nil {
			return nil, err
		}
		return map[string]any{"state": e.state(), "list": list}, nil
	})
	type dbBody struct {
		Database string `json:"database"`
		User     string `json:"user"`
		Password string `json:"password"`
	}
	db := func(f func(r *http.Request, name string, b dbBody) (any, error)) func(r *http.Request) (any, error) {
		return func(r *http.Request) (any, error) {
			var b dbBody
			if err := server.Decode(r, &b); err != nil {
				return nil, err
			}
			return f(r, r.PathValue("name"), b)
		}
	}
	h("POST /api/servers/{name}/databases", internal, db(func(r *http.Request, name string, b dbBody) (any, error) {
		return e.create(r, name, b.Database)
	}))
	h("POST /api/servers/{name}/renew", internal, db(func(r *http.Request, name string, b dbBody) (any, error) {
		return e.renew(r, name, b.Database, b.User)
	}))
	h("POST /api/servers/{name}/try", internal, db(func(_ *http.Request, name string, b dbBody) (any, error) {
		return e.try(name, b.Database, b.User, b.Password)
	}))

	h("GET /api/vaults", internal, func(*http.Request) (any, error) { return e.vaults(), nil })
	h("POST /api/logins/{id}/vault", internal, func(r *http.Request) (any, error) {
		var b struct {
			Vault  string `json:"vault"`
			Name   string `json:"name"`
			Format string `json:"format"`
		}
		if err := server.Decode(r, &b); err != nil {
			return nil, err
		}
		return e.store(r, r.PathValue("id"), b.Vault, b.Name, b.Format)
	})
	h("DELETE /api/logins/{id}", internal, func(r *http.Request) (any, error) {
		e.forget(r.PathValue("id"))
		return map[string]bool{"ok": true}, nil
	})

	h("PUT /api/prod-confirmation", internal, func(r *http.Request) (any, error) {
		var b struct {
			On *bool `json:"on"`
		}
		if err := server.Decode(r, &b); err != nil {
			return nil, err
		}
		if b.On == nil {
			return nil, invalid("on is required.")
		}
		if !*b.On && r.Header.Get(ConfirmHeader) != "OFF" {
			return nil, server.Errf(http.StatusPreconditionRequired, "Turning the protection off has to be confirmed.")
		}
		if err := e.src.Change(func(p *shared.PGP) {
			p.ProdConfirmation = nil
			if !*b.On {
				p.ProdConfirmation = b.On
			}
		}); err != nil {
			return nil, err
		}
		return state()
	})
	h("PUT /api/service-list", internal, func(r *http.Request) (any, error) {
		var b struct {
			On *bool `json:"on"`
		}
		if err := server.Decode(r, &b); err != nil {
			return nil, err
		}
		if b.On == nil {
			return nil, invalid("on is required.")
		}
		if err := e.src.Change(func(p *shared.PGP) { p.ServiceList = b.On }); err != nil {
			return nil, err
		}
		return state()
	})
}
