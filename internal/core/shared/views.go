package shared

import (
	"os"
	"slices"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/eso"
)

// Each tool sees its part of the shared file as a view, and its Settings page writes the view back.

// AppVault is one env -> vault entry of kvm's mapping.
type AppVault struct {
	Env   string `json:"env"`
	Vault string `json:"vault"`
}

// KVMApp is a product as kvm sees it.
type KVMApp struct {
	Name string
	Envs []AppVault
}

// KVMView is kvm's part: apps (product -> env -> vault), production guards, kube contexts and the naming.
type KVMView struct {
	Apps          []KVMApp
	ProdVaults    []string
	NonProdVaults []string
	KubeContexts  map[string]string
	Naming        *eso.Naming // nil: no section; ApplyKVM then leaves the file's alone
	Features      Features    // the same for what is nil in it
	// ProdEnvs names the production environment of a vault (shop/prod); ApplyKVM leaves the flags alone, see ClearProd and SetProd.
	ProdEnvs map[string]string
	// PGPEnvs names all production environments of a vault in which pgp goes by the flag too (shop/prod, crm/prod).
	PGPEnvs map[string]string
}

// envContexts maps a vault to the kube context of its environments when they agree on exactly one.
func (c Config) envContexts() map[string]string {
	sets := map[string]map[string]bool{}
	for _, p := range c.Products {
		for _, e := range p.Envs {
			if e.Vault != "" && e.KubeContext != "" {
				if sets[e.Vault] == nil {
					sets[e.Vault] = map[string]bool{}
				}
				sets[e.Vault][e.KubeContext] = true
			}
		}
	}
	out := map[string]string{}
	for v, set := range sets {
		if len(set) == 1 {
			for ctx := range set {
				out[v] = ctx
			}
		}
	}
	return out
}

// prodEnvs maps the vaults of production environments to the first such environment; vaults is in file order.
func (c Config) prodEnvs() (vaults []string, envs map[string]string) {
	envs = map[string]string{}
	for _, p := range c.Products {
		for _, e := range p.Envs {
			if e.Prod && e.Vault != "" && envs[e.Vault] == "" {
				vaults, envs[e.Vault] = append(vaults, e.Vault), p.Name+"/"+e.Name
			}
		}
	}
	return vaults, envs
}

// pgpEnvs maps a vault to its production environments in which pgp works: it is on, and the environment has a
// PostgreSQL server or the product has services.
func (c Config) pgpEnvs() map[string]string {
	out := map[string]string{}
	for _, p := range c.Products {
		for _, e := range p.Envs {
			if e.Prod && e.Vault != "" && c.ToolOn("pgp") && (e.Postgres != "" || len(e.PostgresServers) > 0 || len(p.Services()) > 0) {
				if out[e.Vault] != "" {
					out[e.Vault] += ", "
				}
				out[e.Vault] += p.Name + "/" + e.Name
			}
		}
	}
	return out
}

// ClearProd takes the production flag off the environments that have one of vaults, and had it in was too: an
// environment that only now moves to a test vault stays production.
func (c *Config) ClearProd(vaults []string, was Products) {
	for _, p := range c.Products {
		old, _ := was.Find(p.Name)
		for i := range p.Envs {
			if before, ok := old.Envs.Find(p.Envs[i].Name); ok && before.Vault == p.Envs[i].Vault && contains(vaults, before.Vault) {
				p.Envs[i].Prod = false
			}
		}
	}
}

// SetProd gives the production flag to every environment that has one of vaults: pgp then asks too, and choosing Test
// and then Prod again loses nothing. What the flags say is not repeated in the list of production vaults.
func (c *Config) SetProd(vaults []string) {
	for _, p := range c.Products {
		for i := range p.Envs {
			p.Envs[i].Prod = p.Envs[i].Prod || contains(vaults, p.Envs[i].Vault)
		}
	}
	_, envs := c.prodEnvs()
	c.Keyvault.ProdVaults = slices.DeleteFunc(c.Keyvault.ProdVaults, func(v string) bool { return envs[v] != "" && contains(vaults, v) })
}

