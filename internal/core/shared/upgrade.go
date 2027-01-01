package shared

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/ruchany13/kube-palamar/internal/core/config"
	"github.com/ruchany13/kube-palamar/internal/core/eso"
)

// Files written before pgp had servers kept a PostgreSQL server inside each environment and one product's
// services (with global cells) under pgp. They are read by upgrading them: every environment's postgres
// becomes a server named <product>-<env>, otel_reader becomes the "monitoring" server role, and cell
// services the "cells" layout, so every role, database and secret name stays what it was. services_file
// and cells_file are read once, here, and their contents written inline on the next save.

type legacyPostgres struct {
	AdminHost        string `yaml:"admin_host"`
	AdminPort        int    `yaml:"admin_port"`
	AdminUser        string `yaml:"admin_user"`
	AdminSecret      string `yaml:"admin_secret"`
	AdminPasswordEnv string `yaml:"admin_password_env"`
	AppHost          string `yaml:"app_host"`
	AppPort          int    `yaml:"app_port"`
	MigrationHost    string `yaml:"migration_host"`
	MigrationPort    int    `yaml:"migration_port"`
	OtelName         string `yaml:"otel_name"`
}

type legacyEnv struct {
	Name        string          `yaml:"-"`
	Vault       string          `yaml:"vault"`
	KubeContext string          `yaml:"kube_context"`
	Namespace   string          `yaml:"namespace"`
	Prod        bool            `yaml:"prod"`
	Postgres    *legacyPostgres `yaml:"postgres"`
}

func (e *legacyEnv) setName(n string) { e.Name = n }

type legacyService struct {
	Role            string   `yaml:"role"`
	KVScope         string   `yaml:"kv_scope"`
	CellExtraScopes []string `yaml:"cell_extra_scopes"`
	Cells           bool     `yaml:"cells"`
}

type legacyPGP struct {
	Product      string          `yaml:"product"`
	KeyVault     bool            `yaml:"key_vault"`
	SSLMode      string          `yaml:"sslmode"`
	CellPoolSize int             `yaml:"cell_pool_size"`
	Services     []legacyService `yaml:"services"`
	Cells        []string        `yaml:"cells"`
	ServicesFile string          `yaml:"services_file"`
	CellsFile    string          `yaml:"cells_file"`
}

type legacyProduct struct {
	Name string
	Envs []legacyEnv
}

func (p *legacyProduct) setName(n string) { p.Name = n }

func (p *legacyProduct) UnmarshalYAML(n *yaml.Node) error {
	var body struct {
		Environments yaml.Node `yaml:"environments"`
	}
	if err := n.Decode(&body); err != nil {
		return err
	}
	if body.Environments.Kind == 0 {
		return nil
	}
	envs, err := decodeNamed[legacyEnv](&body.Environments, "environments")
	p.Envs = envs
	return err
}

