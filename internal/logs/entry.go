// Package logs contains the log entry model, the in-memory store and the
// heuristics used to parse raw log lines.
package logs

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Level names, ordered from least to most severe.
const (
	LevelTrace = "trace"
	LevelDebug = "debug"
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
	LevelFatal = "fatal"
)

// Levels lists all levels from least to most severe.
var Levels = []string{LevelTrace, LevelDebug, LevelInfo, LevelWarn, LevelError, LevelFatal}

// LevelRank returns a sortable severity for a level (unknown levels count as info).
func LevelRank(l string) int {
	for i, v := range Levels {
		if v == l {
			return i
		}
	}
	return 2
}

// Entry is a single log line (or multi-line record) from any source.
type Entry struct {
	ID         int64     `json:"id"`
	Time       time.Time `json:"time"`
	Source     string    `json:"source"`
	SourceName string    `json:"sourceName"`
	Channel    string    `json:"channel,omitempty"`
	Level      string    `json:"level"`
	Message    string    `json:"message"`
}

// FormatLine renders the entry as a single human readable text line.
func (e Entry) FormatLine() string {
	ch := ""
	if e.Channel != "" {
		ch = " (" + e.Channel + ")"
	}
	return fmt.Sprintf("%s [%s] %s%s: %s",
		e.Time.Local().Format("2006-01-02 15:04:05.000"),
		strings.ToUpper(e.Level), e.SourceName, ch, e.Message)
}

// Filter describes which entries a query should return.
type Filter struct {
	Sources       []string  `json:"sources,omitempty"`
	Levels        []string  `json:"levels,omitempty"`
	MinLevel      string    `json:"minLevel,omitempty"`
	Channel       string    `json:"channel,omitempty"` // Präfix des Kanals, z.B. "Client Steve"
	Search        string    `json:"search,omitempty"`
	Regex         bool      `json:"regex,omitempty"`
	CaseSensitive bool      `json:"caseSensitive,omitempty"`
	Since         time.Time `json:"since,omitempty"`
	Until         time.Time `json:"until,omitempty"`
	Limit         int       `json:"limit,omitempty"`
	Offset        int       `json:"offset,omitempty"`
}

// Matcher reports whether an entry passes a filter.
type Matcher func(Entry) bool

// Compile turns the filter into a matcher function.
func (f Filter) Compile() (Matcher, error) {
	srcs := toSet(f.Sources)
	lvls := toSet(f.Levels)
	minRank := 0
	if f.MinLevel != "" {
		minRank = LevelRank(strings.ToLower(f.MinLevel))
	}
	var textMatch func(string) bool
	if f.Search != "" {
		if f.Regex {
			pat := f.Search
			if !f.CaseSensitive {
				pat = "(?i)" + pat
			}
			re, err := regexp.Compile(pat)
			if err != nil {
				return nil, fmt.Errorf("ungültiger regulärer Ausdruck: %w", err)
			}
			textMatch = re.MatchString
		} else if f.CaseSensitive {
			needle := f.Search
			textMatch = func(s string) bool { return strings.Contains(s, needle) }
		} else {
			needle := strings.ToLower(f.Search)
			textMatch = func(s string) bool { return strings.Contains(strings.ToLower(s), needle) }
		}
	}
	return func(e Entry) bool {
		if srcs != nil && !srcs[e.Source] {
			return false
		}
		if lvls != nil && !lvls[e.Level] {
			return false
		}
		if minRank > 0 && LevelRank(e.Level) < minRank {
			return false
		}
		if f.Channel != "" {
			// "Client Steve" = Präfix, "* · Pakete" = Endung, "Client Steve · Pakete" = beides
			if strings.HasPrefix(f.Channel, "*") {
				if !strings.HasSuffix(e.Channel, f.Channel[1:]) {
					return false
				}
			} else if !strings.HasPrefix(e.Channel, f.Channel) {
				return false
			}
		}
		if !f.Since.IsZero() && e.Time.Before(f.Since) {
			return false
		}
		if !f.Until.IsZero() && e.Time.After(f.Until) {
			return false
		}
		if textMatch != nil && !textMatch(e.Message) && !textMatch(e.Channel) {
			return false
		}
		return true
	}, nil
}

func toSet(v []string) map[string]bool {
	if len(v) == 0 {
		return nil
	}
	m := make(map[string]bool, len(v))
	for _, s := range v {
		s = strings.TrimSpace(s)
		if s != "" {
			m[s] = true
		}
	}
	if len(m) == 0 {
		return nil
	}
	return m
}
