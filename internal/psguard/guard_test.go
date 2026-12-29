package psguard

import "testing"

func TestFindForbiddenDescendant(t *testing.T) {
	procs := []Proc{{100, 1, "cmd.exe"}, {101, 100, "wsl.exe"}, {102, 101, "PowerShell.EXE"}}
	got := FindForbidden(procs, []uint32{100})
	if len(got[100]) != 1 || got[100][0].PID != 102 {
		t.Fatalf("%+v", got)
	}
}

func TestFindForbiddenRootItself(t *testing.T) {
	got := FindForbidden([]Proc{{100, 1, "pwsh.exe"}}, []uint32{100})
	if len(got[100]) != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestIgnoresOtherTrees(t *testing.T) {
	procs := []Proc{{100, 1, "cmd.exe"}, {200, 1, "explorer.exe"}, {201, 200, "powershell.exe"}}
	if got := FindForbidden(procs, []uint32{100}); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestPidReuseLoop(t *testing.T) {
	procs := []Proc{{5, 6, "a.exe"}, {6, 5, "powershell.exe"}}
	got := FindForbidden(procs, []uint32{100})
	if len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestHasDescendant(t *testing.T) {
	procs := []Proc{
		{100, 1, "cmd.exe"},
		{101, 100, "cmd.exe"},
		{102, 101, "WSL.EXE"},
		{200, 1, "cmd.exe"},
		{300, 1, "explorer.exe"},
		{301, 300, "wsl.exe"},
		{5, 6, "a.exe"},
		{6, 5, "wsl.exe"},
	}
	got := HasDescendant(procs, []uint32{100, 200}, "wsl.exe")
	if !got[100] {
		t.Fatalf("expected root 100 to have wsl.exe descendant, got %+v", got)
	}
	if got[200] {
		t.Fatalf("expected root 200 not to have wsl.exe descendant, got %+v", got)
	}
	if got[300] {
		t.Fatalf("unexpected non-root 300 in %+v", got)
	}
}

func TestHasAnyDescendantAndDescendants(t *testing.T) {
	procs := []Proc{
		{100, 1, "pwsh.exe"},
		{101, 100, "agy.exe"},
		{102, 101, "node.exe"},
		{200, 1, "powershell.exe"},
		{201, 200, "conhost.exe"},
		{5, 6, "a.exe"},
		{6, 5, "b.exe"},
	}
	got := HasAnyDescendant(procs, []uint32{100, 200}, []string{"agy.exe", "agy"})
	if !got[100] || got[200] {
		t.Fatalf("HasAnyDescendant = %+v", got)
	}
	desc := Descendants(procs, 100)
	if len(desc) != 2 || desc[0] != 102 || desc[1] != 101 {
		t.Fatalf("Descendants(100) = %v, want [102 101]", desc)
	}
	if d := Descendants(procs, 5); len(d) != 1 || d[0] != 6 {
		t.Fatalf("Descendants(cycle 5) = %v, want [6]", d)
	}
}
