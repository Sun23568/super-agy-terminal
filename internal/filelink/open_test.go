package filelink

import (
	"testing"

	"superter/internal/state"
)

func TestResolveOpenDecision(t *testing.T) {
	def := state.DefaultFileOpenConfig()
	allSystem := state.FileOpenConfig{
		DefaultMode: state.FileOpenSystem,
		DirMode:     state.FileOpenSystem,
		Rules: []state.FileOpenRule{
			{Ext: "ps1", Mode: state.FileOpenSystem},
			{Ext: "exe", Mode: state.FileOpenSystem},
		},
	}

	cases := []struct {
		name    string
		winPath string
		isDir   bool
		line    int
		col     int
		cfg     state.FileOpenConfig
		want    OpenDecision
	}{
		{
			name:    "xlsx opens with system default raw path",
			winPath: `D:\docs\2026年 报告.XLSX`,
			cfg:     def,
			want:    OpenDecision{Action: OpenActionSystem, Target: `D:\docs\2026年 报告.XLSX`},
		},
		{
			name:    "wsl unc xlsx opens raw without URL encoding",
			winPath: `\\wsl.localhost\AgentDeck\home\agentdeck\报告.xlsx`,
			cfg:     def,
			want:    OpenDecision{Action: OpenActionSystem, Target: `\\wsl.localhost\AgentDeck\home\agentdeck\报告.xlsx`},
		},
		{
			name:    "csv stays in vscode by default",
			winPath: `D:\docs\data.csv`,
			cfg:     def,
			want:    OpenDecision{Action: OpenActionVSCode, Target: "vscode://file/D:/docs/data.csv"},
		},
		{
			name:    "line number always forces vscode even for xlsx",
			winPath: `D:\docs\report.xlsx`,
			line:    12,
			col:     3,
			cfg:     def,
			want:    OpenDecision{Action: OpenActionVSCode, Target: "vscode://file/D:/docs/report.xlsx:12:3"},
		},
		{
			name:    "directory respects dirMode vscode",
			winPath: `D:\proj`,
			isDir:   true,
			cfg:     def,
			want:    OpenDecision{Action: OpenActionVSCode, Target: "vscode://file/D:/proj"},
		},
		{
			name:    "directory respects dirMode system",
			winPath: `D:\proj`,
			isDir:   true,
			cfg:     allSystem,
			want:    OpenDecision{Action: OpenActionSystem, Target: `D:\proj`},
		},
		{
			name:    "script uppercase bat forced to vscode even when defaultMode is system",
			winPath: `D:\BUILD.BAT`,
			cfg:     allSystem,
			want:    OpenDecision{Action: OpenActionVSCode, Target: "vscode://file/D:/BUILD.BAT"},
		},
		{
			name:    "hand-edited ps1 system rule still forced to vscode",
			winPath: `D:\run.ps1`,
			cfg:     allSystem,
			want:    OpenDecision{Action: OpenActionVSCode, Target: "vscode://file/D:/run.ps1"},
		},
		{
			name:    "exe blocked when resolved mode is system",
			winPath: `D:\Setup.EXE`,
			cfg:     allSystem,
			want:    OpenDecision{Action: OpenActionBlocked, Target: `D:\Setup.EXE`},
		},
		{
			name:    "exe allowed in vscode when defaultMode is vscode",
			winPath: `D:\Setup.EXE`,
			cfg:     def,
			want:    OpenDecision{Action: OpenActionVSCode, Target: "vscode://file/D:/Setup.EXE"},
		},
		{
			name:    "extensionless file uses defaultMode",
			winPath: `D:\proj\Makefile`,
			cfg:     allSystem,
			want:    OpenDecision{Action: OpenActionSystem, Target: `D:\proj\Makefile`},
		},
		{
			name:    "trailing dot on exe still triggers executable block",
			winPath: `D:\tool\app.exe.`,
			cfg:     allSystem,
			want:    OpenDecision{Action: OpenActionBlocked, Target: `D:\tool\app.exe.`},
		},
		{
			name:    "trailing dot and space on bat still forces vscode",
			winPath: `D:\tool\run.bat . `,
			cfg:     allSystem,
			want:    OpenDecision{Action: OpenActionVSCode, Target: "vscode://file/D:/tool/run.bat%20.%20"},
		},
		{
			name:    "trailing dot on xlsx still matches xlsx rule",
			winPath: `D:\docs\report.xlsx.`,
			cfg:     def,
			want:    OpenDecision{Action: OpenActionSystem, Target: `D:\docs\report.xlsx.`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveOpenDecision(tc.winPath, tc.isDir, tc.line, tc.col, tc.cfg)
			if got != tc.want {
				t.Fatalf("ResolveOpenDecision = %#v, want %#v", got, tc.want)
			}
		})
	}
}
