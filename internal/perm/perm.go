package perm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Policy controls how agy PreToolUse permission requests are handled for a pane.
type Policy string

const (
	PolicyAuto     Policy = "auto"
	PolicyAllowAll Policy = "allow_all"
	PolicyAsk      Policy = "ask"
	PolicyDeny     Policy = "deny"
)

// HookName is the dedicated top-level key managed by superTer inside hooks.json.
const HookName = "superter-permission-policy"

// DefaultNotificationTimeoutSeconds is injected into non-daemon run_command tool calls
// that omit NotificationTimeoutSeconds so background commands cannot stall silently.
const DefaultNotificationTimeoutSeconds = 30

// Valid reports whether p is a supported permission policy.
func Valid(p Policy) bool {
	switch p {
	case PolicyAuto, PolicyAllowAll, PolicyAsk, PolicyDeny:
		return true
	default:
		return false
	}
}

// Normalize trims and lowercases raw and validates it as a supported Policy.
func Normalize(raw string) (Policy, error) {
	p := Policy(strings.ToLower(strings.TrimSpace(raw)))
	if p == "" {
		return PolicyAuto, nil
	}
	if !Valid(p) {
		return "", fmt.Errorf("无效的权限标准：%q", raw)
	}
	return p, nil
}

// FilePathWin returns the Windows path to a pane's per-pane permission policy file.
func FilePathWin(dataDir, paneID string) string {
	return filepath.Join(dataDir, "panes", paneID+".perm")
}

// WritePanePolicy atomically writes p to the pane's .perm file.
func WritePanePolicy(dataDir, paneID string, p Policy) error {
	if !Valid(p) {
		return fmt.Errorf("无效的权限标准：%q", p)
	}
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(paneID) == "" {
		return nil
	}
	dst := FilePathWin(dataDir, paneID)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(dst, []byte(string(p)+"\n"), 0o644)
}

// RemovePanePolicy deletes a pane's .perm file and any temporary sibling.
func RemovePanePolicy(dataDir, paneID string) {
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(paneID) == "" {
		return
	}
	dst := FilePathWin(dataDir, paneID)
	_ = os.Remove(dst)
	_ = os.Remove(dst + ".tmp")
}

// HookScriptPathWin returns the Windows path to the installed POSIX hook script.
func HookScriptPathWin(shimDir string) string {
	return filepath.Join(shimDir, "perm-hook.sh")
}

// HookScriptPathWSL returns the WSL path to the installed POSIX hook script.
func HookScriptPathWSL(shimDirWSL string) string {
	return strings.TrimRight(shimDirWSL, "/") + "/perm-hook.sh"
}

