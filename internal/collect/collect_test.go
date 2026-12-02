package collect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aquaxs1/logy/internal/config"
	"github.com/aquaxs1/logy/internal/logs"
)

func TestParseLinesMergesStackTraces(t *testing.T) {
	chunk := "[01Dec2026 06:10:03.000] [main/ERROR]: Exception\njava.lang.NullPointerException: boom\n\tat a.b(C.java:1)\n[01Dec2026 06:10:04.000] [main/INFO]: ok\n"
	out := ParseLines(chunk, time.Now(), "mc", "Minecraft", "latest.log")
	if len(out) != 2 {
		t.Fatalf("got %d entries", len(out))
	}
	if out[0].Level != logs.LevelError || !strings.Contains(out[0].Message, "at a.b") {
		t.Fatalf("bad first entry: %+v", out[0])
	}
}

func TestFileTailerFollowsAppends(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "app.log")
	if err := os.WriteFile(p, []byte("2026-01-01 10:00:00 INFO first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := logs.NewStore(100)
	tl := newFileTailer(config.Source{ID: "app", Name: "App", Paths: []string{filepath.Join(dir, "*.log")}}, 5, &Sink{Store: store})
	tl.poll(p)
	tl.firstRun = false
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("2026-01-01 10:00:01 ERROR second\n2026-01-01 10:00:02 partial")
	f.Close()
	tl.poll(p)
	r, _ := store.Query(logs.Filter{})
	if r.Total != 2 || r.Entries[1].Level != logs.LevelError {
		t.Fatalf("unexpected: %+v", r.Entries)
	}
	f, _ = os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(" line\n")
	f.Close()
	tl.poll(p)
	r, _ = store.Query(logs.Filter{})
	if r.Total != 3 || r.Entries[2].Message != "2026-01-01 10:00:02 partial line" {
		t.Fatalf("partial line not joined: %+v", r.Entries)
	}
}
