package filelink

import "testing"

func TestToWindowsForTerminalDisablesWSLPaths(t *testing.T) {
	base := `D:\我的 项目\superTer`

	if got, ok := ToWindowsForTerminal(base, `src\main.ts`, false); !ok || got != `D:\我的 项目\superTer\src\main.ts` {
		t.Fatalf("relative path got (%q, %v)", got, ok)
	}
	if got, ok := ToWindowsForTerminal(base, `C:\Users\alice\a.go`, false); !ok || got != `C:\Users\alice\a.go` {
		t.Fatalf("windows abs path got (%q, %v)", got, ok)
	}
	if got, ok := ToWindowsForTerminal(base, `file:///D:/%E6%88%91%E7%9A%84%20%E9%A1%B9%E7%9B%AE/a.go`, false); !ok || got != `D:\我的 项目\a.go` {
		t.Fatalf("file URL got (%q, %v)", got, ok)
	}
	for _, posix := range []string{"/etc/hosts", "/mnt/d/foo/bar.go", "/api/v1/users"} {
		if got, ok := ToWindowsForTerminal(base, posix, false); ok || got != "" {
			t.Fatalf("allowWSL=false must reject %q, got (%q, %v)", posix, got, ok)
		}
	}
	if got, ok := ToWindowsForTerminal(base, "/mnt/d/foo/bar.go", true); !ok || got != `D:\foo\bar.go` {
		t.Fatalf("allowWSL=true expected D:\\foo\\bar.go, got (%q, %v)", got, ok)
	}
}
