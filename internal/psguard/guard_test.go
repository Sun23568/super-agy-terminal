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
