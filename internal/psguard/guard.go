package psguard

import "strings"

type Proc struct {
	PID, PPID uint32
	Exe       string
}

func forbidden(exe string) bool {
	e := strings.ToLower(exe)
	return e == "powershell.exe" || e == "pwsh.exe"
}

// FindForbidden maps each root PID to forbidden processes in its tree (root included).
func FindForbidden(procs []Proc, roots []uint32) map[uint32][]Proc {
	parent := make(map[uint32]uint32, len(procs))
	for _, p := range procs {
		parent[p.PID] = p.PPID
	}
	isRoot := make(map[uint32]bool, len(roots))
	for _, r := range roots {
		isRoot[r] = true
	}
	out := map[uint32][]Proc{}
	for _, p := range procs {
		if !forbidden(p.Exe) {
			continue
		}
		seen := map[uint32]bool{}
		for cur := p.PID; !seen[cur]; cur = parent[cur] {
			seen[cur] = true
			if isRoot[cur] {
				out[cur] = append(out[cur], p)
				break
			}
			if _, ok := parent[cur]; !ok {
				break
			}
		}
	}
	return out
}

// HasDescendant reports, for each root PID, whether any process in its tree matches exeName (case-insensitive).
func HasDescendant(procs []Proc, roots []uint32, exeName string) map[uint32]bool {
	target := strings.ToLower(strings.TrimSpace(exeName))
	out := make(map[uint32]bool, len(roots))
	if target == "" || len(roots) == 0 {
		return out
	}
	parent := make(map[uint32]uint32, len(procs))
	for _, p := range procs {
		parent[p.PID] = p.PPID
	}
	isRoot := make(map[uint32]bool, len(roots))
	for _, r := range roots {
		isRoot[r] = true
	}
	for _, p := range procs {
		if strings.ToLower(p.Exe) != target {
			continue
		}
		seen := map[uint32]bool{}
		for cur := p.PID; !seen[cur]; cur = parent[cur] {
			seen[cur] = true
			if isRoot[cur] {
				out[cur] = true
				break
			}
			if _, ok := parent[cur]; !ok {
				break
			}
		}
	}
	return out
}