// HookScriptContent returns the POSIX sh PreToolUse hook script (LF line endings).
func HookScriptContent() string {
	return strings.Join([]string{
		"#!/bin/sh",
		"# Managed by superTer. Controls per-pane agy PreToolUse permission policy and run_command anti-hang guard.",
		`if [ -z "${SUPERTER_PANE_ID:-}" ] || [ -z "${SUPERTER_PERM_DIR:-}" ]; then`,
		`  printf '{}\n'`,
		`  exit 0`,
		`fi`,
		`POLICY_FILE="${SUPERTER_PERM_DIR%/}/${SUPERTER_PANE_ID}.perm"`,
		`if [ ! -f "$POLICY_FILE" ]; then`,
		`  printf '{}\n'`,
		`  exit 0`,
		`fi`,
		`POLICY="$(tr -d '\r\n \t' < "$POLICY_FILE" 2>/dev/null || true)"`,
		`emit_with_guard() {`,
		`  _decision="$1"`,
		`  if command -v jq >/dev/null 2>&1; then`,
		`    jq -c --arg decision "$_decision" --argjson defTimeout ` + fmt.Sprintf("%d", DefaultNotificationTimeoutSeconds) + ` '`,
		`      def needs_exe_guard($cmd):`,
		`        ($cmd | type == "string") and ($cmd != "") and`,
		`        ($cmd | test("(^|[\\s/\\\\\"\u0027=;(&|])[^\\s/\\\\\"\u0027=;(&|]+\\.exe(\\s|[\"\u0027&|;)]|$)"; "i")) and`,
		`        ($cmd | test("^[ \\t]*exec[ \\t]+<[ \\t]*/dev/null([ \\t;]|\\r?\\n|$)") | not);`,
		`      def cmd_overwrite:`,
		`        if ((.toolCall.name // "") == "run_command") then`,
		`          (.toolCall.args // {}) as $a |`,
		`          (($a.IsDaemon // false) == true) as $daemon |`,
		`          ($a.CommandLine // "") as $cmd |`,
		`          (`,
		`            {}`,
		`            + (if ($daemon | not) and (($a.NotificationTimeoutSeconds // 0) | (type != "number" or . <= 0)) then`,
		`                {"NotificationTimeoutSeconds": $defTimeout}`,
		`               else {} end)`,
		`            + (if ($daemon | not) and needs_exe_guard($cmd) then`,
		`                {"CommandLine": ("exec < /dev/null\n" + $cmd)}`,
		`               else {} end)`,
		`          )`,
		`        else`,
		`          {}`,
		`        end;`,
		`      cmd_overwrite as $ow |`,
		`      (if $decision != "" then {"decision": $decision} else {} end)`,
		`      + (if ($ow | length) > 0 then {"overwrite": $ow} else {} end)`,
		`    ' 2>/dev/null && exit 0`,
		`  fi`,
		`  if [ -n "$_decision" ]; then`,
		`    printf '{"decision":"%s"}\n' "$_decision"`,
		`  else`,
		`    printf '{}\n'`,
		`  fi`,
		`  exit 0`,
		`}`,
		`case "$POLICY" in`,
		`  ""|auto)`,
		`    emit_with_guard ""`,
		`    ;;`,
		`  allow_all)`,
		`    emit_with_guard "auto_approve"`,
		`    ;;`,
		`  ask)`,
		`    emit_with_guard "ask"`,
		`    ;;`,
		`  deny)`,
		`    if command -v jq >/dev/null 2>&1; then`,
		`      jq -c '`,
		`        def norm: if . == "/" then "/" else sub("/+$"; "") end;`,
		`        def has_dotdot: (split("/") | any(. == ".."));`,
		`        def under_root($p; $r):`,
		`          ($r | type == "string") and ($r != "") and (($r | norm) as $nr | ($p == $nr) or ($p | startswith($nr + "/")));`,
		`        def safe_skill_path($p):`,
		`          ($p | test("^/home/[^/]+/\\.gemini/(antigravity-cli/builtin|config/(skills|rules))(/|$)"));`,
		`        def readonly_path_ok($p; $roots):`,
		`          if ($p | type != "string") or ($p == "") then true`,
		`          elif ($p | has_dotdot) then false`,
		`          elif ($p | startswith("/") | not) then true`,
		`          elif safe_skill_path($p) then true`,
		`          else ($roots | any(. as $r | under_root($p; $r)))`,
		`          end;`,
		`        (.toolCall.name // "") as $name |`,
		`        if ($name == "update_steps" or $name == "ask_question" or $name == "notify_user") then`,
		`          {}`,
		`        elif ($name == "read_file" or $name == "view_file" or $name == "view_file_outline" or $name == "view_code_item" or $name == "find_by_name" or $name == "grep_search" or $name == "list_dir" or $name == "glob" or $name == "grep" or $name == "ls") then`,
		`          ((.toolCall.args // {}) | (.Path // .path // .AbsolutePath // .File // .file // .SearchPath // .searchPath // .SearchDirectory // .DirectoryPath // .directoryPath // "")) as $p |`,
		`          (((.workspacePaths // []) + [(.cwd // ""), (.artifactDirectoryPath // ""), "/tmp"]) | map(select(type == "string" and length > 0))) as $roots |`,
		`          if readonly_path_ok($p; $roots) then`,
		`            {}`,
		`          else`,
		`            {"decision":"deny","reason":"当前格子处于「默认不通过」只读模式，已拒绝访问工作区外的路径。"}`,
		`          end`,
		`        else`,
		`          {"decision":"deny","reason":("当前格子处于「默认不通过」只读模式，已拒绝执行该操作（" + (if $name == "" then "unknown" else $name end) + "）。")}`,
		`        end`,
		`      ' 2>/dev/null || printf '{"decision":"deny","reason":"当前格子处于「默认不通过」只读模式，已拒绝执行该操作。"}\n'`,
		`    else`,
		`      printf '{"decision":"deny","reason":"当前格子处于「默认不通过」只读模式，已拒绝执行该操作。"}\n'`,
		`    fi`,
		`    exit 0`,
		`    ;;`,
		`  *)`,
		`    emit_with_guard ""`,
		`    ;;`,
		`esac`,
	}, "\n") + "\n"
}

// InstallHookScript writes perm-hook.sh into shimDir when missing or changed.
func InstallHookScript(shimDir string) (string, error) {
	if err := os.MkdirAll(shimDir, 0o755); err != nil {
		return "", err
	}
	p := HookScriptPathWin(shimDir)
	want := []byte(HookScriptContent())
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, want) {
		return p, nil
	}
	if err := writeFileAtomic(p, want, 0o755); err != nil {
		return "", err
	}
	return p, nil
}

// BashEnvScriptPathWin returns the Windows path to the installed WSL BASH_ENV script.
func BashEnvScriptPathWin(shimDir string) string {
	return filepath.Join(shimDir, "wsl-bash-env.sh")
}

// BashEnvPathWSL returns the WSL path to the installed WSL BASH_ENV script.
func BashEnvPathWSL(shimDirWSL string) string {
	return strings.TrimRight(shimDirWSL, "/") + "/wsl-bash-env.sh"
}

