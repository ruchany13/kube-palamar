package kvm

import (
	"strings"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
)

// What is known about a vault. Only markTest is a test vault; the others are production.
const (
	markTest = "test"
	markProd = "prod"
	markNew  = "new" // not chosen yet
)

// Mark is the answer to "test or production?" for a vault, as the page shows it.
type Mark struct {
	State string `json:"state"`
	// Suggest is what the page ticks before the first answer. It decides nothing.
	Suggest string `json:"suggest,omitempty"`
	// Env is the production environment that fixes the answer (shop/prod), from palamar.yaml.
	Env string `json:"env,omitempty"`
}

// mark looks a vault up in the settings. Production wins when they say both.
func (c Config) mark(vault string) Mark {
	switch {
	case c.ProdEnvs[vault] != "":
		return Mark{State: markProd, Env: c.ProdEnvs[vault]}
	case contains(c.ProdVaults, vault):
		return Mark{State: markProd}
	case contains(c.NonProdVaults, vault):
		return Mark{State: markTest}
	}
	return Mark{State: markNew}
}

// suggest guesses the answer: test when the vault's name or an environment of the settings says so and
// nothing points to production.
func (c Config) suggest(vault string, names []string) string {
	conv, err := c.Naming.Resolve()
	if err != nil || looksProd(conv, vault, names) {
		return markProd
	}
	if nonProdRE.MatchString(strings.ToLower(vault)) {
		return markTest
	}
	found := false
	for _, a := range c.Apps {
		for _, e := range a.Envs {
			if e.Vault == vault {
				if isProdEnv(e.Env) {
					return markProd
				}
				found = true
			}
		}
	}
	if found {
		return markTest
	}
	return markProd
}

func isProdEnv(env string) bool {
	env = strings.ToLower(env)
	return strings.HasPrefix(env, "prod") || env == "prd"
}

// looksProd: the vault's name, or a secret in it, says production.
func looksProd(conv eso.Convention, vault string, names []string) bool {
	if strings.Contains(strings.ToLower(vault), "prod") {
		return true
	}
	for _, n := range names {
		if prodNameRE.MatchString(n) || isProdEnv(conv.Parse(n).Env) {
			return true
		}
	}
	return false
}
