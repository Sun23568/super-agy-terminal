//go:build !windows

package psguard

// Snapshot returns no processes outside Windows.
func Snapshot() ([]Proc, error) { return nil, nil }
