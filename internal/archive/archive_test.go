package archive

import (
	"testing"
	"time"

	"github.com/aquaxs1/logy/internal/logs"
)

func TestSessionRotation(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Now().Add(-time.Hour)
	a, err := Open(dir, 30, t0)
	if err != nil {
		t.Fatal(err)
	}
	a.WriteSession([]logs.Entry{{Time: t0.Add(time.Minute), Source: "mc", SourceName: "Minecraft", Level: "error", Message: "boom"}})
	a.WriteBefore([]logs.Entry{{Time: t0.Add(-time.Hour), Source: "mc", SourceName: "Minecraft", Message: "old"}})
	a.Close()

	b, err := Open(dir, 30, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	list := b.List()
	if len(list) != 2 {
		t.Fatalf("expected 2 archives, got %d: %+v", len(list), list)
	}
	var session Info
	for _, x := range list {
		if x.Kind == KindSession {
			session = x
		}
	}
	if session.Entries != 1 || session.Names["mc"] != "Minecraft" || b.LastEnd.IsZero() {
		t.Fatalf("bad session meta: %+v lastEnd=%v", session, b.LastEnd)
	}
	st, err := b.Load(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := st.Query(logs.Filter{}); r.Total != 1 || r.Entries[0].Message != "boom" {
		t.Fatalf("bad archive content: %+v", r)
	}
	// Lines already covered by the previous session are not archived twice.
	b.WriteBefore([]logs.Entry{{Time: t0.Add(time.Minute), Source: "mc", Message: "dup"}})
	if b.before.f != nil {
		t.Fatal("duplicate line was archived again")
	}
	if err := b.Delete(session.ID); err != nil || len(b.List()) != 1 {
		t.Fatalf("delete failed: %v", err)
	}
	if _, err := b.Load("../etc"); err == nil {
		t.Fatal("path traversal not rejected")
	}
}

func TestPrune(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().AddDate(0, 0, -40)
	a, _ := Open(dir, 30, old)
	a.WriteSession([]logs.Entry{{Time: old, Source: "x", Message: "m"}})
	a.Close()
	b, _ := Open(dir, 30, time.Now())
	defer b.Close()
	// Close() touched the file to "now", so emulate an old session end.
	if len(b.List()) != 1 {
		t.Fatalf("session should be kept: %+v", b.List())
	}
	c, _ := Open(dir, 30, time.Now().AddDate(0, 0, 31))
	defer c.Close()
	if n := len(c.List()); n != 0 {
		t.Fatalf("expired session not pruned: %d", n)
	}
}
