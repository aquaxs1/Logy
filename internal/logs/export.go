package logs

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// ExportFormats lists the supported export formats.
var ExportFormats = []string{"txt", "json", "csv"}

// ContentType returns the MIME type for an export format.
func ContentType(format string) string {
	switch format {
	case "json":
		return "application/json; charset=utf-8"
	case "csv":
		return "text/csv; charset=utf-8"
	default:
		return "text/plain; charset=utf-8"
	}
}

// Export writes entries in the given format (txt, json or csv).
func Export(w io.Writer, entries []Entry, format string) error {
	switch format {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if entries == nil {
			entries = []Entry{}
		}
		return enc.Encode(entries)
	case "csv":
		cw := csv.NewWriter(w)
		_ = cw.Write([]string{"id", "time", "level", "source", "channel", "message"})
		for _, e := range entries {
			_ = cw.Write([]string{strconv.FormatInt(e.ID, 10), e.Time.Format(time.RFC3339Nano), e.Level, e.SourceName, e.Channel, e.Message})
		}
		cw.Flush()
		return cw.Error()
	case "txt", "":
		for _, e := range entries {
			if _, err := io.WriteString(w, e.FormatLine()+"\n"); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("unbekanntes Format %q (erlaubt: %s)", format, strings.Join(ExportFormats, ", "))
	}
}

// ParseTimeArg parses absolute (RFC3339, "2006-01-02 15:04:05", "2006-01-02")
// or relative ("15m", "2h", "3d" = that long ago) time arguments.
func ParseTimeArg(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	if strings.HasSuffix(s, "d") {
		if n, err := strconv.Atoi(strings.TrimSuffix(s, "d")); err == nil {
			return time.Now().AddDate(0, 0, -n), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil {
		if d < 0 {
			d = -d
		}
		return time.Now().Add(-d), nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.UnixMilli(ms), nil
	}
	return time.Time{}, fmt.Errorf("ungültige Zeitangabe %q", s)
}
