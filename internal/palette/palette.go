package palette

// Colors is the title bar palette.
var Colors = []string{
	"#2b6cb0", "#2f855a", "#b7791f", "#9b2c2c",
	"#6b46c1", "#2c7a7b", "#c05621", "#4a5568",
}

// NextColor returns the least used palette color, earliest in order on ties.
func NextColor(used []string) string {
	count := make(map[string]int, len(Colors))
	for _, u := range used {
		count[u]++
	}
	best := Colors[0]
	for _, c := range Colors {
		if count[c] < count[best] {
			best = c
		}
	}
	return best
}
