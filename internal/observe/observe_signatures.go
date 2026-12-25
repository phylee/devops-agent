package observe

import (
	"regexp"
	"sort"
	"strings"
)

var (
	sigTime  = regexp.MustCompile(`(?i)\d{4}-\d{2}-\d{2}[t ]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:z|[+-]\d{2}:?\d{2})?`)
	sigUUID  = regexp.MustCompile(`\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	sigHex   = regexp.MustCompile(`\b[0-9a-f]{16,}\b`)
	sigIP    = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\b`)
	sigNum   = regexp.MustCompile(`\b\d+(?:\.\d+)?\b`)
	sigSpace = regexp.MustCompile(`\s+`)
)

func logSignature(line string) string {
	s := strings.ToLower(line)
	s = sigTime.ReplaceAllString(s, "<time>")
	s = sigUUID.ReplaceAllString(s, "<uuid>")
	s = sigHex.ReplaceAllString(s, "<hex>")
	s = sigIP.ReplaceAllString(s, "<ip>")
	s = sigNum.ReplaceAllString(s, "<n>")
	s = sigSpace.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 160 {
		s = string([]rune(s)[:160])
	}
	return s
}

func LogSignatures(lines, baseline []LogLine) []LogSignature {
	base := map[string]int{}
	for _, l := range baseline {
		base[logSignature(l.Line)]++
	}
	byPattern := map[string]*LogSignature{}
	for _, l := range lines {
		p := logSignature(l.Line)
		if p == "" {
			continue
		}
		s, ok := byPattern[p]
		if !ok {
			sample := l.Line
			if len([]rune(sample)) > 300 {
				sample = string([]rune(sample)[:300])
			}
			s = &LogSignature{Pattern: p, Sample: sample, Baseline: base[p], New: base[p] == 0}
			byPattern[p] = s
		}
		s.Count++
		if l.At != "" {
			if s.First == "" || l.At < s.First {
				s.First = l.At
			}
			if l.At > s.Last {
				s.Last = l.At
			}
		}
	}
	out := make([]LogSignature, 0, len(byPattern))
	for _, s := range byPattern {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Pattern < out[j].Pattern
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}
