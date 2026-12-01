package finder

import "strings"

// truncateLines keeps at most max lines. max <= 0 leaves s unchanged.
// When cut, appends a trailing "..." line.
func truncateLines(s string, max int) string {
	if max <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= max {
		return s
	}
	return strings.Join(lines[:max], "\n") + "\n..."
}
