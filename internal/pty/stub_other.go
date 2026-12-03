//go:build !windows

package pty

// Start is unavailable outside Windows.
var Start Starter = func(Options) (Session, error) { return nil, ErrUnsupported }
