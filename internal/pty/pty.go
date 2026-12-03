package pty

import (
	"errors"
	"io"
)

// ErrUnsupported is returned by Start on non-Windows platforms.
var ErrUnsupported = errors.New("pty: unsupported platform")

type Options struct {
	CmdLine    string
	Dir        string
	Env        []string
	Cols, Rows int
}

type Session interface {
	io.ReadWriter
	Resize(cols, rows int) error
	PID() int
	Wait() (exitCode int, err error)
	Close() error
}

type Starter func(Options) (Session, error)
