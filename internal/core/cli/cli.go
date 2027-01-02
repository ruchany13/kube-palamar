// Package cli is the `serve | start | stop | restart | status | logs | service | version` command line every
// tool shares.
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
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/daemon"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/service"
)

var commands = []string{"serve", "start", "stop", "restart", "status", "logs", "service", "version"}

var serviceCommands = []string{"install", "uninstall", "restart", "status"}

// executable is replaced in tests (a test binary lives in a go-build directory).
var executable = os.Executable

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
	// ServeArgs are the tool flags passed to the background "serve" started by start/restart/service.
	ServeArgs func() []string
	// Service installs and controls the login service; nil uses service.New().
	Service *service.Manager
	// EnvPrefixes are kept in the service's environment besides PROG_ (palamar keeps HFM_, KVM_, PGP_, BGM_).
	EnvPrefixes []string
	// Commands are the tool's own commands besides the shared ones.
	Commands []Command
}

// Command is an extra command; Run gets the address of the tool's server (http://127.0.0.1:port/) and
// returns the exit code.
type Command struct {
	Name, Help string
	Run        func(url string) int
}

func contains(list []string, s string) bool {
	for _, c := range list {
		if c == s {
			return true
		}
	}
	return false
}

func (s Spec) commands() []string {
	out := append([]string{}, commands...)
	for _, c := range s.Commands {
		out = append(out, c.Name)
	}
	return out
}

