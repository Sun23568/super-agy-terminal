//go:build windows

package pty

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/UserExistsError/conpty"
	"golang.org/x/sys/windows"

	"superter/internal/psguard"
)

type session struct {
	c      *conpty.ConPty
	job    windows.Handle // optional Windows Job Object for atomic child process reclamation
	mu     sync.RWMutex   // guards Write/Resize against Close releasing native handles
	closed atomic.Bool
	exited chan struct{}
	code   int
	err    error
	once   sync.Once
}

// Start launches CmdLine attached to a new ConPTY and binds it to a kill-on-close Job Object.
var Start Starter = func(o Options) (Session, error) {
	cols, rows := o.Cols, o.Rows
	if cols < 2 {
		cols = 80
	}
	if rows < 1 {
		rows = 24
	}
	opts := []conpty.ConPtyOption{conpty.ConPtyDimensions(cols, rows)}
	if o.Dir != "" {
		opts = append(opts, conpty.ConPtyWorkDir(o.Dir))
	}
	if len(o.Env) > 0 {
		opts = append(opts, conpty.ConPtyEnv(o.Env))
	}
	c, err := conpty.Start(o.CmdLine, opts...)
	if err != nil {
		return nil, err
	}
	s := &session{
		c:      c,
		job:    attachKillOnCloseJob(uint32(c.Pid())),
		exited: make(chan struct{}),
	}
	// Only this goroutine waits on the process handle; Close releases handles after it returns.
	go func() {
		code, err := c.Wait(context.Background())
		s.code, s.err = int(code), err
		close(s.exited)
	}()
	return s, nil
}

func attachKillOnCloseJob(pid uint32) windows.Handle {
	if pid == 0 {
		return 0
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil || job == 0 {
		return 0
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		windows.CloseHandle(job)
		return 0
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		windows.CloseHandle(job)
		return 0
	}
	err = windows.AssignProcessToJobObject(job, proc)
	windows.CloseHandle(proc)
	if err != nil {
		windows.CloseHandle(job)
		return 0
	}
	return job
}

func terminatePID(pid uint32) {
	if pid == 0 {
		return
	}
	if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid); err == nil {
		_ = windows.TerminateProcess(h, 1)
		_ = windows.CloseHandle(h)
	}
}

// TerminateProcessTree terminates all descendants of rootPID (deepest first) and rootPID itself.
func TerminateProcessTree(rootPID uint32) error {
	if rootPID == 0 {
		return nil
	}
	if procs, err := psguard.Snapshot(); err == nil && len(procs) > 0 {
		for _, pid := range psguard.Descendants(procs, rootPID) {
			terminatePID(pid)
		}
	}
	terminatePID(rootPID)
	return nil
}

func (s *session) Read(p []byte) (int, error) {
	if s.closed.Load() {
		return 0, io.EOF
	}
	return s.c.Read(p)
}

func (s *session) Write(p []byte) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed.Load() {
		return 0, io.ErrClosedPipe
	}
	return s.c.Write(p)
}

func (s *session) PID() int { return s.c.Pid() }

func (s *session) Resize(cols, rows int) error {
	if cols < 2 || rows < 1 {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed.Load() {
		return nil
	}
	return s.c.Resize(cols, rows)
}

func (s *session) Wait() (int, error) {
	<-s.exited
	return s.code, s.err
}

// Close terminates the process tree (Job Object + descendant fallback), waits for the root
// process to exit, then releases the pseudo console handles.
func (s *session) Close() error {
	var err error
	s.once.Do(func() {
		s.mu.Lock()
		s.closed.Store(true)
		job := s.job
		s.job = 0
		s.mu.Unlock()

		rootPID := uint32(s.c.Pid())
		var descendants []uint32
		if procs, snapErr := psguard.Snapshot(); snapErr == nil && len(procs) > 0 {
			descendants = psguard.Descendants(procs, rootPID)
		}
		if job != 0 {
			_ = windows.TerminateJobObject(job, 1)
			_ = windows.CloseHandle(job)
		}
		for _, pid := range descendants {
			terminatePID(pid)
		}
		terminatePID(rootPID)
		select {
		case <-s.exited:
		case <-time.After(5 * time.Second):
		}
		err = s.c.Close()
	})
	return err
}
