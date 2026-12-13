// Package pgp provisions database-per-service PostgreSQL roles and databases for the environments of
// one product, and hands the generated credentials to Key Vault (ESO naming) or, without Key Vault,
// shows them once in the UI.
package pgp

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

const (
	defaultAdminPort = 5432
	defaultAdminUser = "pgadmin"
	defaultSSLMode   = "require"
	defaultPoolSize  = 20
	otelRole         = "otel_reader"
)

// Env is an environment with every default filled in.
type Env struct {
	Name             string `json:"name"`
	Vault            string `json:"vault"`
	Prod             bool   `json:"prod"`
	AdminHost        string `json:"admin_host"`
	AdminPort        int    `json:"admin_port"`
	AdminUser        string `json:"admin_user"`
	AdminSecret      string `json:"admin_secret"`
	AdminPasswordEnv string `json:"admin_password_env"`
	AppHost          string `json:"app_host"`
	AppPort          int    `json:"app_port"`
	MigrationHost    string `json:"migration_host"`
	MigrationPort    int    `json:"migration_port"`
	OtelName         string `json:"otel_name"`
}

// Service is an inventory entry with its Key Vault scope resolved.
type Service struct {
	Role            string   `json:"role"`
	KVScope         string   `json:"kv_scope"`
	CellExtraScopes []string `json:"cell_extra_scopes"`
	Cells           bool     `json:"cells"`
}

// Inventory is everything a plan or a run needs, read fresh for every request.
type Inventory struct {
	Source   string    `json:"source"` // the settings file in use
	Shared   bool      `json:"shared"`
	Product  string    `json:"product"`
	KeyVault bool      `json:"key_vault"`
	SSLMode  string    `json:"sslmode"`
	PoolSize int       `json:"cell_pool_size"`
	Envs     []Env     `json:"envs"`
	Services []Service `json:"services"`
	Cells    []string  `json:"cells"`
}

// Env returns the environment called name.
func (inv *Inventory) Env(name string) (Env, bool) {
	for _, e := range inv.Envs {
		if e.Name == name {
			return e, true
		}
	}
	return Env{}, false
}

// Service finds a service by role or kv_scope.
func (inv *Inventory) Service(name string) (Service, bool) {
	for _, s := range inv.Services {
		if s.Role == name || s.KVScope == name {
			return s, true
		}
	}
	return Service{}, false
}

func (inv *Inventory) hasCell(c string) bool {
	for _, x := range inv.Cells {
		if x == c {
			return true
		}
	}
	return false
}

// CellDB is the role and database of a service in one cell: pos + pool-01 -> pos_pool01.
func CellDB(role, cell string) string { return role + "_" + strings.ReplaceAll(cell, "-", "") }

func or[T comparable](v, fallback T) T {
	var zero T
	if v == zero {
		return fallback
	}
	return v
}

func resolveEnv(e shared.Env) Env {
	pg := shared.Postgres{}
	if e.Postgres != nil {
		pg = *e.Postgres
	}
	adminPort := or(pg.AdminPort, defaultAdminPort)
	return Env{
		Name: e.Name, Vault: e.Vault, Prod: e.Prod || e.Name == "prod",
		AdminHost: pg.AdminHost, AdminPort: adminPort, AdminUser: or(pg.AdminUser, defaultAdminUser),
		AdminSecret:      or(pg.AdminSecret, "platform--postgresql--"+e.Name+"--admin--Password"),
		AdminPasswordEnv: pg.AdminPasswordEnv,
		AppHost:          pg.AppHost, AppPort: pg.AppPort,
		MigrationHost: or(pg.MigrationHost, pg.AdminHost), MigrationPort: or(pg.MigrationPort, adminPort),
		OtelName: or(pg.OtelName, e.Name),
	}
}

// servicesFile is the services.yaml layout of the earlier provision script.
type servicesFile struct {
	Cells    []string         `yaml:"cells"`
	Services []shared.Service `yaml:"services"`
}

