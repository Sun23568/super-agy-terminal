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
	if target == "" {
		return make(map[uint32]bool, len(roots))
	}
	return HasAnyDescendant(procs, roots, []string{target})
}

// HasAnyDescendant reports, for each root PID, whether any process in its tree matches
// any name in exeNames (case-insensitive).
func HasAnyDescendant(procs []Proc, roots []uint32, exeNames []string) map[uint32]bool {
	out := make(map[uint32]bool, len(roots))
	if len(exeNames) == 0 || len(roots) == 0 {
		return out
	}
	targets := make(map[string]bool, len(exeNames))
	for _, name := range exeNames {
		if t := strings.ToLower(strings.TrimSpace(name)); t != "" {
			targets[t] = true
		}
	}
	if len(targets) == 0 {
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
		if !targets[strings.ToLower(p.Exe)] {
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

// Descendants returns all descendant PIDs of rootPID (excluding rootPID itself),
// ordered children-after-ancestors reversed (deepest first) for clean bottom-up termination.
func Descendants(procs []Proc, rootPID uint32) []uint32 {
	if rootPID == 0 || len(procs) == 0 {
		return nil
	}
	children := make(map[uint32][]uint32, len(procs))
	for _, p := range procs {
		if p.PID == 0 || p.PID == p.PPID {
			continue
		}
		children[p.PPID] = append(children[p.PPID], p.PID)
	}
	var order []uint32
	visited := map[uint32]bool{rootPID: true}
	queue := []uint32{rootPID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, ch := range children[cur] {
			if visited[ch] {
				continue
			}
			visited[ch] = true
			order = append(order, ch)
			queue = append(queue, ch)
		}
	}
	for i, j := 0, len(order)-1; i < j; i, j = i+1, j-1 {
		order[i], order[j] = order[j], order[i]
	}
	return order
}
