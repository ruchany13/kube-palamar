package run

import (
	"os"
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// proc is a running command in a job object. Windows cannot ask a command to exit, and killing one leaves
// its children running (helmfile's helm, az.cmd's python); the job ends them together. When this process
// dies, Windows closes the job and ends the commands too.
type proc struct {
	mu     sync.Mutex
	p      *os.Process
	job    windows.Handle // 0: no job, only the command itself can be ended
	ended  bool           // Terminate was called
	closed bool
}

func newProc(c *exec.Cmd) *proc {
	p := &proc{}
	if job, err := windows.CreateJobObject(nil, nil); err == nil {
		if setLimit(job, windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE) == nil {
			p.job = job
		} else {
			_ = windows.CloseHandle(job)
		}
	}
	c.Cancel = func() error { p.Terminate(); return nil } // on timeout
	return p
}

func setLimit(job windows.Handle, flags uint32) error {
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = flags
	_, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return err
}

func (p *proc) started(c *exec.Cmd) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.p = c.Process
	if p.job != 0 && !assign(p.job, c.Process.Pid) {
		_ = windows.CloseHandle(p.job)
		p.job = 0
	}
	if p.ended {
		p.kill()
	}
}

func assign(job windows.Handle, pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	return windows.AssignProcessToJobObject(job, h) == nil
}

func (p *proc) kill() {
	if p.job != 0 {
		_ = windows.TerminateJobObject(p.job, 1)
		return
	}
	_ = p.p.Kill()
}

// close releases the job after the command has exited; what it left running on purpose keeps running.
func (p *proc) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.job != 0 {
		_ = setLimit(p.job, 0)
		_ = windows.CloseHandle(p.job)
		p.job = 0
	}
	p.closed = true
}

// Terminate ends the command and its children.
func (p *proc) Terminate() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ended = true
	if p.p != nil && !p.closed {
		p.kill()
	}
}