// mapping returns the value of key in a mapping node.
func mapping(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

var legacyPGPKeys = []string{"product", "services", "cells", "services_file", "cells_file", "cell_pool_size"}

// isLegacy reports whether a palamar.yaml node is in the old layout.
func isLegacy(n *yaml.Node) bool {
	if pg := mapping(n, "pgp"); pg != nil {
		for _, k := range legacyPGPKeys {
			if mapping(pg, k) != nil {
				return true
			}
		}
	}
	if ps := mapping(n, "products"); ps != nil && ps.Kind == yaml.MappingNode {
		for i := 1; i < len(ps.Content); i += 2 {
			if envs := mapping(ps.Content[i], "environments"); envs != nil && envs.Kind == yaml.MappingNode {
				for j := 1; j < len(envs.Content); j += 2 {
					if pg := mapping(envs.Content[j], "postgres"); pg != nil && pg.Kind == yaml.MappingNode {
						return true
					}
				}
			}
		}
	}
	return false
}

// UnmarshalYAML reads palamar.yaml, upgrading the old layout.
func (c *Config) UnmarshalYAML(n *yaml.Node) error {
	type plain Config
	defer func() { c.Naming = EarlierNaming(c.Naming, c.Keyvault.Features) }()
	if !isLegacy(n) {
		return n.Decode((*plain)(c))
	}
	var old struct {
		Port     int         `yaml:"port"`
		Hosts    []string    `yaml:"hosts"`
		Tools    []string    `yaml:"tools"`
		Products yaml.Node   `yaml:"products"`
		Naming   *eso.Naming `yaml:"naming"`
		Keyvault Keyvault    `yaml:"keyvault"`
		Helmfile Helmfile    `yaml:"helmfile"`
		PGP      legacyPGP   `yaml:"pgp"`
	}
	if err := n.Decode(&old); err != nil {
		return err
	}
	var products []legacyProduct
	if old.Products.Kind != 0 {
		var err error
		if products, err = decodeNamed[legacyProduct](&old.Products, "products"); err != nil {
			return err
		}
	}
	up, err := upgrade(products, old.PGP)
	if err != nil {
		return err
	}
	up.Port, up.Hosts, up.Tools, up.Keyvault, up.Helmfile = old.Port, old.Hosts, old.Tools, old.Keyvault, old.Helmfile
	up.Naming = old.Naming
	*c = up
	return nil
}

// LegacyPGPFile upgrades an old pgp.yaml (product, services and environments at the top). ok is false
// when n is not one.
func LegacyPGPFile(n *yaml.Node) (Config, bool, error) {
	if mapping(n, "environments") == nil && mapping(n, "product") == nil && mapping(n, "services") == nil &&
		mapping(n, "services_file") == nil && mapping(n, "cells") == nil {
		return Config{}, false, nil
	}
	var old legacyPGP
	if err := n.Decode(&old); err != nil {
		return Config{}, true, err
	}
	p := legacyProduct{Name: old.Product}
	if envs := mapping(n, "environments"); envs != nil {
		list, err := decodeNamed[legacyEnv](envs, "environments")
		if err != nil {
			return Config{}, true, err
		}
		p.Envs = list
	}
	if p.Name == "" {
		if len(p.Envs) == 0 && len(old.Services) == 0 && old.ServicesFile == "" {
			c, err := upgrade(nil, old)
			return c, true, err
		}
		return Config{}, true, fmt.Errorf("pgp.yaml has no product: add `product: <app>` (the <app> of <app>-<env>-- secret names)")
	}
	c, err := upgrade([]legacyProduct{p}, old)
	return c, true, err
}

// MonitoringRole is otel_reader as pgp made it before server roles existed.
func MonitoringRole() ServerRole {
	return ServerRole{Name: "monitoring", Role: "otel_reader", Secret: "platform--otel--postgres--{server}--password",
		ServerGrants: []string{"pg_monitor"},
		Settings:     map[string]string{"statement_timeout": "30s", "idle_in_transaction_session_timeout": "1min"},
		Databases:    []string{AllDatabases}, DBPrivileges: []string{"connect"}}
}

// CellsLayout is the cell layout pgp had built in, with instances.
func CellsLayout(instances []string) Layout {
	return Layout{Name: "cells", Instances: instances, DB: "{role}_{instance:nodash}", Secrets: []LayoutSecret{
		{Key: "Cells--{instance}", Host: "app", Format: "npgsql-pool", Primary: true},
		{Key: "CellMigrations--{instance}", Host: "migration", Format: "npgsql-pool"},
	}}
}

func upgrade(products []legacyProduct, old legacyPGP) (Config, error) {
	c := Config{PGP: PGP{KeyVault: old.KeyVault, SSLMode: old.SSLMode, PoolSize: old.CellPoolSize}}
	pgProduct := old.Product
	for _, p := range products {
		np := Product{Name: p.Name}
		for _, e := range p.Envs {
			ne := Env{Name: e.Name, Vault: e.Vault, KubeContext: e.KubeContext, Namespace: e.Namespace, Prod: e.Prod}
			if pg := e.Postgres; pg != nil {
				if pgProduct == "" {
					pgProduct = p.Name
				}
				ne.Prod = ne.Prod || e.Name == "prod"
				name := p.Name + "-" + e.Name
				otel := pg.OtelName
				if otel == "" {
					otel = e.Name
				}
				c.PGP.Servers = append(c.PGP.Servers, Server{Name: name,
					AdminHost: pg.AdminHost, AdminPort: pg.AdminPort, AdminUser: pg.AdminUser,
					AdminSecret: or(pg.AdminSecret, "platform--postgresql--"+e.Name+"--admin--Password"), AdminPasswordEnv: pg.AdminPasswordEnv,
					AppHost: pg.AppHost, AppPort: pg.AppPort, MigrationHost: pg.MigrationHost, MigrationPort: pg.MigrationPort,
					Roles: RoleRefs{{Name: "monitoring", Secret: "platform--otel--postgres--" + otel + "--password"}}})
				ne.Postgres = name
			}
			np.Envs = append(np.Envs, ne)
		}
		c.Products = append(c.Products, np)
	}
	if len(c.PGP.Servers) > 0 {
		c.PGP.ServerRoles = ServerRoles{MonitoringRole()}
	}
	services, cells, err := readLegacyServices(old.Services, old.Cells, old.ServicesFile, old.CellsFile)
	if err != nil {
		return Config{}, fmt.Errorf("upgrading pgp's settings: %w", err)
	}
	if len(services) == 0 {
		return c, nil
	}
	if pgProduct == "" {
		return Config{}, fmt.Errorf("upgrading pgp's settings: there are services but no product: add `product: <app>` under pgp")
	}
	pp := &ProductPGP{}
	anyCell := false
	for _, s := range services {
		ns := Service{Role: s.Role, KVScope: s.KVScope}
		if s.Cells {
			ns.Layout, ns.ExtraScopes, anyCell = "cells", append([]string(nil), s.CellExtraScopes...), true
		}
		pp.Services = append(pp.Services, ns)
	}
	if anyCell {
		c.PGP.Layouts = Layouts{CellsLayout(append([]string(nil), cells...))}
	}
	c.product(pgProduct).PGP = pp
	return c, nil
}

// readLegacyServices reads the old inventory: inline services, or a services.yaml ({cells, services}),
// with a migration-overrides JSON ({"cells": [role or kv_scope, ...]}) marking cell services.
func readLegacyServices(services []legacyService, cells []string, servicesFile, cellsFile string) ([]legacyService, []string, error) {
	services = append([]legacyService(nil), services...)
	if servicesFile != "" {
		var f struct {
			Cells    []string        `yaml:"cells"`
			Services []legacyService `yaml:"services"`
		}
		path := config.ExpandHome(servicesFile)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, fmt.Errorf("services_file: %w", err)
		}
		if err := yaml.Unmarshal(data, &f); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", path, err)
		}
		services, cells = f.Services, f.Cells
	}
	if cellsFile != "" {
		path := config.ExpandHome(cellsFile)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, fmt.Errorf("cells_file: %w", err)
		}
		var f struct {
			Cells []string `json:"cells"`
		}
		if err := json.Unmarshal(data, &f); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", path, err)
		}
		for _, name := range f.Cells {
			found := false
			for i := range services {
				s := Service{Role: services[i].Role, KVScope: services[i].KVScope}
				if s.Role == name || s.Scope() == name {
					services[i].Cells, found = true, true
				}
			}
			if !found {
				return nil, nil, fmt.Errorf("%s: %q is not a service (role or kv_scope)", path, name)
			}
		}
	}
	return services, cells, nil
}

// ImportServices reads services from the files the earlier layout pointed at, for the Settings page:
// cell services get layout (the name of a layout with the cells as instances).
func ImportServices(servicesFile, cellsFile, layout string) ([]Service, []string, error) {
	if servicesFile == "" {
		return nil, nil, invalid("Give the services.yaml to read.")
	}
	for _, f := range []string{servicesFile, cellsFile} {
		if strings.ContainsAny(f, "\n\r") {
			return nil, nil, invalid("File paths must be one line.")
		}
	}
	old, cells, err := readLegacyServices(nil, nil, servicesFile, cellsFile)
	if err != nil {
		return nil, nil, invalid("%v", err)
	}
	var out []Service
	for _, s := range old {
		ns := Service{Role: s.Role, KVScope: s.KVScope}
		if s.Cells {
			ns.Layout, ns.ExtraScopes = layout, append([]string(nil), s.CellExtraScopes...)
		}
		out = append(out, ns)
	}
	return out, cells, nil
}
