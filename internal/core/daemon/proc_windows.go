package daemon

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// Windows has no SIGTERM. A server creates a named event instead: `stop` sets it to ask for a clean exit,
// and its existence proves that a pid is still our server. It is Global so that it is found from another
// logon session of the user (SSH, Remote Desktop) too.
func eventName(name string, pid int) (*uint16, error) {
	return windows.UTF16PtrFromString(fmt.Sprintf(`Global\palamar-stop-%s-%d`, name, pid))
}

// detach gives the server its own hidden console, so it outlives the terminal and the commands it runs do
// not open windows.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
}

func openEvent(name string, pid int) (windows.Handle, error) {
	n, err := eventName(name, pid)
	if err != nil {
		return 0, err
	}
	return windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, n)
}

func isServer(name string, pid int) bool {
	ev, err := openEvent(name, pid)
	if err != nil {
		return false
	}
	_ = windows.CloseHandle(ev)
	return true
}

// stopServer sets the server's stop event, and kills it when it does not exit within wait. The commands it
// still runs end with it (see package run).
func stopServer(name string, pid int, wait time.Duration) error {
	p, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(p) }()
	ev, err := openEvent(name, pid)
	if err != nil {
		return err
	}
	err = windows.SetEvent(ev)
	_ = windows.CloseHandle(ev)
	if err == nil {
		if r, _ := windows.WaitForSingleObject(p, uint32(wait.Milliseconds())); r == windows.WAIT_OBJECT_0 {
			return nil
		}
	}
	if err := windows.TerminateProcess(p, 1); err != nil {
		return err
	}
	_, _ = windows.WaitForSingleObject(p, 5000)
	return nil
}

// StopRequests is closed when `stop` asks this server to exit.
func StopRequests(name string) <-chan struct{} {
	n, err := eventName(name, os.Getpid())
	if err != nil {
		return nil
	}
	ev, err := windows.CreateEvent(nil, 1, 0, n)
	if err != nil {
		return nil
	}
	ch := make(chan struct{})
	go func() {
		if r, _ := windows.WaitForSingleObject(ev, windows.INFINITE); r == windows.WAIT_OBJECT_0 {
			close(ch)
		}
	}()
	return ch
}
