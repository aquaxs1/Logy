package logs

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	upperLevelRe = regexp.MustCompile(`\b(FATAL|CRITICAL|CRIT|EMERG|ALERT|SEVERE|ERROR|ERR|WARNING|WARN|INFO|NOTICE|DEBUG|TRACE|VERBOSE)\b`)
	anyLevelRe   = regexp.MustCompile(`(?i)\b(fatal|critical|error|exception|warning|warn|debug|trace)\b`)

	isoTimeRe = regexp.MustCompile(`(\d{4})-(\d{2})-(\d{2})[T ](\d{2}):(\d{2}):(\d{2})(?:[.,](\d{1,9}))?(Z|[+-]\d{2}:?\d{2})?`)
	// Minecraft 1.20+: [18Jan2024 10:12:33.456]
	mcTimeRe = regexp.MustCompile(`^\[(\d{2}[A-Za-z]{3}\d{4} \d{2}:\d{2}:\d{2})(?:\.(\d{3}))?\]`)
	// Time only at the start of the line: [10:12:33] or 10:12:33.123
	timeOnlyRe = regexp.MustCompile(`^\[?(\d{2}):(\d{2}):(\d{2})(?:[.,](\d{1,6}))?\]?`)
)

// DetectLevel guesses the severity of a raw log line.
func DetectLevel(line string) string {
	head := line
	if len(head) > 300 {
		head = head[:300]
	}
	if m := upperLevelRe.FindStringSubmatch(head); m != nil {
		return normalizeLevel(m[1])
	}
	if m := anyLevelRe.FindStringSubmatch(head); m != nil {
		return normalizeLevel(m[1])
	}
	return LevelInfo
}

func normalizeLevel(s string) string {
	switch strings.ToUpper(s) {
	case "FATAL", "CRITICAL", "CRIT", "EMERG", "ALERT":
		return LevelFatal
	case "ERROR", "ERR", "SEVERE", "EXCEPTION":
		return LevelError
	case "WARNING", "WARN":
		return LevelWarn
	case "DEBUG":
		return LevelDebug
	case "TRACE", "VERBOSE":
		return LevelTrace
	default:
		return LevelInfo
	}
}

// ParseTime tries to extract a timestamp from the start of a log line. ref is
// used to fill in the date for lines that only carry a time of day.
func ParseTime(line string, ref time.Time) (time.Time, bool) {
	head := line
	if len(head) > 80 {
		head = head[:80]
	}
	if m := isoTimeRe.FindStringSubmatch(head); m != nil {
		loc := time.Local
		if m[8] != "" {
			if m[8] == "Z" {
				loc = time.UTC
			} else {
				z := strings.ReplaceAll(m[8], ":", "")
				h, _ := strconv.Atoi(z[1:3])
				mi, _ := strconv.Atoi(z[3:5])
				off := h*3600 + mi*60
				if z[0] == '-' {
					off = -off
				}
				loc = time.FixedZone("", off)
			}
		}
		n := atoi(m)
		return time.Date(n[1], time.Month(n[2]), n[3], n[4], n[5], n[6], frac(m[7]), loc), true
	}
	if m := mcTimeRe.FindStringSubmatch(head); m != nil {
		t, err := time.ParseInLocation("02Jan2006 15:04:05", m[1], time.Local)
		if err == nil {
			return t.Add(time.Duration(frac(m[2]))), true
		}
	}
	if m := timeOnlyRe.FindStringSubmatch(head); m != nil {
		if ref.IsZero() {
			ref = time.Now()
		}
		n := atoi(m)
		if n[1] < 24 && n[2] < 60 && n[3] < 61 {
			t := time.Date(ref.Year(), ref.Month(), ref.Day(), n[1], n[2], n[3], frac(m[4]), time.Local)
			// A time later than the reference most likely belongs to the previous day.
			if t.After(ref.Add(time.Minute)) {
				t = t.AddDate(0, 0, -1)
			}
			return t, true
		}
	}
	return time.Time{}, false
}

func atoi(m []string) []int {
	out := make([]int, len(m))
	for i, s := range m {
		out[i], _ = strconv.Atoi(s)
	}
	return out
}

// frac converts a fractional-second digit string into nanoseconds.
func frac(s string) int {
	if s == "" {
		return 0
	}
	for len(s) < 9 {
		s += "0"
	}
	n, _ := strconv.Atoi(s[:9])
	return n
}

// IsContinuation reports whether a line most likely continues the previous
// record (stack traces, indented details).
func IsContinuation(line string) bool {
	if line == "" {
		return false
	}
	if line[0] == ' ' || line[0] == '\t' {
		return true
	}
	return strings.HasPrefix(line, "Caused by:") || strings.HasPrefix(line, "at ") ||
		strings.HasPrefix(line, "... ")
}
