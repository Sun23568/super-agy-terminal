//go:build windows

package pty

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/UserExistsError/conpty"
	"golang.org/x/sys/windows"
)

type session struct {
	c      *conpty.ConPty
	mu     sync.RWMutex // guards Write/Resize against Close releasing native handles
	closed atomic.Bool
	exited chan struct{}
	code   int
	err    error
	once   sync.Once
}

// Start launches CmdLine attached to a new ConPTY.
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
	s := &session{c: c, exited: make(chan struct{})}
	// Only this goroutine waits on the process handle; Close releases handles after it returns.
	go func() {
		code, err := c.Wait(context.Background())
		s.code, s.err = int(code), err
		close(s.exited)
	}()
	return s, nil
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

// Close terminates the root process, waits for the wait goroutine to observe it,
// then releases the pseudo console (which also ends other attached processes such as wsl.exe).
func (s *session) Close() error {
	var err error
	s.once.Do(func() {
		s.mu.Lock()
		s.closed.Store(true)
		s.mu.Unlock()
		if h, e := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(s.c.Pid())); e == nil {
			windows.TerminateProcess(h, 1)
			windows.CloseHandle(h)
		}
		select {
		case <-s.exited:
		case <-time.After(5 * time.Second):
		}
		err = s.c.Close()
	})
	return err
}
