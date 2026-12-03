//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"superter/internal/pty"
)

var ptyStart = pty.Start

const createNoWindow = 0x08000000

var (
	user32                       = syscall.NewLazyDLL("user32.dll")
	procFindWindowW              = user32.NewProc("FindWindowW")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procFlashWindowEx            = user32.NewProc("FlashWindowEx")

	shell32           = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW = shell32.NewProc("ShellExecuteW")
)

const (
	flashwTray      = 0x2
	flashwTimerNoFG = 0xC
	swShowNormal    = 1
)

// flashWInfo mirrors the Win32 FLASHWINFO struct (amd64 layout).
type flashWInfo struct {
	cbSize    uint32
	hwnd      uintptr
	dwFlags   uint32
	uCount    uint32
	dwTimeout uint32
}

// flashTaskbar flashes the taskbar button of this process's main window until it comes to the foreground.
func flashTaskbar(className string) error {
	cls, err := syscall.UTF16PtrFromString(className)
	if err != nil {
		return err
	}
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
	runtime.KeepAlive(cls)
	if hwnd == 0 {
		return errors.New("main window not found")
	}
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if int(pid) != os.Getpid() {
		return errors.New("main window belongs to another process")
	}
	fi := flashWInfo{hwnd: hwnd, dwFlags: flashwTray | flashwTimerNoFG}
	fi.cbSize = uint32(unsafe.Sizeof(fi))
	procFlashWindowEx.Call(uintptr(unsafe.Pointer(&fi)))
	runtime.KeepAlive(&fi)
	return nil
}

// killInWSL ends agy processes whose command line contains logPath, calling wsl.exe directly.
func killInWSL(sysRoot, distro, logPath string) error {
	cmd := exec.Command(filepath.Join(sysRoot, "System32", "wsl.exe"), "-d", distro, "--exec", "pkill", "-f", logPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 {
		return nil // no matching process
	}
	return err
}

func statWinPath(winPath string) (os.FileInfo, error) {
	return os.Stat(winPath)
}

func openURL(u string) error {
	verb, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := syscall.UTF16PtrFromString(u)
	if err != nil {
		return err
	}
	r1, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(target)),
		0,
		0,
		swShowNormal,
	)
	runtime.KeepAlive(verb)
	runtime.KeepAlive(target)
	if r1 <= 32 {
		if r1 == 31 { // SE_ERR_NOASSOC
			return fmt.Errorf("ShellExecuteW failed (code %d): %w", r1, errNoAssociation)
		}
		if callErr != nil && callErr != syscall.Errno(0) {
			return fmt.Errorf("ShellExecuteW failed (code %d): %w", r1, callErr)
		}
		return fmt.Errorf("ShellExecuteW failed with code %d", r1)
	}
	return nil
}
