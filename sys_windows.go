//go:build windows

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"superter/internal/autotitle"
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

// killProcessTree terminates a pane's Windows process tree without invoking wsl.exe or PowerShell.
func killProcessTree(rootPID uint32) error {
	return pty.TerminateProcessTree(rootPID)
}

// runNativeAgyUsage runs `<agyExe> usage --json` directly without cmd.exe, wsl.exe, or PowerShell.
func runNativeAgyUsage(ctx context.Context, agyExe string) ([]byte, error) {
	agyExe = strings.TrimSpace(agyExe)
	if agyExe == "" {
		return nil, errors.New("未找到原生 agy.exe")
	}
	cmd := exec.CommandContext(ctx, agyExe, "usage", "--json")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return stdout.Bytes(), fmt.Errorf("%w: %s", err, msg)
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

// runAgyUsage runs `cmd.exe /d /c "<realAgy>" usage --json` hidden without PowerShell.
func runAgyUsage(ctx context.Context, cmdExe, realAgy string) ([]byte, error) {
	realAgy = strings.TrimSpace(realAgy)
	if realAgy == "" {
		return nil, errors.New("未找到 agy.cmd")
	}
	cmd := exec.CommandContext(ctx, cmdExe)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
		CmdLine:       fmt.Sprintf(`"%s" /d /c ""%s" usage --json"`, cmdExe, realAgy),
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return stdout.Bytes(), fmt.Errorf("%w: %s", err, msg)
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

// execTitleCmd runs cmd with process-tree cancellation (hidden taskkill.exe /F /T /PID, zero PowerShell)
// and WaitDelay so grandchild processes holding inherited stdout/stderr handles cannot block cmd.Run().
func execTitleCmd(_ context.Context, cmd *exec.Cmd) ([]byte, error) {
	cmd.WaitDelay = 2 * time.Second
	taskkillExe := "taskkill.exe"
	if dir := filepath.Dir(cmd.Path); dir != "" && dir != "." {
		cand := filepath.Join(dir, "taskkill.exe")
		if _, err := os.Stat(cand); err == nil {
			taskkillExe = cand
		}
	}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		tk := exec.Command(taskkillExe, "/F", "/T", "/PID", strconv.Itoa(cmd.Process.Pid))
		tk.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
		_ = tk.Run()
		return cmd.Process.Kill()
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if runErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return stdout.Bytes(), fmt.Errorf("%w: %s", runErr, msg)
		}
		return stdout.Bytes(), runErr
	}
	return stdout.Bytes(), nil
}

// runNativeAgyTitle runs `<agyExe> --disable-slash-commands --input-format stream-json --output-format stream-json --print-timeout 45s`
// directly in an isolated neutral workDir without cmd.exe, wsl.exe, or PowerShell.
func runNativeAgyTitle(ctx context.Context, agyExe, workDir, prompt string) ([]byte, error) {
	agyExe = strings.TrimSpace(agyExe)
	if agyExe == "" {
		return nil, errors.New("未找到原生 agy.exe")
	}
	input, err := autotitle.BuildStreamJSONInput(prompt)
	if err != nil {
		return nil, err
	}
	if workDir != "" {
		_ = os.MkdirAll(workDir, 0o755)
	}

	execOnce := func(model string) ([]byte, error) {
		args := []string{"--disable-slash-commands", "--input-format", "stream-json", "--output-format", "stream-json", "--print-timeout", "45s"}
		if model != "" {
			args = append([]string{"--model", model}, args...)
		}
		cmd := exec.CommandContext(ctx, agyExe, args...)
		if workDir != "" {
			cmd.Dir = workDir
		}
		cmd.Stdin = bytes.NewReader(input)
		cmd.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: createNoWindow,
		}
		return execTitleCmd(ctx, cmd)
	}

	out, err := execOnce(preferredTitleModel)
	if ctx.Err() == nil && isModelSelectionError(out, err) {
		return execOnce("")
	}
	return out, err
}

// runAgyTitle runs hidden `cmd.exe /d /c "<realAgy>" --disable-slash-commands --input-format stream-json --output-format stream-json --print-timeout 45s`
// in an isolated neutral workDir without PowerShell, passing the single-turn prompt via UTF-8 stdin.
func runAgyTitle(ctx context.Context, cmdExe, realAgy, workDir, prompt string) ([]byte, error) {
	realAgy = strings.TrimSpace(realAgy)
	if realAgy == "" {
		return nil, errors.New("未找到 agy.cmd")
	}
	input, err := autotitle.BuildStreamJSONInput(prompt)
	if err != nil {
		return nil, err
	}
	if workDir != "" {
		_ = os.MkdirAll(workDir, 0o755)
	}

	execOnce := func(model string) ([]byte, error) {
		args := "--disable-slash-commands --input-format stream-json --output-format stream-json --print-timeout 45s"
		if model != "" {
			args = "--model " + model + " " + args
		}
		cmd := exec.CommandContext(ctx, cmdExe)
		if workDir != "" {
			cmd.Dir = workDir
		}
		cmd.Stdin = bytes.NewReader(input)
		cmd.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: createNoWindow,
			CmdLine:       fmt.Sprintf(`"%s" /d /c ""%s" %s"`, cmdExe, realAgy, args),
		}
		return execTitleCmd(ctx, cmd)
	}

	out, err := execOnce(preferredTitleModel)
	if ctx.Err() == nil && isModelSelectionError(out, err) {
		return execOnce("")
	}
	return out, err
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
