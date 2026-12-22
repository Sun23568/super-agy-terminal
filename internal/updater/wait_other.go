//go:build !windows

package updater

import (
	"errors"
	"syscall"
	"time"
)

// WaitForPID polls kill(pid, 0) on non-Windows platforms for testing and development.
func WaitForPID(pid int, timeout time.Duration) error {
	if pid <= 0 {
		return nil
	}
	deadline := time.Now().Add(timeout)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("wait timeout")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
