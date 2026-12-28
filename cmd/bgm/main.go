// bgm is a local Azure budget page: what a subscription contains and what it costs (uses the `az login` session).
package main

import (
	"net/http"
	"os"
	"time"

	"github.com/ruchany13/kube-palamar/internal/bgm"
	"github.com/ruchany13/kube-palamar/internal/core/cli"
	"github.com/ruchany13/kube-palamar/internal/core/daemon"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

func main() {
	app := bgm.Setup(shared.NewStore(""))
	spec := cli.Spec{
		Prog:        "bgm",
		Description: "Azure resources and what they cost (uses your az login session)",
		Title:       "Budget Manager",
		Daemon:      daemon.New("bgm", 60*time.Second),
		DefaultPort: app.Port,
		Hosts:       app.Hosts,
		Build:       func() (http.Handler, error) { return app.Build(app.Hosts) },
	}
	os.Exit(cli.Main(spec, os.Args[1:]))
}
