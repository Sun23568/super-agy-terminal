//go:build !windows

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"superter/internal/autotitle"
	"superter/internal/pty"
)

var ptyStart = pty.Start

func killInWSL(sysRoot, distro, logPath string) error { return nil }
func killProcessTree(rootPID uint32) error            { return nil }

func runNativeAgyUsage(ctx context.Context, agyExe string) ([]byte, error) {
	bin := strings.TrimSpace(agyExe)
	if bin == "" {
		bin = "agy"
	}
	return exec.CommandContext(ctx, bin, "usage", "--json").Output()
}

func runAgyUsage(ctx context.Context, _ string, _ string) ([]byte, error) {
	return exec.CommandContext(ctx, "agy", "usage", "--json").Output()
}

// execTitleCmd runs cmd in its own process group with WaitDelay so grandchild processes holding
// inherited stdout/stderr handles are killed on cancellation and cannot block cmd.Run().
func execTitleCmd(_ context.Context, cmd *exec.Cmd) ([]byte, error) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	} else {
		cp := *cmd.SysProcAttr
		cp.Setpgid = true
		cmd.SysProcAttr = &cp
	}
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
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

func runNativeAgyTitle(ctx context.Context, agyExe, workDir, prompt string) ([]byte, error) {
	bin := strings.TrimSpace(agyExe)
	if bin == "" {
		bin = "agy"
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
		cmd := exec.CommandContext(ctx, bin, args...)
		if workDir != "" {
			cmd.Dir = workDir
		}
		cmd.Stdin = bytes.NewReader(input)
		return execTitleCmd(ctx, cmd)
	}
	out, err := execOnce(preferredTitleModel)
	if ctx.Err() == nil && isModelSelectionError(out, err) {
		return execOnce("")
	}
	return out, err
}

func runAgyTitle(ctx context.Context, _, _, workDir, prompt string) ([]byte, error) {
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
		cmd := exec.CommandContext(ctx, "agy", args...)
		if workDir != "" {
			cmd.Dir = workDir
		}
		cmd.Stdin = bytes.NewReader(input)
		return execTitleCmd(ctx, cmd)
	}
	out, err := execOnce(preferredTitleModel)
	if ctx.Err() == nil && isModelSelectionError(out, err) {
		return execOnce("")
	}
	return out, err
}

func flashTaskbar(className string) error { return nil }

func openURL(u string) error { return nil }

func statWinPath(winPath string) (os.FileInfo, error) {
	for _, prefix := range []string{`\\wsl.localhost\agentdeck`, `\\wsl$\agentdeck`} {
		if len(winPath) >= len(prefix) && strings.EqualFold(winPath[:len(prefix)], prefix) {
			rest := winPath[len(prefix):]
			if rest == "" {
				return os.Stat("/")
			}
			if rest[0] == '\\' || rest[0] == '/' {
				posix := strings.ReplaceAll(rest, `\`, "/")
				return os.Stat(posix)
			}
		}
	}
	if len(winPath) >= 2 && isDriveLetter(winPath[0]) && winPath[1] == ':' && (len(winPath) == 2 || winPath[2] == '\\' || winPath[2] == '/') {
		drive := strings.ToLower(winPath[:1])
		rest := strings.TrimLeft(strings.ReplaceAll(winPath[2:], `\`, "/"), "/")
		if rest == "" {
			return os.Stat("/mnt/" + drive)
		}
		return os.Stat("/mnt/" + drive + "/" + rest)
	}
	if strings.HasPrefix(winPath, `\\`) {
		return nil, os.ErrNotExist
	}
	return os.Stat(winPath)
}

func isDriveLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
