// kvm is a local Azure Key Vault UI that uses the `az login` session.
package main

import (
	"net/http"
	"os"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/cli"
	"github.com/ruchany13/kube-palamar/internal/core/daemon"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/kvm"
)

func main() {
	app := kvm.Setup(shared.NewStore(""))
	spec := cli.Spec{
		Prog:        "kvm",
		Description: "local Azure Key Vault UI (uses your az login session)",
		Title:       "KV Manager",
		Daemon:      daemon.New("kvm", 60*time.Second),
		DefaultPort: app.Port,
		Hosts:       app.Hosts,
		Build:       func() (http.Handler, error) { return app.Build(app.Hosts) },
	}
	os.Exit(cli.Main(spec, os.Args[1:]))
}