// KVM derives kvm's settings: vaults of prod environments are production vaults, and a vault whose
// environments name one kube context gets it (a vault read from several is left to kvm's discovery).
func (c Config) KVM() KVMView {
	v := KVMView{ProdVaults: append([]string{}, c.Keyvault.ProdVaults...), KubeContexts: c.envContexts(),
		Naming: c.Naming.Clone(), Features: c.Keyvault.Features.Clone()}
	for _, p := range c.Products {
		app := KVMApp{Name: p.Name}
		for _, e := range p.Envs {
			if e.Vault != "" {
				app.Envs = append(app.Envs, AppVault{Env: e.Name, Vault: e.Vault})
			}
		}
		if len(app.Envs) > 0 {
			v.Apps = append(v.Apps, app)
		}
	}
	vaults, envs := c.prodEnvs()
	v.ProdEnvs, v.PGPEnvs = envs, c.pgpEnvs()
	for _, vault := range vaults {
		if !contains(v.ProdVaults, vault) {
			v.ProdVaults = append(v.ProdVaults, vault)
		}
	}
	for k, ctx := range c.Keyvault.KubeContexts {
		v.KubeContexts[k] = ctx
	}
	for _, vault := range c.Keyvault.NonProdVaults {
		if !contains(v.ProdVaults, vault) {
			v.NonProdVaults = append(v.NonProdVaults, vault)
		}
	}
	return v
}

// ApplyKVM writes kvm's settings back: env vaults are set or cleared, kube contexts that kvm's page removed are
// cleared on the environments (their prod flags never are), and only what the environments do not already
// say is kept in the keyvault section. Other fields (namespace, postgres) are left alone.
func (c *Config) ApplyKVM(v KVMView) {
	if v.Naming != nil {
		c.Naming = v.Naming.Clone()
	}
	c.Keyvault.Features = v.Features.Or(c.Keyvault.Features)
	want := map[string]map[string]string{}
	for _, a := range v.Apps {
		want[a.Name] = map[string]string{}
		for _, e := range a.Envs {
			want[a.Name][e.Env] = e.Vault
		}
	}
	for i := range c.Products {
		for j := range c.Products[i].Envs {
			e := &c.Products[i].Envs[j]
			if _, ok := want[c.Products[i].Name][e.Name]; !ok {
				e.Vault = ""
			}
		}
	}
	// Products and envs in kvm's order first, the others after.
	var ordered Products
	for _, a := range v.Apps {
		p := c.product(a.Name)
		for _, e := range a.Envs {
			p.env(e.Env).Vault = e.Vault
		}
		var envs Envs
		for _, e := range a.Envs {
			env, _ := p.Envs.Find(e.Env)
			envs = append(envs, env)
		}
		for _, e := range p.Envs {
			if _, ok := want[a.Name][e.Name]; !ok {
				envs = append(envs, e)
			}
		}
		ordered = append(ordered, Product{Name: a.Name, Envs: envs, PGP: p.PGP})
	}
	for _, p := range c.Products {
		if _, ok := want[p.Name]; !ok {
			ordered = append(ordered, p)
		}
	}
	c.Products = ordered

	derivedCtx := c.envContexts()
	for i := range c.Products {
		for j := range c.Products[i].Envs {
			e := &c.Products[i].Envs[j]
			if ctx, ok := derivedCtx[e.Vault]; ok && e.KubeContext == ctx {
				if _, kept := v.KubeContexts[e.Vault]; !kept {
					e.KubeContext = ""
				}
			}
		}
	}
	envProd, _ := c.prodEnvs()
	c.Keyvault.ProdVaults = nil
	for _, vault := range v.ProdVaults {
		if !contains(envProd, vault) {
			c.Keyvault.ProdVaults = append(c.Keyvault.ProdVaults, vault)
		}
	}
	c.Keyvault.NonProdVaults = append([]string(nil), v.NonProdVaults...)
	derivedCtx = c.envContexts()
	c.Keyvault.KubeContexts = map[string]string{}
	for vault, ctx := range v.KubeContexts {
		if derivedCtx[vault] != ctx {
			c.Keyvault.KubeContexts[vault] = ctx
		}
	}
	c.prune()
}

