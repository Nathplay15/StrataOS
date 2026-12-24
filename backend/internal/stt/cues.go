package stt

import (
	"regexp"
	"strconv"
	"strings"
)

// Cue is one timed line of subtitles (seconds).
type Cue struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

// cueTime: "00:01:02,345" (SubRip) or "00:01:02.345" / "01:02.345" (WebVTT).
var cueTime = regexp.MustCompile(`^(?:(\d+):)?(\d{1,2}):(\d{2})[,.](\d{1,3})$`)

func parseCueTime(s string) (float64, bool) {
	m := cueTime.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	se, _ := strconv.Atoi(m[3])
	ms, _ := strconv.Atoi((m[4] + "00")[:3])
	return float64(h*3600+mi*60+se) + float64(ms)/1000, true
}

// maxCues bounds what a crafted subtitle file can make the server return.
const maxCues = 20000

// ParseCues reads SubRip or WebVTT subtitles into cues (tags removed,
// lines of one cue joined by a space). Blocks that are not cues (the
// WEBVTT header, NOTE and STYLE blocks, broken timings) are skipped.
func ParseCues(b []byte) []Cue {
	s := strings.ReplaceAll(strings.ReplaceAll(string(b), "\r\n", "\n"), "\r", "\n")
	s = strings.TrimPrefix(s, "\uFEFF")
	out := []Cue{}
	for _, block := range strings.Split(s, "\n\n") {
		lines := strings.Split(strings.Trim(block, "\n"), "\n")
		i := 0
		for i < len(lines) && !strings.Contains(lines[i], "-->") {
			i++
		}
		if i == len(lines) || i > 1 {
			continue
		}
		a, rest, _ := strings.Cut(lines[i], "-->")
		bf := strings.Fields(rest)
		if len(bf) == 0 {
			continue
		}
		start, ok1 := parseCueTime(a)
		end, ok2 := parseCueTime(bf[0])
		if !ok1 || !ok2 || end < start {
			continue
		}
		var text []string
		for _, l := range lines[i+1:] {
			if l = strings.TrimSpace(stripTags(l)); l != "" {
				text = append(text, l)
			}
		}
		if len(text) == 0 {
			continue
		}
		out = append(out, Cue{Start: start, End: end, Text: strings.Join(text, " ")})
		if len(out) >= maxCues {
			break
		}
	}
	return out
}

var tagRe = regexp.MustCompile(`<[^>]*>|\{\\[^}]*\}`)

func stripTags(s string) string { return tagRe.ReplaceAllString(s, "") }
