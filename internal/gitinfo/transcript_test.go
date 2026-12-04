package gitinfo

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeTranscriptLine(t *testing.T, calls []map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"type":       "PLANNER_RESPONSE",
		"tool_calls": calls,
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func quoteArg(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestAnalyzeTranscriptLine_ToolCallSignals(t *testing.T) {
	mainRoot := `D:\project\superTer`
	wtFeatGD := `D:\project\superTer\.git\worktrees\feat`
	wtFeat2GD := `D:\project\superTer\.git\worktrees\feat-2`
	wts := []Worktree{
		{Path: mainRoot, GitDir: `D:\project\superTer\.git`, Branch: "main", IsMain: true},
		{Path: `D:\project\superTer\.worktrees\feat`, GitDir: wtFeatGD, Branch: "feat/a", IsMain: false},
		{Path: `D:\project\superTer\.worktrees\feat-2`, GitDir: wtFeat2GD, Branch: "feat/b", IsMain: false},
	}

	// edit_file in feat-2 (JSON-quoted arg string) switches to feat-2.
	line := makeTranscriptLine(t, []map[string]any{
		{"name": "edit_file", "args": map[string]string{"Path": quoteArg("/mnt/d/project/superTer/.worktrees/feat-2/app.go")}},
	})
	got, changed := AnalyzeTranscriptLine(line, mainRoot, wts, "")
	if !changed || got != wtFeat2GD {
		t.Fatalf("edit_file(feat-2) = (%q, %v), want (%q, true)", got, changed, wtFeat2GD)
	}

	// read_file in main repo keeps current worktree (no flicker).
	line = makeTranscriptLine(t, []map[string]any{
		{"name": "read_file", "args": map[string]string{"Path": quoteArg("/mnt/d/project/superTer/README.md")}},
	})
	got, changed = AnalyzeTranscriptLine(line, mainRoot, wts, wtFeat2GD)
	if changed || got != wtFeat2GD {
		t.Fatalf("read_file(main) = (%q, %v), want (%q, false)", got, changed, wtFeat2GD)
	}

	// run_command with read-only git status (no worktree path) keeps current worktree.
	line = makeTranscriptLine(t, []map[string]any{
		{"name": "run_command", "args": map[string]string{"CommandLine": quoteArg("git status && ls -la")}},
	})
	got, changed = AnalyzeTranscriptLine(line, mainRoot, wts, wtFeat2GD)
	if changed || got != wtFeat2GD {
		t.Fatalf("run_command(git status) = (%q, %v), want (%q, false)", got, changed, wtFeat2GD)
	}

	// run_command with git worktree add / cd / git -C switches to feat.
	for _, cmd := range []string{
		`git worktree add .worktrees/feat -b feat/a`,
		`cd .worktrees/feat && go test ./...`,
		`git -C D:\project\superTer\.worktrees\feat status`,
		`cd "/mnt/d/project/superTer/.worktrees/feat" && npm test`,
	} {
		line = makeTranscriptLine(t, []map[string]any{
			{"name": "run_command", "args": map[string]string{"CommandLine": quoteArg(cmd)}},
		})
		got, changed = AnalyzeTranscriptLine(line, mainRoot, wts, wtFeat2GD)
		if !changed || got != wtFeatGD {
			t.Fatalf("run_command(%q) = (%q, %v), want (%q, true)", cmd, got, changed, wtFeatGD)
		}
	}

	// Ambiguous run_command mentioning two distinct worktrees without cd/git -C/add is ignored.
	line = makeTranscriptLine(t, []map[string]any{
		{"name": "run_command", "args": map[string]string{"CommandLine": quoteArg("diff -ru .worktrees/feat .worktrees/feat-2")}},
	})
	got, changed = AnalyzeTranscriptLine(line, mainRoot, wts, wtFeat2GD)
	if changed || got != wtFeat2GD {
		t.Fatalf("ambiguous diff = (%q, %v), want (%q, false)", got, changed, wtFeat2GD)
	}

	// git worktree remove / rm -rf targeting active worktree clears back to "".
	for _, cmd := range []string{
		`git worktree remove .worktrees/feat`,
		`rm -rf /mnt/d/project/superTer/.worktrees/feat`,
	} {
		line = makeTranscriptLine(t, []map[string]any{
			{"name": "run_command", "args": map[string]string{"CommandLine": quoteArg(cmd)}},
		})
		got, changed = AnalyzeTranscriptLine(line, mainRoot, wts, wtFeatGD)
		if !changed || got != "" {
			t.Fatalf("remove cmd(%q) = (%q, %v), want (\"\", true)", cmd, got, changed)
		}
	}

	// write_file in main repo clears back to "".
	line = makeTranscriptLine(t, []map[string]any{
		{"name": "write_file", "args": map[string]string{"Path": quoteArg("/mnt/d/project/superTer/docs/note.md")}},
	})
	got, changed = AnalyzeTranscriptLine(line, mainRoot, wts, wtFeatGD)
	if !changed || got != "" {
		t.Fatalf("write_file(main) = (%q, %v), want (\"\", true)", got, changed)
	}

	// Main-repo git mutation without worktree path clears back to "".
	for _, cmd := range []string{
		`git merge feat/a`,
		`git checkout main`,
		`git switch main`,
		`git commit -m "merge"`,
	} {
		line = makeTranscriptLine(t, []map[string]any{
			{"name": "run_command", "args": map[string]string{"CommandLine": quoteArg(cmd)}},
		})
		got, changed = AnalyzeTranscriptLine(line, mainRoot, wts, wtFeatGD)
		if !changed || got != "" {
			t.Fatalf("main git mutation(%q) = (%q, %v), want (\"\", true)", cmd, got, changed)
		}
	}
}

func TestUpdateTranscriptWorktree_IncrementalTruncateConvSwitchAndTailCap(t *testing.T) {
	tmp := t.TempDir()
	mainRoot := filepath.Join(tmp, "repo")
	wtFeatGD := filepath.Join(mainRoot, ".git", "worktrees", "feat")
	wtFeat2GD := filepath.Join(mainRoot, ".git", "worktrees", "feat-2")
	wts := []Worktree{
		{Path: mainRoot, GitDir: filepath.Join(mainRoot, ".git"), Branch: "main", IsMain: true},
		{Path: filepath.Join(mainRoot, ".worktrees", "feat"), GitDir: wtFeatGD, Branch: "feat/a", IsMain: false},
		{Path: filepath.Join(mainRoot, ".worktrees", "feat-2"), GitDir: wtFeat2GD, Branch: "feat/b", IsMain: false},
	}

	trPath := filepath.Join(tmp, "transcript.jsonl")
	l1 := append(makeTranscriptLine(t, []map[string]any{
		{"name": "edit_file", "args": map[string]string{"Path": quoteArg(filepath.Join(mainRoot, ".worktrees", "feat", "a.go"))}},
	}), '\n')
	if err := os.WriteFile(trPath, l1, 0o644); err != nil {
		t.Fatal(err)
	}

	var st TranscriptState
	got, err := UpdateTranscriptWorktree(&st, "conv-1", trPath, mainRoot, wts)
	if err != nil || got != wtFeatGD {
		t.Fatalf("initial update = (%q, %v), want (%q, nil)", got, err, wtFeatGD)
	}
	off1 := st.Offset
	if off1 != int64(len(l1)) {
		t.Fatalf("offset after first read = %d, want %d", off1, len(l1))
	}

	// Incremental append switches to feat-2.
	l2 := append(makeTranscriptLine(t, []map[string]any{
		{"name": "run_command", "args": map[string]string{"CommandLine": quoteArg("cd .worktrees/feat-2 && go test ./...")}},
	}), '\n')
	f, err := os.OpenFile(trPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(l2); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	got, err = UpdateTranscriptWorktree(&st, "conv-1", trPath, mainRoot, wts)
	if err != nil || got != wtFeat2GD {
		t.Fatalf("incremental update = (%q, %v), want (%q, nil)", got, err, wtFeat2GD)
	}
	if st.Offset != int64(len(l1)+len(l2)) {
		t.Fatalf("offset after append = %d, want %d", st.Offset, len(l1)+len(l2))
	}

	// Truncation/rewrite triggers rescan from start.
	rewritten := append(makeTranscriptLine(t, []map[string]any{
		{"name": "write_file", "args": map[string]string{"Path": quoteArg(filepath.Join(mainRoot, ".worktrees", "feat", "new.go"))}},
	}), '\n')
	if err := os.WriteFile(trPath, rewritten, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = UpdateTranscriptWorktree(&st, "conv-1", trPath, mainRoot, wts)
	if err != nil || got != wtFeatGD {
		t.Fatalf("after truncation = (%q, %v), want (%q, nil)", got, err, wtFeatGD)
	}

	// Switching convID resets state; missing transcript file yields "".
	got, err = UpdateTranscriptWorktree(&st, "conv-2", filepath.Join(tmp, "missing.jsonl"), mainRoot, wts)
	if err != nil || got != "" || st.Offset != 0 || st.ConvID != "conv-2" {
		t.Fatalf("after conv switch = (%q, %v, off=%d, conv=%q), want empty reset", got, err, st.Offset, st.ConvID)
	}

	// Large transcript (> MaxInitialTranscriptScan) scans only the trailing 2 MiB and skips partial leading line.
	bigPath := filepath.Join(tmp, "big.jsonl")
	filler := `{"type":"GENERIC","content":"` + strings.Repeat("x", 1024) + `"}` + "\n"
	var sb strings.Builder
	// First line mentions feat-2 (outside trailing 2 MiB window), trailing line mentions feat.
	sb.Write(makeTranscriptLine(t, []map[string]any{
		{"name": "edit_file", "args": map[string]string{"Path": quoteArg(filepath.Join(mainRoot, ".worktrees", "feat-2", "old.go"))}},
	}))
	sb.WriteByte('\n')
	for int64(sb.Len()) < MaxInitialTranscriptScan+200*1024 {
		sb.WriteString(filler)
	}
	sb.Write(makeTranscriptLine(t, []map[string]any{
		{"name": "edit_file", "args": map[string]string{"Path": quoteArg(filepath.Join(mainRoot, ".worktrees", "feat", "tail.go"))}},
	}))
	sb.WriteByte('\n')
	if err := os.WriteFile(bigPath, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	var bigState TranscriptState
	got, err = UpdateTranscriptWorktree(&bigState, "conv-big", bigPath, mainRoot, wts)
	if err != nil || got != wtFeatGD {
		t.Fatalf("large tail scan = (%q, %v), want (%q, nil)", got, err, wtFeatGD)
	}
	if bigState.Offset != int64(sb.Len()) {
		t.Fatalf("large tail scan offset = %d, want %d", bigState.Offset, sb.Len())
	}
}

func TestAnalyzeTranscriptLine_RemoveUnrelatedWorktreeKeepsActive(t *testing.T) {
	mainRoot := `D:\project\superTer`
	wtFeat2GD := `D:\project\superTer\.git\worktrees\feat-2`
	// feat was already removed from disk before transcript scanning, so only main and feat-2 remain.
	wts := []Worktree{
		{Path: mainRoot, GitDir: `D:\project\superTer\.git`, Branch: "main", IsMain: true},
		{Path: `D:\project\superTer\.worktrees\feat-2`, GitDir: wtFeat2GD, Branch: "feat/b", IsMain: false},
	}

	for _, cmd := range []string{
		`git worktree remove .worktrees/feat`,
		`git worktree remove --force /mnt/d/project/superTer/.worktrees/feat`,
		`git worktree prune`,
		`rm -rf .worktrees/feat`,
	} {
		line := makeTranscriptLine(t, []map[string]any{
			{"name": "run_command", "args": map[string]string{"CommandLine": quoteArg(cmd)}},
		})
		got, changed := AnalyzeTranscriptLine(line, mainRoot, wts, wtFeat2GD)
		if changed || got != wtFeat2GD {
			t.Fatalf("unrelated removal %q = (%q, %v), want (%q, false)", cmd, got, changed, wtFeat2GD)
		}
	}

	// Removing the actively tracked worktree still clears it.
	line := makeTranscriptLine(t, []map[string]any{
		{"name": "run_command", "args": map[string]string{"CommandLine": quoteArg("git worktree remove .worktrees/feat-2")}},
	})
	got, changed := AnalyzeTranscriptLine(line, mainRoot, wts, wtFeat2GD)
	if !changed || got != "" {
		t.Fatalf("active removal = (%q, %v), want (\"\", true)", got, changed)
	}
}
