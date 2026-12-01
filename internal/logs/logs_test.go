package logs

import (
	"testing"
	"time"
)

func TestDetectLevel(t *testing.T) {
	cases := map[string]string{
		"[10:00:00] [Render thread/WARN]: Missing texture":    LevelWarn,
		"[18Jan2024 10:12:33.456] [main/ERROR] [x/]: boom":    LevelError,
		"2026-12-01T06:10:01.200Z,1.2,1a2b,6 [FLog::Error] x": LevelError,
		"2026-12-01 INFO started":                             LevelInfo,
		"plain line":                                          LevelInfo,
		"FATAL: out of memory":                                LevelFatal,
		"something DEBUG here":                                LevelDebug,
	}
	for in, want := range cases {
		if got := DetectLevel(in); got != want {
			t.Errorf("DetectLevel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseTime(t *testing.T) {
	ref := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	ts, ok := ParseTime("2026-12-01T06:10:01.200Z,foo", ref)
	if !ok || !ts.Equal(time.Date(2026, 12, 1, 6, 10, 1, 200e6, time.UTC)) {
		t.Fatalf("iso: %v %v", ts, ok)
	}
	ts, ok = ParseTime("[18Jan2024 10:12:33.456] [main/INFO]", ref)
	if !ok || ts.Year() != 2024 || ts.Nanosecond() != 456e6 {
		t.Fatalf("minecraft: %v %v", ts, ok)
	}
	ts, ok = ParseTime("[11:30:00] [main/INFO]", ref)
	if !ok || ts.Day() != 1 || ts.Hour() != 11 {
		t.Fatalf("time only: %v %v", ts, ok)
	}
	if _, ok := ParseTime("no time here", ref); ok {
		t.Fatal("expected no time")
	}
}

func TestStoreQuery(t *testing.T) {
	s := NewStore(100)
	base := time.Now()
	for i := 0; i < 10; i++ {
		lvl := LevelInfo
		if i%3 == 0 {
			lvl = LevelError
		}
		src := "a"
		if i%2 == 0 {
			src = "b"
		}
		s.Add(Entry{Time: base.Add(time.Duration(i) * time.Second), Source: src, Level: lvl, Message: "msg " + string(rune('A'+i))})
	}
	r, err := s.Query(Filter{Sources: []string{"b"}})
	if err != nil || r.Total != 5 {
		t.Fatalf("sources: %v %v", r.Total, err)
	}
	r, _ = s.Query(Filter{MinLevel: LevelError})
	if r.Total != 4 {
		t.Fatalf("minLevel: %d", r.Total)
	}
	r, _ = s.Query(Filter{Search: "msg [cd]", Regex: true})
	if r.Total != 2 {
		t.Fatalf("regex: %d", r.Total)
	}
	r, _ = s.Query(Filter{Search: "msg c", CaseSensitive: true})
	if r.Total != 0 {
		t.Fatalf("case: %d", r.Total)
	}
	r, _ = s.Query(Filter{Limit: 3})
	if len(r.Entries) != 3 || !r.HasMore || r.Entries[2].Message != "msg J" {
		t.Fatalf("limit: %+v", r)
	}
	ctx, ok := s.Context(r.Entries[0].ID, 1, 1)
	if !ok || len(ctx) != 3 {
		t.Fatalf("context: %v %d", ok, len(ctx))
	}
	if _, err := s.Query(Filter{Search: "(", Regex: true}); err == nil {
		t.Fatal("expected regex error")
	}
}

func TestStoreTrim(t *testing.T) {
	s := NewStore(10)
	for i := 0; i < 50; i++ {
		s.Add(Entry{Source: "x", Message: "m"})
	}
	if s.Len() > 11 {
		t.Fatalf("store not trimmed: %d", s.Len())
	}
}
