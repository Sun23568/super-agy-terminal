package autotitle

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildStreamJSONInput(t *testing.T) {
	b, err := BuildStreamJSONInput("第一行\n第二行 \"引号\"")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(b), "\n") {
		t.Fatalf("expected trailing newline: %q", string(b))
	}
	var decoded struct {
		Event   string `json:"event"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatalf("invalid json: %v (%s)", err, string(b))
	}
	if decoded.Event != "user" || decoded.Message.Content != "第一行\n第二行 \"引号\"" {
		t.Fatalf("decoded = %+v", decoded)
	}
}

func TestBuildPrompt(t *testing.T) {
	p := BuildPrompt([]Turn{
		{User: "帮我修一下 superTer 打包报错", Assistant: "先查看 scripts/build.sh 的输出。"},
		{User: "日志提示缺少 CGO"},
	})
	for _, want := range []string{
		"<conversation>",
		"</conversation>",
		"帮我修一下 superTer 打包报错",
		"先查看 scripts/build.sh 的输出。",
		"日志提示缺少 CGO",
		"只输出",
		"工具",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("BuildPrompt missing %q:\n%s", want, p)
		}
	}
}

func TestParseAndSanitizeOutput(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{
			name: "stream-json ndjson with init step_update and result",
			raw: strings.Join([]string{
				`{"event":"init","conversation_id":"bbff80f5-6ad4-47cf-bd26-f28585b599da","init":{"model":"gemini-4-carbon-low"}}`,
				`{"event":"step_update","step_update":{"step_index":0,"state":"DONE","step_type":"user_input"}}`,
				`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"对话标题自动生成"}}`,
				`{"event":"result","result":{"conversation_id":"bbff80f5-6ad4-47cf-bd26-f28585b599da","status":"SUCCESS","response":"对话标题自动生成规则\n","duration_seconds":3.5}}`,
			}, "\n"),
			want: "对话标题自动生成规则",
		},
		{
			name: "stream-json ndjson error result",
			raw: strings.Join([]string{
				`{"event":"init","conversation_id":"c1"}`,
				`error: invalid model selection`,
				`{"event":"result","result":{"conversation_id":"c1","status":"ERROR","response":"","error":"invalid model selection"}}`,
			}, "\n"),
			wantErr: true,
		},
		{
			name: "stream-json ndjson without result event rejected",
			raw: strings.Join([]string{
				`{"event":"init","conversation_id":"c1","init":{"model":"gemini-4-carbon-low"}}`,
				`{"event":"step_update","step_update":{"step_index":0,"state":"DONE","step_type":"user_input"}}`,
			}, "\n"),
			wantErr: true,
		},
		{
			name: "json with ansi spinner and quotes",
			raw:  "\x1b[32m⠋\x1b[0m {\"status\":\"SUCCESS\",\"response\":\"「对话标题自动总结。」\"}",
			want: "对话标题自动总结",
		},
		{
			name: "json result field",
			raw:  `{"result":"  Title: Fix build script!  "}`,
			want: "Fix build script",
		},
		{
			name:    "json error status",
			raw:     `{"status":"ERROR","error":"quota exceeded"}`,
			wantErr: true,
		},
		{
			name: "plain text with markdown code fence and prefix",
			raw:  "```text\n标题：  修打包脚本报错！\n补充说明不应出现\n```",
			want: "修打包脚本报错",
		},
		{
			name: "truncates over 24 runes",
			raw:  `{"response":"这是一个非常非常非常非常非常非常非常非常非常长的对话标题内容"}`,
			want: "这是一个非常非常非常非常非常非常非常非常非常长…",
		},
		{
			name:    "empty output rejected",
			raw:     "   \n\t ",
			wantErr: true,
		},
		{
			name:    "single rune rejected",
			raw:     `{"response":"a"}`,
			wantErr: true,
		},
		{
			name:    "punctuation only rejected",
			raw:     "...",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseAndSanitizeOutput([]byte(tc.raw))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if len([]rune(got)) > MaxTitleRunes {
				t.Fatalf("title exceeds %d runes: %q", MaxTitleRunes, got)
			}
		})
	}
}
