package updater

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	HelperFileName = "superTer.updater.exe"
	ErrLogFileName = "update-error.log"

	defaultWaitTimeout  = 30 * time.Second
	defaultSwapAttempts = 60
	defaultSwapDelay    = 250 * time.Millisecond
)

// ApplyOptions configures atomic same-directory executable replacement.
type ApplyOptions struct {
	TargetPath   string
	StagedPath   string
	BackupPath   string
	OldPID       int
	SelfExe      string
	WaitTimeout  time.Duration
	SwapAttempts int
	SwapDelay    time.Duration
	WaitPIDFn    func(pid int, timeout time.Duration) error
	LaunchFn     func(exe string, args []string) error
}

// HandleCLI parses updater-related command-line flags before wails.Run starts.
// When handled is true, main must exit immediately with exitCode.
// When cleanupHelper is non-empty, main should remove it asynchronously in the background.
func HandleCLI(args []string) (handled bool, exitCode int, cleanupHelper string) {
	if len(args) == 0 {
		return false, 0, ""
	}
	if args[0] == "--cleanup-updater" && len(args) >= 2 {
		return false, 0, args[1]
	}
	if args[0] != "--apply-update" {
		return false, 0, ""
	}

	var opts ApplyOptions
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--target":
			if i+1 < len(args) {
				i++
				opts.TargetPath = args[i]
			}
		case "--staged":
			if i+1 < len(args) {
				i++
				opts.StagedPath = args[i]
			}
		case "--backup":
			if i+1 < len(args) {
				i++
				opts.BackupPath = args[i]
			}
		case "--pid":
			if i+1 < len(args) {
				i++
				n, err := strconv.Atoi(args[i])
				if err == nil {
					opts.OldPID = n
				}
			}
		}
	}
	self, _ := os.Executable()
	opts.SelfExe = self
	if err := ApplyUpdate(opts); err != nil {
		writeErrLog(opts.TargetPath, err)
		return true, 1, ""
	}
	return true, 0, ""
}

// PrepareHelper copies srcExe to a same-directory helper binary (superTer.updater.exe)
// so the updater never executes directly from the file being replaced.
func PrepareHelper(srcExe, targetExe string) (string, error) {
	dir := filepath.Dir(targetExe)
	helperPath := filepath.Join(dir, HelperFileName)
	in, err := os.Open(srcExe)
	if err != nil {
		return "", fmt.Errorf("打开当前程序失败: %w", err)
	}
	defer in.Close()

	tmp, err := os.CreateTemp(dir, HelperFileName+".tmp-*")
	if err != nil {
		return "", ErrReadOnlyDir
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", err
	}
	_ = os.Chmod(tmpPath, 0o755)
	_ = os.Remove(helperPath)
	if err := os.Rename(tmpPath, helperPath); err != nil {
		cleanup()
		return "", err
	}
	return helperPath, nil
}

// LaunchHelper spawns the copied helper process detached to swap targetExe once oldPID exits.
func LaunchHelper(helperPath, targetExe, stagedPath string, oldPID int) error {
	args := []string{
		"--apply-update",
		"--target", targetExe,
		"--staged", stagedPath,
		"--backup", targetExe + ".old",
		"--pid", strconv.Itoa(oldPID),
	}
	return launchDetached(helperPath, args)
}

