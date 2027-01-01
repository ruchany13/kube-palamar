package pgp

import (
	"net/http"
	"sort"

	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// What is known about a server. Only markTest is a test server; all others are production.
const (
	markTest = "test"
	markProd = "prod"
	markNew  = "new" // not asked yet
	markEnv  = "env" // a production environment uses it
)

// guard is the settings as the file has them now. With an error nothing is known: every server is production
// and the protection is on.
type guard struct {
	view shared.PGPView
	err  error
}

func (s *Source) guard() guard {
	v, err := s.Load()
	return guard{v, err}
}

// protected: a change on a production server has to be confirmed by typing PROD. Only a readable file that
// says so turns it off.
func (g guard) protected() bool {
	return g.err != nil || g.view.ProdConfirmation == nil || *g.view.ProdConfirmation
}

// serviceList: the page shows products, environments and services.
func (g guard) serviceList() bool {
	if g.view.ServiceList != nil {
		return *g.view.ServiceList
	}
	for _, p := range g.view.Products {
		if len(p.Services()) > 0 {
			return true
		}
	}
	for _, s := range g.view.Servers {
		if len(s.Roles) > 0 {
			return true
		}
	}
	return false
}

// usedBy lists the environments a server is for, and the production ones among them.
func (g guard) usedBy(name string) (all, prod []string) {
	for _, p := range g.view.Products {
		for _, e := range p.Envs {
			uses := e.Postgres == name
			for _, s := range e.PostgresServers {
				uses = uses || s == name
			}
			if !uses {
				continue
			}
			all = append(all, p.Name+"/"+e.Name)
			if e.Prod || e.Name == "prod" {
				prod = append(prod, p.Name+"/"+e.Name)
			}
		}
	}
	sort.Strings(all)
	sort.Strings(prod)
	return all, prod
}

// mark says what a server is. One production environment is enough to make it production.
func (g guard) mark(name string) string {
	s, ok := g.view.Servers.Find(name)
	if g.err != nil || !ok {
		return markNew
	}
	if _, prod := g.usedBy(name); len(prod) > 0 {
		return markEnv
	}
	switch {
	case s.Prod == nil:
		return markNew
	case *s.Prod:
		return markProd
	}
	return markTest
}

// needsPROD reports whether a change on the server has to be confirmed by typing PROD.
func (g guard) needsPROD(name string) bool { return g.protected() && g.mark(name) != markTest }

// confirmed checks the header of a change on a server. word is what other than production servers ask for
// ("" asks nothing).
func (g guard) confirmed(r *http.Request, name, word string) error {
	got := r.Header.Get(ConfirmHeader)
	if g.needsPROD(name) {
		if got != "PROD" {
			return server.Errf(http.StatusPreconditionRequired, "%s is a production server: type PROD to confirm.", name)
		}
		return nil
	}
	if word != "" && got != word && got != "PROD" {
		return server.Errf(http.StatusPreconditionRequired, "This change has to be confirmed.")
	}
	return nil
}
