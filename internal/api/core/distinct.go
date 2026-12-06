package core

// Distinct returns the strings of ss without repeats, in first-seen order.
// The result is never nil.
func Distinct(ss []string) []string {
	out := make([]string, 0, len(ss))
	seen := make(map[string]bool, len(ss))
	for _, s := range ss {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
