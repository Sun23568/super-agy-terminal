package paths

import "testing"

func TestWinToWSL(t *testing.T) {
	got, err := WinToWSL(`D:\project\superTer`)
	if err != nil || got != "/mnt/d/project/superTer" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestWinToWSLSpacesAndUnicode(t *testing.T) {
	got, err := WinToWSL(`C:\Users\sunyanzhao\AppData\Local\super Ter\日志`)
	if err != nil || got != "/mnt/c/Users/sunyanzhao/AppData/Local/super Ter/日志" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestWinToWSLDriveRoot(t *testing.T) {
	got, err := WinToWSL(`D:\`)
	if err != nil || got != "/mnt/d" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestWinToWSLRejectsUNC(t *testing.T) {
	if _, err := WinToWSL(`\\server\share`); err == nil {
		t.Fatal("expected error")
	}
}
