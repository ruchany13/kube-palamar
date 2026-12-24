package run

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

// The test binary is also the command under test: "parent" starts "child", which holds a port.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 {
		switch os.Args[1] {
		case "parent":
			c := exec.Command(os.Args[0], "child", os.Args[2])
			c.Stdout, c.Stderr = os.Stdout, os.Stderr
			_ = c.Run()
			os.Exit(0)
		case "child":
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				os.Exit(1)
			}
			_ = os.WriteFile(os.Args[2], []byte(ln.Addr().String()), 0o600)
			fmt.Println(ln.Addr())
			time.Sleep(30 * time.Second)
			os.Exit(0)
		case "exit3":
			fmt.Println("out")
			fmt.Fprintln(os.Stderr, "err")
			os.Exit(3)
		}
	}
	os.Exit(m.Run())
}

func open(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func waitClosed(t *testing.T, addr string) {
	t.Helper()
	for i := 0; open(addr); i++ {
		if i > 50 {
			t.Fatal("the child is still running")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestRun(t *testing.T) {
	r := New(nil).Run([]string{os.Args[0], "exit3", "x"}, "", 20*time.Second)
	if r.Code != 3 || r.Stdout != "out\n" || r.Stderr != "err\n" {
		t.Fatalf("%+v", r)
	}
	if r := New(nil).Run([]string{"no-such-command-palamar"}, "", time.Second); r.Code != 127 {
		t.Fatalf("%+v", r)
	}
}

func TestTerminateStopsAStream(t *testing.T) {
	cmd := "child" // Unix signals the command alone and leaves its children to it
	if runtime.GOOS == "windows" {
		cmd = "parent"
	}
	var p Process
	addr := ""
	start := time.Now()
	code := New(nil).Stream([]string{os.Args[0], cmd, t.TempDir() + "/addr"}, "", func(line string) {
		addr = line
		p.Terminate()
	}, func(x Process) { p = x })
	if code == 0 || addr == "" || time.Since(start) > 15*time.Second {
		t.Fatalf("code %d, addr %q after %s", code, addr, time.Since(start))
	}
	waitClosed(t, addr)
	p.Terminate() // after the end: no effect
}

func TestTimeoutStopsTheTree(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only the command itself is killed on Unix")
	}
	file := t.TempDir() + "/addr"
	start := time.Now()
	r := New(nil).Run([]string{os.Args[0], "parent", file}, "", 3*time.Second)
	if r.Code != 124 || time.Since(start) > 15*time.Second {
		t.Fatalf("%+v after %s", r, time.Since(start))
	}
	addr, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	waitClosed(t, string(addr))
}
