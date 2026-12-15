package perm

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	cases := []struct {
		in      string
		want    Policy
		wantErr bool
	}{
		{"", PolicyAuto, false},
		{" AUTO ", PolicyAuto, false},
		{"allow_all", PolicyAllowAll, false},
		{"ask", PolicyAsk, false},
		{"deny", PolicyDeny, false},
		{"invalid", "", true},
	}
	for _, tc := range cases {
		got, err := Normalize(tc.in)
		if (err != nil) != tc.wantErr {
			t.Fatalf("Normalize(%q) err=%v wantErr=%v", tc.in, err, tc.wantErr)
		}
		if got != tc.want {
			t.Fatalf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMergeWSLENV(t *testing.T) {
	if got := MergeWSLENV("", "SUPERTER_PANE_ID", "SUPERTER_PERM_DIR"); got != "SUPERTER_PANE_ID:SUPERTER_PERM_DIR" {
		t.Fatalf("got %q", got)
	}
	if got := MergeWSLENV("WT_SESSION::FOO/u:superter_pane_id/u", "SUPERTER_PANE_ID", "SUPERTER_PERM_DIR"); got != "WT_SESSION:FOO/u:superter_pane_id/u:SUPERTER_PERM_DIR" {
		t.Fatalf("got %q", got)
	}
}

func TestWriteAndRemovePanePolicy(t *testing.T) {
	dir := t.TempDir()
	if err := WritePanePolicy(dir, "p1", PolicyAllowAll); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(FilePathWin(dir, "p1"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "allow_all\n" {
		t.Fatalf("got %q", string(got))
	}
	RemovePanePolicy(dir, "p1")
	if _, err := os.Stat(FilePathWin(dir, "p1")); !os.IsNotExist(err) {
		t.Fatalf("expected removed, err=%v", err)
	}
}

func TestEnsureHooksConfigMergesAndPreservesExisting(t *testing.T) {
	dir := t.TempDir()
	hooksPath := filepath.Join(dir, "hooks.json")
	initial := `{
  "user-custom-hook": {
    "PostToolUse": [
      {
        "matcher": "run_command",
        "hooks": [{"type": "command", "command": "./lint.sh"}]
      }
    ]
  }
}`
	if err := os.WriteFile(hooksPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	changed, err := EnsureHooksConfig(hooksPath, "/mnt/c/superTer/shim/perm-hook.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected changed=true on first install")
	}

	// Second call must be idempotent.
	changed, err = EnsureHooksConfig(hooksPath, "/mnt/c/superTer/shim/perm-hook.sh")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("expected changed=false on repeat install")
	}

	raw, err := os.ReadFile(hooksPath)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if _, ok := parsed["user-custom-hook"]; !ok {
		t.Fatal("lost existing user-custom-hook")
	}
	if _, ok := parsed[HookName]; !ok {
		t.Fatalf("missing %s entry", HookName)
	}
}

func TestEnsureHooksConfigDoesNotOverwriteCorruptFile(t *testing.T) {
	dir := t.TempDir()
	hooksPath := filepath.Join(dir, "hooks.json")
	corrupt := "{ not valid json"
	if err := os.WriteFile(hooksPath, []byte(corrupt), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureHooksConfig(hooksPath, "/mnt/c/superTer/shim/perm-hook.sh"); err == nil {
		t.Fatal("expected error for corrupt json")
	}
	got, _ := os.ReadFile(hooksPath)
	if string(got) != corrupt {
		t.Fatalf("corrupt file was modified: %q", string(got))
	}
}

func TestInstallHookScriptUsesLF(t *testing.T) {
	dir := t.TempDir()
	p, err := InstallHookScript(dir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("\r")) {
		t.Fatal("hook script must use pure LF line endings for WSL sh")
	}
}

func TestHookScriptBehaviorOnPOSIX(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh test runs on Linux/macOS")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh unavailable")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq unavailable")
	}

	dir := t.TempDir()
	shimDir := filepath.Join(dir, "shim")
	scriptPath, err := InstallHookScript(shimDir)
	if err != nil {
		t.Fatal(err)
	}
	permDir := filepath.Join(dir, "panes")

	runHook := func(paneID string, stdinJSON string) map[string]any {
		t.Helper()
		cmd := exec.Command("sh", scriptPath)
		env := append([]string{}, os.Environ()...)
		if paneID != "" {
			env = append(env, "SUPERTER_PANE_ID="+paneID, "SUPERTER_PERM_DIR="+permDir)
		}
		cmd.Env = env
		cmd.Stdin = strings.NewReader(stdinJSON)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("hook failed: %v, out=%s", err, string(out))
		}
		var res map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(out), &res); err != nil {
			t.Fatalf("invalid json output %q: %v", string(out), err)
		}
		return res
	}

	cmdPayload := `{"cwd":"/ws","workspacePaths":["/ws"],"artifactDirectoryPath":"/brain/c1","toolCall":{"name":"run_command","args":{"CommandLine":"ls","BypassSandbox":true}}}`
	readInsidePayload := `{"cwd":"/ws","workspacePaths":["/ws"],"artifactDirectoryPath":"/brain/c1","toolCall":{"name":"read_file","args":{"Path":"/ws/src/main.go"}}}`
	readOutsidePayload := `{"cwd":"/ws","workspacePaths":["/ws"],"artifactDirectoryPath":"/brain/c1","toolCall":{"name":"read_file","args":{"Path":"/etc/passwd"}}}`
	readTraversalPayload := `{"cwd":"/ws","workspacePaths":["/ws"],"artifactDirectoryPath":"/brain/c1","toolCall":{"name":"read_file","args":{"Path":"/ws/../etc/passwd"}}}`
	readSkillPayload := `{"cwd":"/ws","workspacePaths":["/ws"],"artifactDirectoryPath":"/brain/c1","toolCall":{"name":"read_file","args":{"Path":"/home/agentdeck/.gemini/config/skills/foo/SKILL.md"}}}`
	writePayload := `{"cwd":"/ws","workspacePaths":["/ws"],"artifactDirectoryPath":"/brain/c1","toolCall":{"name":"write_file","args":{"Path":"/ws/a.txt"}}}`
	editPayload := `{"cwd":"/ws","workspacePaths":["/ws"],"artifactDirectoryPath":"/brain/c1","toolCall":{"name":"edit_file","args":{"Path":"/ws/a.txt"}}}`
	mcpPayload := `{"cwd":"/ws","workspacePaths":["/ws"],"artifactDirectoryPath":"/brain/c1","toolCall":{"name":"mcp_github_list","args":{}}}`
	stepsPayload := `{"cwd":"/ws","workspacePaths":["/ws"],"artifactDirectoryPath":"/brain/c1","toolCall":{"name":"update_steps","args":{}}}`

	// 1. Unset env -> passthrough {}
	if res := runHook("", cmdPayload); len(res) != 0 {
		t.Fatalf("unset env got %v, want {}", res)
	}

	// 2. Missing .perm file -> passthrough {}
	if res := runHook("p-missing", cmdPayload); len(res) != 0 {
		t.Fatalf("missing file got %v, want {}", res)
	}

	// 3. auto -> passthrough {}
	if err := WritePanePolicy(dir, "p1", PolicyAuto); err != nil {
		t.Fatal(err)
	}
	if res := runHook("p1", cmdPayload); len(res) != 0 {
		t.Fatalf("auto got %v, want {}", res)
	}

	// 4. allow_all -> auto_approve
	if err := WritePanePolicy(dir, "p1", PolicyAllowAll); err != nil {
		t.Fatal(err)
	}
	if res := runHook("p1", cmdPayload); res["decision"] != "auto_approve" {
		t.Fatalf("allow_all got %v", res)
	}

	// 5. ask -> ask
	if err := WritePanePolicy(dir, "p1", PolicyAsk); err != nil {
		t.Fatal(err)
	}
	if res := runHook("p1", cmdPayload); res["decision"] != "ask" {
		t.Fatalf("ask got %v", res)
	}

	// 6. deny (read-only protection mode)
	if err := WritePanePolicy(dir, "p1", PolicyDeny); err != nil {
		t.Fatal(err)
	}
	// Allowed: workspace read, skill read, update_steps
	for name, payload := range map[string]string{
		"readInside": readInsidePayload,
		"readSkill":  readSkillPayload,
		"steps":      stepsPayload,
	} {
		if res := runHook("p1", payload); len(res) != 0 {
			t.Fatalf("deny mode %s should allow, got %v", name, res)
		}
	}
	// Denied: run_command, write_file, edit_file, mcp, read outside, traversal
	for name, payload := range map[string]string{
		"cmd":           cmdPayload,
		"write":         writePayload,
		"edit":          editPayload,
		"mcp":           mcpPayload,
		"readOutside":   readOutsidePayload,
		"readTraversal": readTraversalPayload,
	} {
		res := runHook("p1", payload)
		if res["decision"] != "deny" {
			t.Fatalf("deny mode %s should deny, got %v", name, res)
		}
		if reason, _ := res["reason"].(string); !strings.Contains(reason, "默认不通过") {
			t.Fatalf("deny mode %s unexpected reason: %q", name, reason)
		}
	}
}