// ApplyUpdate waits for oldPID to exit, atomically swaps target with staged (same directory),
// launches the new binary, and rolls back to backup if launching the new binary fails.
func ApplyUpdate(opts ApplyOptions) error {
	if strings.TrimSpace(opts.TargetPath) == "" || strings.TrimSpace(opts.StagedPath) == "" {
		return errors.New("缺少 --target 或 --staged 参数")
	}
	target := filepath.Clean(opts.TargetPath)
	staged := filepath.Clean(opts.StagedPath)
	if !sameDir(target, staged) {
		return errors.New("暂存包与目标程序必须位于同一目录")
	}
	backup := opts.BackupPath
	if strings.TrimSpace(backup) == "" {
		backup = target + ".old"
	}
	backup = filepath.Clean(backup)
	if !sameDir(target, backup) {
		return errors.New("备份文件与目标程序必须位于同一目录")
	}
	if err := VerifyPEHeader(staged); err != nil {
		return err
	}

	waitTimeout := opts.WaitTimeout
	if waitTimeout <= 0 {
		waitTimeout = defaultWaitTimeout
	}
	waitPID := opts.WaitPIDFn
	if waitPID == nil {
		waitPID = WaitForPID
	}
	if opts.OldPID > 0 {
		if err := waitPID(opts.OldPID, waitTimeout); err != nil {
			return fmt.Errorf("等待旧进程退出超时: %w", err)
		}
	}

	attempts := opts.SwapAttempts
	if attempts <= 0 {
		attempts = defaultSwapAttempts
	}
	delay := opts.SwapDelay
	if delay <= 0 {
		delay = defaultSwapDelay
	}
	if err := swapWithRetry(target, staged, backup, attempts, delay); err != nil {
		return fmt.Errorf("替换可执行文件失败: %w", err)
	}

	launch := opts.LaunchFn
	if launch == nil {
		launch = launchDetached
	}
	var args []string
	if strings.TrimSpace(opts.SelfExe) != "" {
		args = []string{"--cleanup-updater", filepath.Clean(opts.SelfExe)}
	}
	if err := launch(target, args); err != nil {
		// Roll back to previous executable and attempt to restart it.
		failed := target + ".failed"
		_ = os.Remove(failed)
		_ = os.Rename(target, failed)
		if rbErr := os.Rename(backup, target); rbErr != nil {
			return fmt.Errorf("启动新版失败且回滚失败: launch=%w rollback=%v", err, rbErr)
		}
		_ = launch(target, args)
		return fmt.Errorf("启动新版失败，已回滚到旧版: %w", err)
	}
	return nil
}

func swapWithRetry(target, staged, backup string, attempts int, delay time.Duration) error {
	var lastErr error
	for i := 0; i < attempts; i++ {
		err := swapOnce(target, staged, backup)
		if err == nil {
			return nil
		}
		lastErr = err
		if i+1 < attempts {
			time.Sleep(delay)
		}
	}
	return lastErr
}

func swapOnce(target, staged, backup string) error {
	if _, err := os.Stat(backup); err == nil {
		if rmErr := os.Remove(backup); rmErr != nil {
			return rmErr
		}
	}
	if err := os.Rename(target, backup); err != nil {
		return err
	}
	if err := os.Rename(staged, target); err != nil {
		_ = os.Rename(backup, target)
		return err
	}
	return nil
}

// CleanupUpdater removes the temporary updater helper binary after it exits.
// Strictly restricted to HelperFileName inside exeDir.
func CleanupUpdater(helperPath, exeDir string) {
	if strings.TrimSpace(helperPath) == "" || strings.TrimSpace(exeDir) == "" {
		return
	}
	cleanHelper := filepath.Clean(helperPath)
	if !sameDir(filepath.Join(exeDir, HelperFileName), cleanHelper) {
		return
	}
	if !strings.EqualFold(filepath.Base(cleanHelper), HelperFileName) {
		return
	}
	for i := 0; i < 60; i++ {
		err := os.Remove(cleanHelper)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func sameDir(a, b string) bool {
	return strings.EqualFold(filepath.Clean(filepath.Dir(a)), filepath.Clean(filepath.Dir(b)))
}

func writeErrLog(targetPath string, err error) {
	if err == nil {
		return
	}
	dir := filepath.Dir(targetPath)
	if strings.TrimSpace(targetPath) == "" || dir == "." {
		return
	}
	logPath := filepath.Join(dir, ErrLogFileName)
	line := fmt.Sprintf("[%s] %s\n", time.Now().Format(time.RFC3339), err.Error())
	_ = os.WriteFile(logPath, []byte(line), 0o644)
}

// ConsumeErrorLog reads and removes update-error.log next to targetExe if present.
func ConsumeErrorLog(targetExe string) string {
	logPath := filepath.Join(filepath.Dir(targetExe), ErrLogFileName)
	data, err := os.ReadFile(logPath)
	if err != nil {
		return ""
	}
	_ = os.Remove(logPath)
	return strings.TrimSpace(string(data))
}
