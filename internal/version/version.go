package version

import (
	"strconv"
	"strings"
)

// Version, Commit, and BuildTime are injected at build time via -ldflags.
var (
	Version   = "dev"
	Commit    = "unknown"
	BuildTime = ""
)

// Current returns the normalized build version string.
func Current() string {
	v := strings.TrimSpace(Version)
	if v == "" {
		return "dev"
	}
	return v
}

// Semver represents a MAJOR.MINOR.PATCH version with an optional prerelease tag.
type Semver struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease string
}

// Parse parses a semantic version string with an optional leading "v" or "V".
func Parse(raw string) (Semver, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Semver{}, false
	}
	if s[0] == 'v' || s[0] == 'V' {
		s = s[1:]
	}
	// Strip build metadata (+...).
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	pre := ""
	if i := strings.IndexByte(s, '-'); i >= 0 {
		pre = s[i+1:]
		if pre == "" {
			return Semver{}, false
		}
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return Semver{}, false
	}
	nums := [3]int{}
	for i, p := range parts {
		if p == "" {
			return Semver{}, false
		}
		for j := 0; j < len(p); j++ {
			if p[j] < '0' || p[j] > '9' {
				return Semver{}, false
			}
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return Semver{}, false
		}
		nums[i] = n
	}
	return Semver{
		Major:      nums[0],
		Minor:      nums[1],
		Patch:      nums[2],
		Prerelease: pre,
	}, true
}

// Normalize formats a valid semantic version without leading "v".
func Normalize(raw string) (string, bool) {
	sv, ok := Parse(raw)
	if !ok {
		return "", false
	}
	base := strconv.Itoa(sv.Major) + "." + strconv.Itoa(sv.Minor) + "." + strconv.Itoa(sv.Patch)
	if sv.Prerelease != "" {
		return base + "-" + sv.Prerelease, true
	}
	return base, true
}

// Compare compares two semantic version strings.
// Returns (-1|0|1, true) when both are valid semver, or (0, false) otherwise.
func Compare(a, b string) (int, bool) {
	sa, ok := Parse(a)
	if !ok {
		return 0, false
	}
	sb, ok := Parse(b)
	if !ok {
		return 0, false
	}
	if sa.Major != sb.Major {
		return cmpInt(sa.Major, sb.Major), true
	}
	if sa.Minor != sb.Minor {
		return cmpInt(sa.Minor, sb.Minor), true
	}
	if sa.Patch != sb.Patch {
		return cmpInt(sa.Patch, sb.Patch), true
	}
	if sa.Prerelease == sb.Prerelease {
		return 0, true
	}
	if sa.Prerelease == "" {
		return 1, true
	}
	if sb.Prerelease == "" {
		return -1, true
	}
	return comparePre(sa.Prerelease, sb.Prerelease), true
}

func comparePre(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, aNum := strconv.Atoi(pa[i])
		nb, bNum := strconv.Atoi(pb[i])
		switch {
		case aNum == nil && bNum == nil:
			return cmpInt(na, nb)
		case aNum == nil:
			return -1
		case bNum == nil:
			return 1
		case pa[i] < pb[i]:
			return -1
		default:
			return 1
		}
	}
	return cmpInt(len(pa), len(pb))
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
