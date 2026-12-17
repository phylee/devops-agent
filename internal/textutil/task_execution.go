package textutil

func CutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n…(已截断)"
}
