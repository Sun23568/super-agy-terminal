package autotitle

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeJSONL(t *testing.T, path string, lines []string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func appendJSONL(t *testing.T, path string, lines []string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
}

func mustMarshalLine(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestExtractUserText(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "standard tagged user request with metadata",
			raw:  "<USER_REQUEST>\n修一下打包报错\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe current local time is: 2026-12-09\n</ADDITIONAL_METADATA>\n<USER_SETTINGS_CHANGE>\nchanged model\n</USER_SETTINGS_CHANGE>",
			want: "修一下打包报错",
		},
		{
			name: "multiple user request blocks joined",
			raw:  "<USER_REQUEST>\n第一段\n</USER_REQUEST>\n<USER_REQUEST>\n第二段\n</USER_REQUEST>",
			want: "第一段\n第二段",
		},
		{
			name: "untagged fallback strips metadata blocks",
			raw:  "  直接提问内容  \n<ADDITIONAL_METADATA>\ntime\n</ADDITIONAL_METADATA>\n<USER_SETTINGS_CHANGE>\nmodel\n</USER_SETTINGS_CHANGE>",
			want: "直接提问内容",
		},
		{
			name: "only metadata or whitespace returns empty",
			raw:  "   <ADDITIONAL_METADATA>\nonly meta\n</ADDITIONAL_METADATA>  ",
			want: "",
		},
		{
			name: "empty user request tag returns empty",
			raw:  "<USER_REQUEST>\n   \n</USER_REQUEST><ADDITIONAL_METADATA>x</ADDITIONAL_METADATA>",
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExtractUserText(tc.raw); got != tc.want {
				t.Fatalf("ExtractUserText() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUpdateScan_IncrementalUpToThreeTurnsWithAssistantContext(t *testing.T) {
	p := filepath.Join(t.TempDir(), "transcript.jsonl")
	var st ScanState

	// Turn 1 user input only (no assistant response yet).
	writeJSONL(t, p, []string{
		mustMarshalLine(t, map[string]any{
			"step_index": 0,
			"source":     "USER_EXPLICIT",
			"type":       "USER_INPUT",
			"content":    "<USER_REQUEST>\n实现对话自动总结标题\n</USER_REQUEST>\n<ADDITIONAL_METADATA>t1</ADDITIONAL_METADATA>",
		}),
	})
	turns, err := UpdateScan(&st, "c1", p)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 || turns[0].User != "实现对话自动总结标题" || turns[0].Assistant != "" || st.Complete {
		t.Fatalf("after turn 1: turns=%+v complete=%v", turns, st.Complete)
	}

	// Append tool-call PLANNER_RESPONSE (no content), text PLANNER_RESPONSE, blank USER_INPUT (skip), and Turn 2.
	longAssistant := strings.Repeat("回复内容", 100) // 400 runes -> truncated to MaxAssistantRunes (250)
	appendJSONL(t, p, []string{
		mustMarshalLine(t, map[string]any{
			"step_index": 1,
			"source":     "MODEL",
			"type":       "PLANNER_RESPONSE",
			"thinking":   "checking files",
			"tool_calls": []map[string]any{{"name": "read_file"}},
		}),
		mustMarshalLine(t, map[string]any{
			"step_index": 2,
			"source":     "MODEL",
			"type":       "PLANNER_RESPONSE",
			"content":    longAssistant,
		}),
		mustMarshalLine(t, map[string]any{
			"step_index": 3,
			"source":     "USER_EXPLICIT",
			"type":       "USER_INPUT",
			"content":    "<USER_REQUEST>   </USER_REQUEST>",
		}),
		mustMarshalLine(t, map[string]any{
			"step_index": 4,
			"source":     "USER_EXPLICIT",
			"type":       "USER_INPUT",
			"content":    "<USER_REQUEST>\n从第一条开始算，前三条可更新\n</USER_REQUEST>",
		}),
	})
	turns, err = UpdateScan(&st, "c1", p)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 || st.Complete {
		t.Fatalf("after turn 2: turns=%+v complete=%v", turns, st.Complete)
	}
	if gotRunes := len([]rune(turns[0].Assistant)); gotRunes > MaxAssistantRunes || !strings.HasSuffix(turns[0].Assistant, "…") {
		t.Fatalf("assistant truncation invalid: len=%d val=%q", gotRunes, turns[0].Assistant)
	}
	if turns[1].User != "从第一条开始算，前三条可更新" {
		t.Fatalf("turn 2 user = %q", turns[1].User)
	}

	// Append Turn 3 and Turn 4 -> caps at 3 and marks Complete=true.
	appendJSONL(t, p, []string{
		mustMarshalLine(t, map[string]any{
			"step_index": 5,
			"source":     "USER_EXPLICIT",
			"type":       "USER_INPUT",
			"content":    "<USER_REQUEST>\n直接用 agy 就行\n</USER_REQUEST>",
		}),
		mustMarshalLine(t, map[string]any{
			"step_index": 6,
			"source":     "USER_EXPLICIT",
			"type":       "USER_INPUT",
			"content":    "<USER_REQUEST>\n第四条不纳入\n</USER_REQUEST>",
		}),
	})
	turns, err = UpdateScan(&st, "c1", p)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 3 || !st.Complete || turns[2].User != "直接用 agy 就行" {
		t.Fatalf("after turn 3: turns=%+v complete=%v", turns, st.Complete)
	}
	offAfterComplete := st.Offset
	// Subsequent calls return cached 3 turns without advancing offset.
	turns2, err := UpdateScan(&st, "c1", p)
	if err != nil || len(turns2) != 3 || st.Offset != offAfterComplete {
		t.Fatalf("cached scan: turns=%+v off=%d want=%d err=%v", turns2, st.Offset, offAfterComplete, err)
	}
}

func TestUpdateScan_SkipsHugeToolLinesAndRespectsMaxScanBytes(t *testing.T) {
	// Case 1: >1.5 MiB tool output line between Turn 1 and Turn 2 is skipped cleanly.
	p1 := filepath.Join(t.TempDir(), "huge-line.jsonl")
	hugePayload := strings.Repeat("x", 1500*1024)
	writeJSONL(t, p1, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>第一条</USER_REQUEST>"}),
		mustMarshalLine(t, map[string]any{"source": "MODEL", "type": "GENERIC", "content": hugePayload}),
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>第二条</USER_REQUEST>"}),
	})
	var st1 ScanState
	turns, err := UpdateScan(&st1, "c-huge", p1)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 || turns[0].User != "第一条" || turns[1].User != "第二条" {
		t.Fatalf("huge line skipped improperly: %+v", turns)
	}

	// Case 2: File exceeding MaxScanBytes stops at budget and marks Complete=true.
	p2 := filepath.Join(t.TempDir(), "over-budget.jsonl")
	chunkLine := mustMarshalLine(t, map[string]any{"source": "MODEL", "type": "GENERIC", "content": strings.Repeat("y", 1024*1024)})
	lines := []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>预算内第一条</USER_REQUEST>"}),
	}
	for range 9 {
		lines = append(lines, chunkLine)
	}
	lines = append(lines, mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>预算外第二条</USER_REQUEST>"}))
	writeJSONL(t, p2, lines)

	var st2 ScanState
	turns2, err := UpdateScan(&st2, "c-cap", p2)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns2) != 1 || turns2[0].User != "预算内第一条" || !st2.Complete {
		t.Fatalf("budget cap not enforced: turns=%+v complete=%v scanned=%d", turns2, st2.Complete, st2.Scanned)
	}
}

func TestUpdateScan_HandlesTruncationRewriteAndConvSwitch(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.jsonl")
	var st ScanState
	if turns, err := UpdateScan(&st, "c1", missing); err != nil || len(turns) != 0 {
		t.Fatalf("missing file: turns=%+v err=%v", turns, err)
	}

	p := filepath.Join(dir, "transcript.jsonl")
	writeJSONL(t, p, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>原第一条内容很长用来拉大文件体积</USER_REQUEST>"}),
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>原第二条</USER_REQUEST>"}),
	})
	turns, err := UpdateScan(&st, "c1", p)
	if err != nil || len(turns) != 2 {
		t.Fatalf("initial = %+v err=%v", turns, err)
	}

	// Truncate & rewrite with shorter content -> re-scans from offset 0.
	writeJSONL(t, p, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>重写后第一条</USER_REQUEST>"}),
	})
	turns, err = UpdateScan(&st, "c1", p)
	if err != nil || len(turns) != 1 || turns[0].User != "重写后第一条" {
		t.Fatalf("after rewrite: turns=%+v err=%v", turns, err)
	}

	// Switching convID resets state completely.
	p2 := filepath.Join(dir, "transcript2.jsonl")
	writeJSONL(t, p2, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>新会话首条</USER_REQUEST>"}),
	})
	turns, err = UpdateScan(&st, "c2", p2)
	if err != nil || len(turns) != 1 || turns[0].User != "新会话首条" || st.ConvID != "c2" {
		t.Fatalf("after conv switch: turns=%+v st=%+v err=%v", turns, st, err)
	}
}
