package filelink

import "testing"

func TestToWindows(t *testing.T) {
	cases := []struct {
		name    string
		baseDir string
		input   string
		want    string
		wantOK  bool
	}{
		{
			name:    "relative subdir against Windows drive baseDir",
			baseDir: `D:\proj`,
			input:   ".worktrees/a/Makefile",
			want:    `D:\proj\.worktrees\a\Makefile`,
			wantOK:  true,
		},
		{
			name:    "relative parent against Windows drive baseDir",
			baseDir: `D:\proj`,
			input:   "../x.go",
			want:    `D:\x.go`,
			wantOK:  true,
		},
		{
			name:    "wsl mnt drive path",
			baseDir: "",
			input:   "/mnt/d/project/superTer/app.go",
			want:    `D:\project\superTer\app.go`,
			wantOK:  true,
		},
		{
			name:    "file URL wrapping wsl mnt path with percent-encoded space",
			baseDir: "",
			input:   "file:///mnt/d/a%20b.md",
			want:    `D:\a b.md`,
			wantOK:  true,
		},
		{
			name:    "file URL wrapping wsl mnt path with percent-encoded CJK containing 0x9C byte",
			baseDir: "",
			input:   "file:///mnt/d/image-ruoshu/%E6%9C%AC%E5%9C%B0%E6%95%B0%E6%8D%AE/shootout/8_qwen21_official_selfie_v.png",
			want:    `D:\image-ruoshu\本地数据\shootout\8_qwen21_official_selfie_v.png`,
			wantOK:  true,
		},
		{
			name:    "file URL wrapping wsl mnt path with percent-encoded CJK and line fragment",
			baseDir: "",
			input:   "file:///mnt/d/image-ruoshu/%E6%9C%AC%E5%9C%B0%E6%95%B0%E6%8D%AE/note.md#L10-L20",
			want:    `D:\image-ruoshu\本地数据\note.md`,
			wantOK:  true,
		},
		{
			name:    "windows drive path with forward slashes",
			baseDir: "",
			input:   "D:/a/b",
			want:    `D:\a\b`,
			wantOK:  true,
		},
		{
			name:    "posix non-mnt path maps to wsl.localhost AgentDeck UNC",
			baseDir: "",
			input:   "/home/agentdeck/x",
			want:    `\\wsl.localhost\AgentDeck\home\agentdeck\x`,
			wantOK:  true,
		},
		{
			name:    "relative path with empty baseDir fails",
			baseDir: "",
			input:   "rel.go",
			want:    "",
			wantOK:  false,
		},
		{
			name:    "file URL wrapping Windows drive path",
			baseDir: "",
			input:   "file:///D:/x",
			want:    `D:\x`,
			wantOK:  true,
		},
		{
			name:    "file URL lowercase drive with encoded hash and plus preserved",
			baseDir: "",
			input:   "file:///d:/c++%20proj/a%231.go",
			want:    `D:\c++ proj\a#1.go`,
			wantOK:  true,
		},
		{
			name:    "file URL strips unencoded fragment",
			baseDir: "",
			input:   "file:///mnt/d/a.md#L10-L20",
			want:    `D:\a.md`,
			wantOK:  true,
		},
		{
			name:    "file URL wrapping posix home path",
			baseDir: "",
			input:   "file:///home/agentdeck/a%20b.txt",
			want:    `\\wsl.localhost\AgentDeck\home\agentdeck\a b.txt`,
			wantOK:  true,
		},
		{
			name:    "wsl mnt drive root",
			baseDir: "",
			input:   "/mnt/c",
			want:    `C:\`,
			wantOK:  true,
		},
		{
			name:    "non-drive mnt subdir maps to UNC",
			baseDir: "",
			input:   "/mnt/wsl/shared/file.txt",
			want:    `\\wsl.localhost\AgentDeck\mnt\wsl\shared\file.txt`,
			wantOK:  true,
		},
		{
			name:    "relative path against posix TempDir baseDir",
			baseDir: "/tmp/testdir",
			input:   "sub/../a.go",
			want:    `\\wsl.localhost\AgentDeck\tmp\testdir\a.go`,
			wantOK:  true,
		},
		{
			name:    "relative path against wsl mnt baseDir",
			baseDir: "/mnt/d/proj",
			input:   "sub/a.go",
			want:    `D:\proj\sub\a.go`,
			wantOK:  true,
		},
		{
			name:    "relative path against UNC baseDir",
			baseDir: `\\wsl.localhost\AgentDeck\home\agentdeck\proj`,
			input:   "../x.go",
			want:    `\\wsl.localhost\AgentDeck\home\agentdeck\x.go`,
			wantOK:  true,
		},
		{
			name:    "parent traversal clamped at drive root",
			baseDir: `D:\proj`,
			input:   "../../above.go",
			want:    `D:\above.go`,
			wantOK:  true,
		},
		{
			name:    "absolute input ignores baseDir",
			baseDir: `D:\proj`,
			input:   "/mnt/c/Users/test.txt",
			want:    `C:\Users\test.txt`,
			wantOK:  true,
		},
		{
			name:    "empty input fails",
			baseDir: `D:\proj`,
			input:   "",
			want:    "",
			wantOK:  false,
		},
		{
			name:    "https URL rejected even with baseDir",
			baseDir: `D:\proj`,
			input:   "https://x.com/a.js",
			want:    "",
			wantOK:  false,
		},
		{
			name:    "drive-relative path without slash fails",
			baseDir: `D:\proj`,
			input:   "D:rel.go",
			want:    "",
			wantOK:  false,
		},
		{
			name:    "incomplete UNC without share fails",
			baseDir: "",
			input:   `\\onlyserver`,
			want:    "",
			wantOK:  false,
		},
		{
			name:    "invalid percent escape in file URL fails",
			baseDir: "",
			input:   "file:///mnt/d/%ZZ",
			want:    "",
			wantOK:  false,
		},
		{
			name:    "relative baseDir fails",
			baseDir: "relbase",
			input:   "a.go",
			want:    "",
			wantOK:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ToWindows(tc.baseDir, tc.input)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("ToWindows(%q, %q) = (%q, %v), want (%q, %v)", tc.baseDir, tc.input, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestVSCodeURL(t *testing.T) {
	cases := []struct {
		name    string
		winPath string
		line    int
		col     int
		want    string
	}{
		{
			name:    "space encoded and line appended",
			winPath: `D:\a b\c.go`,
			line:    12,
			col:     0,
			want:    "vscode://file/D:/a%20b/c.go:12",
		},
		{
			name:    "no line or col",
			winPath: `D:\x`,
			line:    0,
			col:     0,
			want:    "vscode://file/D:/x",
		},
		{
			name:    "line and col appended",
			winPath: `D:\a b\c.go`,
			line:    12,
			col:     3,
			want:    "vscode://file/D:/a%20b/c.go:12:3",
		},
		{
			name:    "percent hash and space encoded without double encoding",
			winPath: `D:\100%\a#1 b.go`,
			line:    5,
			col:     2,
			want:    "vscode://file/D:/100%25/a%231%20b.go:5:2",
		},
		{
			name:    "col ignored when line is zero",
			winPath: `D:\x`,
			line:    0,
			col:     4,
			want:    "vscode://file/D:/x",
		},
		{
			name:    "UNC path preserves double slash authority form",
			winPath: `\\wsl.localhost\AgentDeck\home\agentdeck\a b.go`,
			line:    7,
			col:     0,
			want:    "vscode://file//wsl.localhost/AgentDeck/home/agentdeck/a%20b.go:7",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VSCodeURL(tc.winPath, tc.line, tc.col); got != tc.want {
				t.Fatalf("VSCodeURL(%q, %d, %d) = %q, want %q", tc.winPath, tc.line, tc.col, got, tc.want)
			}
		})
	}
}
