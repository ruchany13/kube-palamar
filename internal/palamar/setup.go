package palamar

import (
	"errors"
	"net/http"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// setupState is what the setup page shows: whether palamar.yaml still has to be created, and the tools with their
// command-line checks.
type setupState struct {
	Needed bool       `json:"needed"`
	Tools  []ToolInfo `json:"tools"`
	// Found are the earlier settings the new file takes over, nil when there are none; Error is why they cannot be read.
	Found *shared.Config `json:"found"`
	Error string         `json:"error,omitempty"`
}

// first is what a new palamar.yaml starts from: the tools' own files when they say anything, otherwise the earlier
// ops config, otherwise nothing (found=false). A file that cannot be read is an error, never an empty start.
func (set Settings) first() (c shared.Config, found bool, err error) {
	if set.Seed != nil {
		c, err = set.Seed()
		found = !empty(c)
	}
	if err == nil && !found {
		c, found, err = shared.ImportLegacy(set.legacy())
	}
	if err != nil {
		return shared.Config{}, false, server.Conflict("Your earlier settings cannot be read, so nothing was written. Correct or move the file, then try again. %v", err)
	}
	if !found {
		c = shared.Config{}
	}
	// A new file starts with the protection of production on.
	c.Keyvault.ProdConfirmation, c.Helmfile.ProdConfirmation = nil, nil
	return c, found, nil
}

// empty reports whether nothing would be written for c.
func empty(c shared.Config) bool {
	b, err := yaml.Marshal(c)
	return err == nil && string(b) == "{}\n"
}

// create writes palamar.yaml when there is none; tools are the ones to show (nil: those that are on by themselves).
// An existing file is left alone.
func (s *Server) create(tools []string) error {
	s.creating.Lock()
	defer s.creating.Unlock()
	if s.set.Store.Active() {
		return nil
	}
	c, _, err := s.set.first()
	if err != nil {
		return err
	}
	c.Tools = tools
	err = s.set.Store.Save(c, "")
	var inv *shared.Invalid
	if errors.As(err, &inv) {
		return server.BadRequest("%s", inv.Msg)
	}
	return err
}

func (s *Server) setupState() (any, error) {
	st := setupState{Needed: !s.set.Store.Active(), Tools: s.toolList()}
	if st.Needed {
		if c, found, err := s.set.first(); err != nil {
			st.Error = err.Error()
		} else if found {
			st.Found = &c
		}
	}
	return st, nil
}

func (s *Server) setupRoutes(mux *http.ServeMux) {
	mux.Handle("GET /_palamar/api/setup", server.Handler(500, func(*http.Request) (any, error) { return s.setupState() }))
	mux.Handle("POST /_palamar/api/setup", server.Handler(500, func(r *http.Request) (any, error) {
		var req struct {
			Tools []string `json:"tools"`
		}
		if err := server.Decode(r, &req); err != nil {
			return nil, err
		}
		if s.set.Store.Active() {
			return nil, server.Conflict("%s already exists; change the tools on the Settings page.", s.set.Store.File())
		}
		if len(req.Tools) == 0 {
			return nil, server.BadRequest("Pick at least one tool.")
		}
		known := s.names()
		if err := checkTools(req.Tools, known); err != nil {
			return nil, err
		}
		// In palamar's order, so the file reads the same whoever ticked the boxes first.
		tools := slices.DeleteFunc(known, func(name string) bool { return !slices.Contains(req.Tools, name) })
		if err := s.create(tools); err != nil {
			return nil, err
		}
		return s.setupState()
	}))
}
