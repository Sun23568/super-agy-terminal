//go:build windows

package updater

import (
	"errors"
	"fmt"
	"syscall"
	"time"
)

const (
	processSynchronize = 0x00100000
	errInvalidParam    = syscall.Errno(87)
	waitObject0        = 0x00000000
	waitAbandoned      = 0x00000080
	waitTimeout        = 0x00000102
)

// WaitForPID waits for pid to terminate using Win32 OpenProcess + WaitForSingleObject.
func WaitForPID(pid int, timeout time.Duration) error {
	if pid <= 0 {
		return nil
	}
	h, err := syscall.OpenProcess(processSynchronize, false, uint32(pid))
	if err != nil {
		if errors.Is(err, errInvalidParam) {
			return nil // process already exited
		}
		return fmt.Errorf("OpenProcess(%d): %w", pid, err)
	}
	defer syscall.CloseHandle(h)

	ms := uint32(timeout / time.Millisecond)
	event, err := syscall.WaitForSingleObject(h, ms)
	switch event {
	case waitObject0, waitAbandoned:
		return nil
	case waitTimeout:
		return errors.New("wait timeout")
	default:
		if err != nil {
			return err
		}
		return fmt.Errorf("WaitForSingleObject returned 0x%x", event)
	}
}
