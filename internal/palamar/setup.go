package palamar

import (
	"errors"
	"net/http"
	"os"
	"slices"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// setupState is what the setup page shows: whether palamar.yaml still has to be created, the tools with
// their command-line checks, and what the file can start from.
type setupState struct {
	Needed bool       `json:"needed"`
	File   string     `json:"file"`
	Tools  []ToolInfo `json:"tools"`
	// Seed is what the tools' own files (kvm.yaml, pgp.yaml, hfm.yaml) give; SeedError why they could not be read.
	Seed       *shared.Config `json:"seed,omitempty"`
	SeedError  string         `json:"seed_error,omitempty"`
	LegacyPath string         `json:"legacy_path"`
	Legacy     bool           `json:"legacy"`
}

// setupRequest creates palamar.yaml: the tools to show, what to start from (tools: the tools' own files,
// legacy: the earlier ops config, empty: nothing), hfm's Helmfile, and whether kvm reads secret names by the
// naming settings (nil: as what it starts from does).
type setupRequest struct {
	Tools     []string `json:"tools"`
	Start     string   `json:"start"`
	Helmfile  string   `json:"helmfile"`
	UseNaming *bool    `json:"use_naming"`
}

func (s *Server) setupState(set Settings) setupState {
	st := setupState{Needed: !set.Store.Active(), File: set.Store.File(), Tools: s.toolList(), LegacyPath: set.legacy()}
	if !st.Needed {
		return st
	}
	if set.Seed != nil {
		if c, err := set.Seed(); err != nil {
			st.SeedError = err.Error()
		} else {
			st.Seed = &c
		}
	}
	_, err := os.Stat(config.ExpandHome(st.LegacyPath))
	st.Legacy = err == nil
	return st
}

func (s *Server) setupRoutes(mux *http.ServeMux, set Settings) {
	mux.Handle("GET /_palamar/api/setup", server.Handler(500, func(*http.Request) (any, error) { return s.setupState(set), nil }))
	mux.Handle("POST /_palamar/api/setup", server.Handler(500, func(r *http.Request) (any, error) {
		var req setupRequest
		if err := server.Decode(r, &req); err != nil {
			return nil, err
		}
		if set.Store.Active() {
			return nil, server.Conflict("%s already exists; change the tools on the Settings page.", set.Store.File())
		}
		known := s.names()
		if len(req.Tools) == 0 {
			return nil, server.BadRequest("Pick at least one tool.")
		}
		if err := checkTools(req.Tools, known); err != nil {
			return nil, err
		}
		var c shared.Config
		switch req.Start {
		case "tools":
			if set.Seed != nil {
				var err error
				if c, err = set.Seed(); err != nil {
					return nil, server.BadRequest("The tools' own files: %v", err)
				}
			}
		case "legacy":
			lc, found, err := shared.ImportLegacy(set.legacy())
			if err != nil {
				return nil, server.BadRequest("%s: %v", set.legacy(), err)
			}
			if !found {
				return nil, server.NotFound("%s does not exist.", config.ExpandHome(set.legacy()))
			}
			c = lc
		case "empty", "":
		default:
			return nil, server.BadRequest("start must be tools, legacy or empty.")
		}
		// In palamar's order, so the file reads the same whoever ticked the boxes first.
		c.Tools = nil
		for _, name := range known {
			if slices.Contains(req.Tools, name) {
				c.Tools = append(c.Tools, name)
			}
		}
		if req.Helmfile != "" {
			c.Helmfile.File = req.Helmfile
		}
		if req.UseNaming != nil {
			c.Keyvault.UseNaming = req.UseNaming
		}
		if err := set.Store.Save(c, ""); err != nil {
			var inv *shared.Invalid
			if errors.As(err, &inv) {
				return nil, server.BadRequest("%s", inv.Msg)
			}
			return nil, err
		}
		return s.setupState(set), nil
	}))
}
