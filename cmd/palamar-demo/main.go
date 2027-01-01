// palamar-demo is palamar's hfm, kvm, pgp and bgm on made-up data, for trying the pages and testing against a running
// server without a cluster or Azure. It is a development tool and is not part of the releases.
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/cli"
	"github.com/ruchany13/kube-palamar/internal/core/daemon"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/demo"
)

// Not palamar's port, so both can run.
const defaultPort = 8770

func main() { os.Exit(realMain()) }

func realMain() int {
	hosts := server.AllowedHosts("PALAMAR_HOSTS", nil)
	dir, temp := "", ""
	defer func() {
		if temp != "" {
			os.RemoveAll(temp)
		}
	}()
	return cli.Main(cli.Spec{
		Prog:        "palamar-demo",
		Description: "hfm, kvm, pgp and bgm on made-up data; no cluster, Azure or PostgreSQL needed",
		Title:       "palamar-demo",
		Daemon:      daemon.New("palamar-demo", 30*time.Second),
		DefaultPort: defaultPort,
		Hosts:       hosts,
		Flags: func(fs *flag.FlagSet) {
			fs.StringVar(&dir, "dir", "", "keep the demo files here and read edited ones from it (default: a temporary directory)")
		},
		ServeArgs: func() []string {
			if dir == "" {
				return nil
			}
			if abs, err := filepath.Abs(dir); err == nil {
				dir = abs
			}
			return []string{"--dir", dir}
		},
		Build: func() (http.Handler, error) {
			work := dir
			if work == "" {
				var err error
				if temp, err = os.MkdirTemp("", "palamar-demo-"); err != nil {
					return nil, err
				}
				work = temp
			}
			work, err := filepath.Abs(work)
			if err != nil {
				return nil, err
			}
			fmt.Printf("Demo files: %s\n", work)
			return demo.New(demo.Options{Dir: work, Hosts: hosts, Delay: 400 * time.Millisecond})
		},
	}, os.Args[1:])
}
