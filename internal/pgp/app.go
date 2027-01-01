package pgp

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/pgp/saved"
)

// DefaultPort is pgp's port when neither pgp.yaml nor PGP_PORT sets one.
const DefaultPort = 8767

// Tool is pgp as the pgp binary and palamar run it.
type Tool struct {
	Source *Source
	Port   int
	Hosts  []string
}

// Setup reads pgp.yaml (or $PGP_CONFIG) and watches the shared file sh.
func Setup(sh *shared.Store) Tool {
	path := config.Path("pgp")
	if p := os.Getenv("PGP_CONFIG"); p != "" {
		path = config.ExpandHome(p)
	}
	src := NewSource(path, sh)
	cfg := src.OwnConfig()
	port := DefaultPort
	if cfg.Port != 0 {
		port = cfg.Port
	}
	if p, err := strconv.Atoi(os.Getenv("PGP_PORT")); err == nil && p > 0 {
		port = p
	}
	return Tool{Source: src, Port: port, Hosts: server.AllowedHosts("PGP_HOSTS", cfg.Hosts)}
}

// InUse reports whether pgp has settings: its own file exists, or the shared one has PostgreSQL servers or services.
// A shared file that cannot be read counts too, so a typing mistake does not make pgp disappear.
func (t Tool) InUse() bool {
	if t.Source.Own.Exists() {
		return true
	}
	c, err := t.Source.Shared.Load()
	if err != nil || !c.PGP.Empty() {
		return true
	}
	return slices.ContainsFunc(c.Products, func(p shared.Product) bool { return len(p.Services()) > 0 })
}

// Build creates the handler. Key Vault is reached only when the settings turn it on.
func (t Tool) Build(hosts []string) (http.Handler, error) {
	fmt.Printf("pgp config: %s\n", t.Source.File())
	if inv, err := t.Source.Inventory(); err != nil {
		fmt.Fprintf(os.Stderr, "pgp settings need attention (open ⚙ Settings): %v\n", err)
	} else {
		kv := "off"
		if inv.KeyVault {
			kv = "on"
		}
		services := 0
		for _, p := range inv.Products {
			services += len(p.Services)
		}
		fmt.Printf("pgp: %d products, %d servers, %d services, Key Vault %s\n", len(inv.Products), len(inv.Servers), services, kv)
	}
	jobs := NewManager(PGX{}, NewAzureVault(), filepath.Join(config.StateDir("pgp"), "jobs"))
	mode := t.Source.OwnConfig().PasswordStore
	if m := os.Getenv("PGP_PASSWORD_STORE"); m != "" {
		mode = m
	}
	st, err := saved.New(saved.Options{Mode: mode, Dir: config.StateDir("pgp")})
	if err != nil {
		fmt.Fprintf(os.Stderr, "pgp: saved passwords are off: %v\n", err)
	} else {
		jobs.Saved = st
	}
	return NewServer(t.Source, jobs, hosts), nil
}
