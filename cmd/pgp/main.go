// pgp provisions PostgreSQL roles and databases per service, with or without Azure Key Vault.
package main

import (
	"net/http"
	"os"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/cli"
	"github.com/ruchany13/kube-palamar/internal/core/daemon"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/pgp"
)

func main() {
	tool := pgp.Setup(shared.NewStore(""))
	spec := cli.Spec{
		Prog:        "pgp",
		Description: "local UI that provisions PostgreSQL roles and databases per service",
		Title:       "PG Provision Manager",
		Daemon:      daemon.New("pgp", 30*time.Second),
		DefaultPort: tool.Port,
		Hosts:       tool.Hosts,
		Build:       func() (http.Handler, error) { return tool.Build(tool.Hosts) },
	}
	os.Exit(cli.Main(spec, os.Args[1:]))
}