// Resolve turns pgp's settings into an inventory: defaults filled in, the inventory files read and
// everything checked.
func Resolve(v shared.PGPView, source string, isShared bool) (*Inventory, error) {
	if err := shared.ValidatePGP(v.PGP); err != nil {
		return nil, err
	}
	if v.Product == "" {
		return nil, fmt.Errorf("No product is set: open Settings and enter the app name used in secret names (`<app>-<env>--`).")
	}
	if err := shared.ValidateEnvs(v.Product, v.Envs); err != nil {
		return nil, err
	}
	inv := &Inventory{Source: source, Shared: isShared, Product: v.Product, KeyVault: v.KeyVault,
		SSLMode: or(v.SSLMode, defaultSSLMode), PoolSize: or(v.CellPoolSize, defaultPoolSize), Cells: v.Cells}
	for _, e := range v.Envs {
		if e.Postgres == nil {
			continue
		}
		if v.KeyVault && e.Vault == "" {
			return nil, fmt.Errorf("%s: Key Vault is on, so the environment needs a vault.", e.Name)
		}
		inv.Envs = append(inv.Envs, resolveEnv(e))
	}
	services := v.Services
	if v.ServicesFile != "" {
		var f servicesFile
		path := config.ExpandHome(v.ServicesFile)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("services_file: %w", err)
		}
		if err := yaml.Unmarshal(data, &f); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		services, inv.Cells = f.Services, f.Cells
		if err := shared.ValidatePGP(shared.PGP{Services: services, Cells: inv.Cells}); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	for _, s := range services {
		inv.Services = append(inv.Services, Service{Role: s.Role, KVScope: s.Scope(), Cells: s.Cells,
			CellExtraScopes: append([]string{}, s.CellExtraScopes...)})
	}
	if v.CellsFile != "" {
		path := config.ExpandHome(v.CellsFile)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("cells_file: %w", err)
		}
		var f struct {
			Cells []string `json:"cells"`
		}
		if err := json.Unmarshal(data, &f); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for _, name := range f.Cells {
			found := false
			for i := range inv.Services {
				if inv.Services[i].Role == name || inv.Services[i].KVScope == name {
					inv.Services[i].Cells, found = true, true
				}
			}
			if !found {
				return nil, fmt.Errorf("%s: %q is not a service (role or kv_scope).", path, name)
			}
		}
	}
	for _, s := range inv.Services {
		if s.Cells && len(inv.Cells) == 0 {
			return nil, fmt.Errorf("%s is a cell service but no cells are listed.", s.Role)
		}
	}
	if inv.Envs == nil {
		inv.Envs = []Env{}
	}
	if inv.Services == nil {
		inv.Services = []Service{}
	}
	if inv.Cells == nil {
		inv.Cells = []string{}
	}
	return inv, nil
}

// Secret is a Key Vault secret pgp writes.
type Secret struct {
	Service string  `json:"service"`
	Cell    *string `json:"cell"`
	Kind    string  `json:"kind"`
	Name    string  `json:"name"`
	DB      string  `json:"db"`
}

// OtelSecret is the name of the otel_reader password secret.
func OtelSecret(e Env) string { return "platform--otel--postgres--" + e.OtelName + "--password" }

func (inv *Inventory) connName(env, scope, kind string) string {
	name, err := eso.AppSecret(inv.Product, env, scope, "ConnectionStrings--"+kind)
	if err != nil {
		return inv.Product + "-" + env + "--" + scope + "--ConnectionStrings--" + kind
	}
	return name
}

// ExpectedSecrets lists every secret a full run writes for env, grouped by service and cell.
func (inv *Inventory) ExpectedSecrets(e Env) []Secret {
	rows := []Secret{{Service: otelRole, Kind: "otel", Name: OtelSecret(e), DB: otelRole}}
	for _, s := range inv.Services {
		if !s.Cells {
			rows = append(rows, Secret{Service: s.Role, Kind: "DefaultConnection", Name: inv.connName(e.Name, s.KVScope, "DefaultConnection"), DB: s.Role})
			continue
		}
		for _, c := range inv.Cells {
			c := c
			db := CellDB(s.Role, c)
			rows = append(rows,
				Secret{Service: s.Role, Cell: &c, Kind: "Cells", Name: inv.connName(e.Name, s.KVScope, "Cells--"+c), DB: db},
				Secret{Service: s.Role, Cell: &c, Kind: "CellMigrations", Name: inv.connName(e.Name, s.KVScope, "CellMigrations--"+c), DB: db})
			for _, x := range s.CellExtraScopes {
				rows = append(rows, Secret{Service: s.Role, Cell: &c, Kind: "Cells (" + x + ")", Name: inv.connName(e.Name, x, "Cells--"+c), DB: db})
			}
		}
	}
	return rows
}
