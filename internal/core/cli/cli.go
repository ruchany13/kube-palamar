// Package cli is the `serve | start | stop | restart | status | logs | version` command line every tool shares.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/daemon"
	"github.com/ruchany13/kube-palamar/internal/core/server"
)

var commands = []string{"serve", "start", "stop", "restart", "status", "logs", "version"}

// Version is set at build time: -ldflags "-X github.com/ruchany13/kube-palamar/internal/core/cli.Version=v1.2.3".
var Version = "dev"

type Spec struct {
	Prog        string
	Description string
	Title       string
	Daemon      *daemon.Daemon
	DefaultPort int
	Hosts       []string
	// Flags adds tool flags; they are parsed before Build/ServeArgs run.
	Flags func(fs *flag.FlagSet)
	// Build creates the HTTP handler for serve (may print progress and fail).
	Build func() (http.Handler, error)
	// ServeArgs are the tool flags passed to the background "serve" started by start/restart.
	ServeArgs func() []string
}

func isCommand(s string) bool {
	for _, c := range commands {
		if c == s {
			return true
		}
	}
	return false
}

// Main runs the command line and returns the exit code.
func Main(s Spec, args []string) int {
	fs := flag.NewFlagSet(s.Prog, flag.ContinueOnError)
	port := fs.Int("port", s.DefaultPort, "port on 127.0.0.1")
	open := fs.Bool("open", false, "open the UI in the browser")
	var follow bool
	fs.BoolVar(&follow, "follow", false, "logs: follow the log file")
	fs.BoolVar(&follow, "F", false, "logs: follow the log file (short)")
	if s.Flags != nil {
		s.Flags(fs)
	}
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintf(out, "%s – %s\n\nUsage: %s [command] [flags]\n\nCommands:\n", s.Prog, s.Description, s.Prog)
		fmt.Fprintf(out, "  serve     run in the foreground (default)\n  start     run in the background\n")
		fmt.Fprintf(out, "  stop      stop the background server\n  restart   stop, then start\n")
		fmt.Fprintf(out, "  status    show whether it runs\n  logs      print the log (-F to follow)\n  version   print the version\n\nFlags:\n")
		fs.PrintDefaults()
	}

	command := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		if command != "serve" || !isCommand(fs.Arg(0)) {
			fmt.Fprintf(os.Stderr, "unexpected argument: %s\n", fs.Arg(0))
			return 2
		}
		command = fs.Arg(0)
		if err := fs.Parse(fs.Args()[1:]); err != nil {
			return 2
		}
	}
	if !isCommand(command) {
		fmt.Fprintf(os.Stderr, "unknown command: %s (one of %s)\n", command, strings.Join(commands, ", "))
		return 2
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/", *port)
	extra := func() []string {
		if s.ServeArgs == nil {
			return nil
		}
		return s.ServeArgs()
	}

	switch command {
	case "version":
		fmt.Printf("%s %s\n", s.Prog, Version)
		return 0
	case "serve":
		return serve(s, *port, *open, url)
	case "start":
		code := s.Daemon.Start(*port, extra(), url)
		if code == 0 && *open {
			OpenBrowser(url)
		}
		return code
	case "stop":
		return s.Daemon.Stop()
	case "restart":
		s.Daemon.Stop()
		return s.Daemon.Start(*port, extra(), url)
	case "status":
		return s.Daemon.Status(*port, url)
	case "logs":
		return s.Daemon.Logs(follow)
	}
	return 2
}

func serve(s Spec, port int, open bool, url string) int {
	// Fixed port on purpose: bookmarks and /etc/hosts names must always reach the same address.
	ln, err := server.Listen(port)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Port %d is in use; stop the other process or pass --port.\n", port)
		return 1
	}
	handler, err := s.Build()
	if err != nil {
		ln.Close()
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	fmt.Printf("%s: %s  (hosts: %s)\nPress Ctrl+C to quit.\n", s.Title, url, strings.Join(s.Hosts, ", "))
	if open {
		time.AfterFunc(time.Second, func() { OpenBrowser(url) })
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// OpenBrowser opens url with the desktop's default browser.
func OpenBrowser(url string) {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, url)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	_ = cmd.Start()
}
