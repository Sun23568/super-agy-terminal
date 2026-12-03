package naming

import (
	"strconv"
	"strings"
)

// DefaultName returns the last segment of a Windows dir, suffixed -2, -3 ... when taken.
func DefaultName(dir string, taken []string) string {
	base := strings.TrimRight(dir, `\/`)
	if i := strings.LastIndexAny(base, `\/`); i >= 0 {
		base = base[i+1:]
	}
	base = strings.TrimSuffix(base, ":")
	if base == "" {
		base = "cmd"
	}
	set := make(map[string]bool, len(taken))
	for _, t := range taken {
		set[t] = true
	}
	if !set[base] {
		return base
	}
	for n := 2; ; n++ {
		c := base + "-" + strconv.Itoa(n)
		if !set[c] {
			return c
		}
	}
}