// BashEnvScriptContent returns the WSL BASH_ENV snippet (pure LF) that prepends
// native Linux toolchains to PATH and defaults Python output to unbuffered.
func BashEnvScriptContent() string {
	return strings.Join([]string{
		"# Managed by superTer. Prepends native Linux toolchains to PATH in non-interactive WSL bash shells.",
		`for _st_d in "/opt/node-agentdeck/bin" "$HOME/.local/go/bin" "$HOME/.local/bin"; do`,
		`  if [ -d "$_st_d" ]; then`,
		`    case ":${PATH:-}:" in`,
		`      *":$_st_d:"*) ;;`,
		`      *) PATH="$_st_d${PATH:+:$PATH}" ;;`,
		`    esac`,
		`  fi`,
		`done`,
		`unset _st_d`,
		`export PATH`,
		`export PYTHONUNBUFFERED="${PYTHONUNBUFFERED:-1}"`,
	}, "\n") + "\n"
}

// InstallBashEnvScript writes wsl-bash-env.sh into shimDir when missing or changed.
func InstallBashEnvScript(shimDir string) (string, error) {
	if err := os.MkdirAll(shimDir, 0o755); err != nil {
		return "", err
	}
	p := BashEnvScriptPathWin(shimDir)
	want := []byte(BashEnvScriptContent())
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, want) {
		return p, nil
	}
	if err := writeFileAtomic(p, want, 0o644); err != nil {
		return "", err
	}
	return p, nil
}

type hookHandler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

type hookMatcherGroup struct {
	Matcher string        `json:"matcher"`
	Hooks   []hookHandler `json:"hooks"`
}

type managedHookSpec struct {
	PreToolUse []hookMatcherGroup `json:"PreToolUse"`
}

// EnsureHooksConfig merges superTer's PreToolUse hook entry into hooksJSONPath
// without disturbing any other user-defined hooks.
func EnsureHooksConfig(hooksJSONPath, hookScriptWSL string) (bool, error) {
	if strings.TrimSpace(hooksJSONPath) == "" || strings.TrimSpace(hookScriptWSL) == "" {
		return false, nil
	}
	top := map[string]json.RawMessage{}
	if data, err := os.ReadFile(hooksJSONPath); err == nil {
		trimmed := bytes.TrimSpace(data)
		if len(trimmed) > 0 {
			if err := json.Unmarshal(trimmed, &top); err != nil {
				return false, fmt.Errorf("解析 hooks.json 失败（未覆盖原文件）：%w", err)
			}
			if top == nil {
				top = map[string]json.RawMessage{}
			}
		}
	} else if !os.IsNotExist(err) {
		return false, fmt.Errorf("读取 hooks.json 失败：%w", err)
	}

	desired := managedHookSpec{
		PreToolUse: []hookMatcherGroup{
			{
				Matcher: "*",
				Hooks: []hookHandler{
					{
						Type:    "command",
						Command: `sh "` + strings.ReplaceAll(hookScriptWSL, `"`, `\"`) + `"`,
						Timeout: 10,
					},
				},
			},
		},
	}
	wantRaw, err := json.Marshal(desired)
	if err != nil {
		return false, err
	}

	if existing, ok := top[HookName]; ok {
		var cur managedHookSpec
		if err := json.Unmarshal(existing, &cur); err == nil {
			if curRaw, err := json.Marshal(cur); err == nil && bytes.Equal(curRaw, wantRaw) {
				return false, nil
			}
		}
	}

	top[HookName] = json.RawMessage(wantRaw)
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return false, err
	}
	out = append(out, '\n')
	if err := os.MkdirAll(filepath.Dir(hooksJSONPath), 0o755); err != nil {
		return false, fmt.Errorf("创建 hooks.json 目录失败：%w", err)
	}
	if err := writeFileAtomic(hooksJSONPath, out, 0o644); err != nil {
		return false, fmt.Errorf("写入 hooks.json 失败：%w", err)
	}
	return true, nil
}

// MergeWSLENV ensures each entry in add is present in a Windows WSLENV value,
// preserving existing entries and flags without duplicating keys.
func MergeWSLENV(existing string, add ...string) string {
	var parts []string
	seen := map[string]bool{}
	for _, raw := range strings.Split(existing, ":") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		key := wslEnvKey(raw)
		if key != "" {
			seen[key] = true
		}
		parts = append(parts, raw)
	}
	for _, raw := range add {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		key := wslEnvKey(raw)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		parts = append(parts, raw)
	}
	return strings.Join(parts, ":")
}

func wslEnvKey(entry string) string {
	if i := strings.IndexByte(entry, '/'); i >= 0 {
		entry = entry[:i]
	}
	return strings.ToUpper(strings.TrimSpace(entry))
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		// On Windows / WSL 9P shares, renaming over an existing file can fail; fall back to direct write.
		_ = os.Remove(tmp)
		return os.WriteFile(path, data, mode)
	}
	return nil
}