// PGPView is pgp's part: its section plus every product with what pgp reads of it (environments with
// their vault, prod flag and servers, and the product's services).
type PGPView struct {
	PGP
	Products Products `json:"products"`
	// Naming is how the secret names are read and built; pgp does not edit it, so ApplyPGP leaves the file's.
	Naming *eso.Naming `json:"-"`
}

// PGPView returns pgp's part of the file.
func (c Config) PGPView() PGPView {
	cc := Clone(c)
	v := PGPView{PGP: cc.PGP, Products: Products{}, Naming: cc.Naming}
	for _, p := range cc.Products {
		np := Product{Name: p.Name, PGP: p.PGP, Envs: Envs{}}
		for _, e := range p.Envs {
			np.Envs = append(np.Envs, Env{Name: e.Name, Vault: e.Vault, Prod: e.Prod, Postgres: e.Postgres, PostgresServers: e.PostgresServers})
		}
		v.Products = append(v.Products, np)
	}
	return v
}

// Config is the view as a file of its own (pgp.yaml without the shared file).
func (v PGPView) Config() Config { return Config{PGP: v.PGP, Products: v.Products, Naming: v.Naming} }

// ApplyPGP writes pgp's part back. Vault and prod of the listed environments are set (they are shared
// with kvm); environments and products left out lose only their PostgreSQL servers and services.
func (c *Config) ApplyPGP(v PGPView) error {
	v = Clone(v.Config()).PGPView()
	c.PGP = v.PGP
	listed := map[string]map[string]bool{}
	for _, vp := range v.Products {
		if vp.Name == "" {
			return invalid("A product needs a name.")
		}
		listed[vp.Name] = map[string]bool{}
		p := c.product(vp.Name)
		p.PGP = vp.PGP
		for _, ve := range vp.Envs {
			listed[vp.Name][ve.Name] = true
			e := p.env(ve.Name)
			e.Vault, e.Prod, e.Postgres, e.PostgresServers = ve.Vault, ve.Prod, ve.Postgres, ve.PostgresServers
		}
	}
	for i := range c.Products {
		p := &c.Products[i]
		if listed[p.Name] == nil {
			p.PGP = nil
		}
		for j := range p.Envs {
			if !listed[p.Name][p.Envs[j].Name] {
				p.Envs[j].Postgres, p.Envs[j].PostgresServers = "", nil
			}
		}
	}
	c.prune()
	return nil
}

// LegacyPath is the settings file of the earlier Python tools (opskit / ops-portal).
func LegacyPath() string {
	if p := os.Getenv("OPS_CONFIG"); p != "" {
		return config.ExpandHome(p)
	}
	return config.ExpandHome("~/.config/ops/config.yaml")
}

// ImportLegacy reads the earlier tools' settings. Their layout is this file's before pgp had servers
// (products -> environments with vault, kube_context, namespace, prod and postgres; keyvault; helmfile;
// pgp.product), so it is upgraded like an old palamar.yaml; the page shows it for review and nothing is
// written until it is saved.
func ImportLegacy(path string) (Config, bool, error) {
	var c Config
	found, err := config.LoadFile(path, &c)
	if err != nil {
		return Config{}, true, invalid("%v", err)
	}
	c.Port, c.Hosts = 0, nil
	c.Keyvault.Features = c.Keyvault.Features.Or(Features{UseNaming: Bool(true)}) // those tools had nothing else
	return c, found, nil
}