// Main runs the command line and returns the exit code.
func Main(s Spec, args []string) int {
	fs := flag.NewFlagSet(s.Prog, flag.ContinueOnError)
	isCommand := func(name string) bool { return contains(s.commands(), name) }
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
		fmt.Fprintf(out, "  status    show whether it runs\n  logs      print the log (-F to follow)\n")
		fmt.Fprintf(out, "  service   install | uninstall | restart | status: run at login as a background service\n")
		for _, c := range s.Commands {
			fmt.Fprintf(out, "  %-9s %s\n", c.Name, c.Help)
		}
		fmt.Fprintf(out, "  version   print the version\n\nFlags:\n")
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
	// Flags may also come before the command ("hfm --port 1 start"); "service" takes a subcommand.
	sub := ""
	for fs.NArg() > 0 {
		arg := fs.Arg(0)
		switch {
		case command == "serve" && isCommand(arg):
			command = arg
		case command == "service" && sub == "" && contains(serviceCommands, arg):
			sub = arg
		default:
			fmt.Fprintf(os.Stderr, "unexpected argument: %s\n", arg)
			return 2
		}
		if err := fs.Parse(fs.Args()[1:]); err != nil {
			return 2
		}
	}
	if !isCommand(command) {
		fmt.Fprintf(os.Stderr, "unknown command: %s (one of %s)\n", command, strings.Join(s.commands(), ", "))
		return 2
	}
	if command == "service" && sub == "" {
		fmt.Fprintf(os.Stderr, "usage: %s service %s [--port N]\n", s.Prog, strings.Join(serviceCommands, "|"))
		return 2
	}
	svc := s.Service
	if svc == nil {
		svc = service.New()
	}
	portSet := false
	fs.Visit(func(f *flag.Flag) { portSet = portSet || f.Name == "port" })
	// An installed service owns its port; other commands talk to it unless --port says otherwise.
	installed := svc.Installed(s.Prog)
	if installed && !portSet && !(command == "service" && sub == "install") {
		if p := svc.Port(s.Prog); p > 0 {
			*port = p
		}
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/", *port)
	extra := func() []string {
		if s.ServeArgs == nil {
			return nil
		}
		return s.ServeArgs()
	}

	for _, c := range s.Commands {
		if c.Name == command {
			return c.Run(url)
		}
	}
	if command == "service" {
		return runService(s, svc, sub, *port, extra, url, *open)
	}
	if installed {
		switch command {
		case "start":
			fmt.Printf("%s runs as a background service: %s\n", s.Prog, url)
			if *open {
				OpenBrowser(url)
			}
			return 0
		case "stop":
			fmt.Fprintf(os.Stderr, "%s runs as a background service and would restart; use `%s service uninstall` to remove it.\n", s.Prog, s.Prog)
			return 1
		case "restart", "status":
			return runService(s, svc, command, *port, extra, url, *open)
		}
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
	stopRequests := daemon.StopRequests(s.Prog) // before Build, which can take minutes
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
		select {
		case <-stop:
		case <-stopRequests:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		<-stop // a second Ctrl+C does not wait for a draining handler
		os.Exit(130)
	}()
	err = srv.Serve(ln)
	if d, ok := handler.(Drainer); ok {
		d.Drain(DrainTimeout)
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// Drainer is a handler with work to finish before the process exits (pgp's running step).
type Drainer interface{ Drain(timeout time.Duration) }

// DrainTimeout bounds Drain on shutdown.
var DrainTimeout = 2 * time.Minute

func runService(s Spec, svc *service.Manager, sub string, port int, extra func() []string, url string, open bool) int {
	fail := func(err error) int {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	switch sub {
	case "install":
		if err := svc.Supported(); err != nil { // before a running server is stopped
			return fail(err)
		}
		installed := svc.Installed(s.Prog)
		if !installed {
			s.Daemon.Stop() // a `start`ed server would hold the port
		}
		// Reinstalling on the same port replaces the running service; any other listener is a conflict.
		if daemon.PortOpen(port) && !(installed && svc.Port(s.Prog) == port) {
			return fail(fmt.Errorf("port %d is in use by another process; stop it or pass --port", port))
		}
		exe, err := executable()
		if err != nil {
			return fail(err)
		}
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		if strings.Contains(exe, "go-build") {
			return fail(fmt.Errorf("%s is a temporary `go run` binary; install %s first (go install or a release download)", exe, s.Prog))
		}
		home, _ := os.UserHomeDir()
		unit := service.Unit{Name: s.Prog, Exe: exe, WorkDir: home, LogFile: s.Daemon.LogFile(),
			Args: append([]string{"serve", "--port", fmt.Sprint(port)}, extra()...),
			Env:  service.CaptureEnv(append([]string{strings.ToUpper(s.Prog) + "_"}, s.EnvPrefixes...)...)}
		if err := svc.Install(unit); err != nil {
			return fail(err)
		}
		fmt.Printf("Installed %s (%s); it starts at login.\n", svc.Path(s.Prog), exe)
		return waitReady(s, port, url, open)
	case "uninstall":
		if !svc.Installed(s.Prog) {
			fmt.Printf("%s is not installed as a service.\n", s.Prog)
			return 0
		}
		if err := svc.Uninstall(s.Prog); err != nil {
			return fail(err)
		}
		fmt.Printf("%s service removed.\n", s.Prog)
		return 0
	case "restart":
		if !svc.Installed(s.Prog) {
			return fail(fmt.Errorf("%s is not installed as a service; run `%s service install`", s.Prog, s.Prog))
		}
		if err := svc.Restart(s.Prog); err != nil {
			return fail(err)
		}
		fmt.Printf("Restarting %s…\n", s.Prog)
		return waitReady(s, port, url, open)
	case "status":
		if !svc.Installed(s.Prog) {
			fmt.Printf("%s is not installed as a service.\n", s.Prog)
			return s.Daemon.Status(port, url)
		}
		switch {
		case svc.Running(s.Prog) && daemon.PortOpen(port):
			fmt.Printf("%s service is running: %s\nService: %s\nLog: %s\n", s.Prog, url, svc.Path(s.Prog), s.Daemon.LogFile())
			return 0
		case svc.Running(s.Prog):
			fmt.Printf("%s service is starting, port %d is not open yet. Log: %s\n", s.Prog, port, s.Daemon.LogFile())
			return 0
		}
		fmt.Printf("%s service is installed but not running. Last log lines:\n%s\n", s.Prog, s.Daemon.Tail(15))
		return 3
	}
	return 2
}

// waitReady waits until the service listens.
func waitReady(s Spec, port int, url string, open bool) int {
	deadline := time.Now().Add(s.Daemon.ReadyTimeout)
	for time.Now().Before(deadline) {
		if daemon.PortOpen(port) {
			fmt.Printf("%s is running: %s\nLog: %s\n", s.Prog, url, s.Daemon.LogFile())
			if open {
				OpenBrowser(url)
			}
			return 0
		}
		time.Sleep(500 * time.Millisecond)
	}
	fmt.Fprintf(os.Stderr, "%s did not open port %d within %s. Last log lines:\n%s\n", s.Prog, port, s.Daemon.ReadyTimeout, s.Daemon.Tail(20))
	return 1
}

// OpenBrowser opens url with the desktop's default browser.
func OpenBrowser(url string) {
	cmd := exec.Command("xdg-open", url)
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	}
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	_ = cmd.Start()
}
