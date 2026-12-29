//go:build !windows

package pty

// Start is unavailable outside Windows.
var Start Starter = func(Options) (Session, error) { return nil, ErrUnsupported }

// TerminateProcessTree is a no-op stub on non-Windows builds.
func TerminateProcessTree(uint32) error { return nil }
