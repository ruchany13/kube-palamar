// hfm is a local web UI for an existing Helmfile.
package main

import (
	"flag"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/cli"
	"github.com/ruchany13/kube-palamar/internal/core/daemon"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/hfm"
)

func main() {
	tool := hfm.Setup(shared.NewStore(""))
	spec := cli.Spec{
		Prog:        "hfm",
		Description: "local web UI for an existing Helmfile",
		Title:       "Helmfile Manager",
		Daemon:      daemon.New("hfm", 180*time.Second), // every env is rendered at startup
		DefaultPort: tool.Port,
		Hosts:       tool.Hosts,
		Flags: func(fs *flag.FlagSet) {
			fs.StringVar(&tool.File, "file", "", "helmfile.yaml(.gotmpl) (default: HFM_FILE, settings file, working directory)")
			fs.StringVar(&tool.File, "f", "", "short for --file")
			fs.IntVar(&tool.Concurrency, "concurrency", 0, "parallel helmfile diffs, applies run one at a time (default: settings file, 8)")
		},
		ServeArgs: func() []string {
			var args []string
			if tool.Concurrency != 0 { // otherwise the background server follows the settings
				args = append(args, "--concurrency", strconv.Itoa(tool.Concurrency))
			}
			// The background server runs in the home directory: pass a file found here as an absolute path.
			if path, explicit, err := tool.HelmfilePath(); err == nil && explicit {
				args = append(args, "--file", path)
			}
			return args
		},
		Build: func() (http.Handler, error) { return tool.Build(tool.Hosts) },
	}
	os.Exit(cli.Main(spec, os.Args[1:]))
}
