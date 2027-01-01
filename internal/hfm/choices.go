package hfm

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// Settings is where hfm keeps what the user chose on the page: under helmfile: in palamar.yaml when that
// file exists, otherwise in hfm.yaml. Only the file in use counts, never a mix of both.
type Settings struct {
	shared *shared.Store
	own    *config.Live[Config]
}

// NewSettings reads and writes sh, or the file own (hfm.yaml) while sh does not exist. sh may be nil.
func NewSettings(sh *shared.Store, own string) *Settings {
	return &Settings{shared: sh, own: &config.Live[Config]{Path: own}}
}

func (s *Settings) file() string {
	if s.shared.Active() {
		return s.shared.File()
	}
	return s.own.Path
}

// read returns the settings as the file has them now. With an error nothing is known: no environment is a
// test one and the PROD confirmation is on.
func (s *Settings) read() (shared.Helmfile, error) {
	if s == nil {
		return shared.Helmfile{}, nil
	}
	if s.shared.Active() {
		c, err := s.shared.Load()
		if err != nil {
			return shared.Helmfile{}, err
		}
		return c.Helmfile, nil
	}
	c, _, err := s.own.Get()
	if err != nil {
		return shared.Helmfile{}, err
	}
	return c.Helmfile, nil
}

// save changes the file in use, unless it changed since base (the hash the page has).
func (s *Settings) save(base string, f func(*shared.Helmfile)) error {
	if s == nil {
		return conflict("These settings cannot be saved here.")
	}
	if _, err := s.read(); err != nil {
		return conflict("%s cannot be read, so nothing was saved. Fix the file first.", s.file())
	}
	if s.shared.Active() {
		err := s.shared.Update(base, func(c *shared.Config) error { f(&c.Helmfile); return nil })
		return asConflict(err)
	}
	c, _, err := s.own.Get()
	if err != nil {
		return err
	}
	c.Helmfile = c.Helmfile.Clone()
	f(&c.Helmfile)
	if err := c.Helmfile.Validate(); err != nil {
		return asConflict(err)
	}
	err = config.SaveYAML(s.own.Path, "# hfm settings. Written by the hfm page (the previous file is kept as hfm.yaml.bak).\n", c, base)
	s.own.Forget()
	if errors.Is(err, config.ErrChanged) {
		return conflict("%s changed since the page was loaded; reload the page and try again.", s.own.Path)
	}
	return err
}

func asConflict(err error) error {
	var inv *shared.Invalid
	if errors.As(err, &inv) {
		return server.Conflict("%s", inv.Msg)
	}
	return err
}

// public is what the page needs to save: the file, its hash and why it cannot be read, and what the Settings
// panel shows. hfm_yaml has what hfm.yaml says for the fields that are empty in palamar.yaml.
func (s *Settings) public() map[string]any {
	out := map[string]any{"file": "", "sha": "", "error": nil, "helmfile": "", "concurrency": 0, "hfm_yaml": nil}
	if s == nil {
		return out
	}
	var h shared.Helmfile
	_, sha, err := config.Raw(s.file())
	if err == nil {
		h, err = s.read()
	}
	out["file"], out["sha"], out["helmfile"], out["concurrency"] = s.file(), sha, h.File, h.Concurrency
	if own, _, err := s.own.Get(); err == nil && s.shared.Active() {
		out["hfm_yaml"] = map[string]any{"helmfile": own.File, "concurrency": own.Concurrency}
	}
	if err != nil {
		out["error"] = err.Error()
	}
	return out
}

// Choices are the answers to "test or production?", by environment.
type Choices struct {
	Envs map[string]shared.HelmfileEnv
	// Hints are the environments under test_envs, the list of earlier versions. They are only suggested.
	Hints []string
}

func (s *Settings) choices() Choices {
	h, err := s.read()
	if err != nil {
		return Choices{}
	}
	c := Choices{Envs: h.Environments, Hints: h.TestEnvs}
	if s != nil && s.shared.Active() {
		if own, _, err := s.own.Get(); err == nil {
			c.Hints = append(slices.Clone(c.Hints), own.TestEnvs...)
		}
	}
	return c
}

// prodConfirmation: an apply to production has to be confirmed by typing PROD. Only a readable file that
// says so turns it off.
func (s *Settings) prodConfirmation() bool {
	h, err := s.read()
	return err != nil || h.ProdConfirmation == nil || *h.ProdConfirmation
}

// What is known about an environment. Only markTest is a test environment; all others are production.
const (
	markTest  = "test"
	markProd  = "prod"
	markNew   = "new"   // not asked yet
	markMoved = "moved" // chosen for other kube contexts
)

// Mark is the answer for one environment as the page shows it.
type Mark struct {
	State string `json:"state"`
	// Was are the kube contexts the choice was made for, when they are not today's.
	Was []string `json:"was,omitempty"`
	// Suggest: something says it is a test environment: "helmfile" (tier: test) or "settings" (test_envs).
	Suggest string `json:"suggest,omitempty"`
}

// mark looks an environment up. A choice holds only for the kube contexts it was made for, so an
// environment that moves to another cluster is production until it is chosen again.
func (c Choices) mark(env string, contexts []string, tier bool) Mark {
	e, ok := c.Envs[env]
	if !ok {
		m := Mark{State: markNew}
		if tier {
			m.Suggest = "helmfile"
		} else if slices.Contains(c.Hints, env) {
			m.Suggest = "settings"
		}
		return m
	}
	was := slices.Sorted(slices.Values(e.Contexts))
	if !slices.Equal(was, contexts) {
		return Mark{State: markMoved, Was: was}
	}
	if e.Test {
		return Mark{State: markTest}
	}
	return Mark{State: markProd}
}

// choose saves the answers of the page. contexts are the ones the page showed.
func (s *HelmfileState) choose(base string, answers map[string]shared.HelmfileEnv) error {
	snap, err := s.Current()
	if err != nil {
		return err
	}
	for env, a := range answers {
		releases, ok := snap.Rendered[env]
		if !ok {
			return badRequest("Unknown environment: %s", env)
		}
		if !slices.Equal(slices.Sorted(slices.Values(a.Contexts)), contexts(releases)) {
			return conflict("%s goes to another cluster now. Look at the list again, then save.", env)
		}
	}
	return s.Settings.save(base, func(h *shared.Helmfile) {
		if h.Environments == nil {
			h.Environments = map[string]shared.HelmfileEnv{}
		}
		for env, a := range answers {
			h.Environments[env] = a
		}
		h.TestEnvs = slices.DeleteFunc(h.TestEnvs, func(env string) bool { _, ok := answers[env]; return ok })
	})
}

// setHelmfile saves the Settings panel: the Helmfile and how many diffs run at once, empty and 0 for none. A new
// path is used from the next Load on.
func (s *HelmfileState) setHelmfile(base, file string, concurrency int) error {
	if h, _ := s.Settings.read(); file != "" && file != h.File {
		path := config.ExpandHome(file)
		if !filepath.IsAbs(path) {
			return badRequest("Write the whole path of the Helmfile, such as ~/src/infra/helmfile.yaml.")
		}
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			return badRequest("There is no file at %s.", path)
		}
	}
	return s.Settings.save(base, func(h *shared.Helmfile) { h.File, h.Concurrency = file, concurrency })
}

// setProdConfirmation turns the typed confirmation on or off.
func (s *HelmfileState) setProdConfirmation(base string, on bool) error {
	return s.Settings.save(base, func(h *shared.Helmfile) {
		h.ProdConfirmation = nil
		if !on {
			off := false
			h.ProdConfirmation = &off
		}
	})
}
