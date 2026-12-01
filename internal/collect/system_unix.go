//go:build !windows

package collect

import (
	"bufio"
	"context"
	"encoding/json"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/aquaxs1/logy/internal/config"
	"github.com/aquaxs1/logy/internal/logs"
)

// SystemSourceName is the display name of the OS log tab.
func SystemSourceName() string {
	if runtime.GOOS == "darwin" {
		return "macOS"
	}
	return "Linux System"
}

func runSystem(ctx context.Context, store *logs.Store) {
	if _, err := exec.LookPath("journalctl"); err == nil {
		runJournal(ctx, store)
		return
	}
	// Fallback: classic syslog files.
	src := config.Source{ID: SystemSourceID, Name: SystemSourceName(),
		Paths: []string{"/var/log/syslog", "/var/log/messages", "/var/log/system.log"}}
	newFileTailer(src, 3, store).run(ctx)
}

func runJournal(ctx context.Context, store *logs.Store) {
	first := true
	cursor := ""
	for ctx.Err() == nil {
		args := []string{"-o", "json", "-f", "--no-pager"}
		if first || cursor == "" {
			args = append(args, "-n", "2000")
		} else {
			args = append(args, "--after-cursor", cursor)
		}
		first = false
		cmd := exec.CommandContext(ctx, "journalctl", args...)
		out, err := cmd.StdoutPipe()
		if err != nil || cmd.Start() != nil {
			wait(ctx, 30*time.Second)
			continue
		}
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		batch := make([]logs.Entry, 0, 256)
		lines := make(chan []byte, 512)
		go func() {
			for sc.Scan() {
				b := append([]byte(nil), sc.Bytes()...)
				lines <- b
			}
			close(lines)
		}()
		flush := time.NewTicker(300 * time.Millisecond)
	loop:
		for {
			select {
			case b, ok := <-lines:
				if !ok {
					break loop
				}
				if e, c, ok := parseJournal(b); ok {
					batch = append(batch, e)
					cursor = c
				}
				if len(batch) >= 500 {
					store.Add(batch...)
					batch = batch[:0]
				}
			case <-flush.C:
				if len(batch) > 0 {
					store.Add(batch...)
					batch = batch[:0]
				}
			}
		}
		flush.Stop()
		store.Add(batch...)
		_ = cmd.Wait()
		wait(ctx, 10*time.Second)
	}
}

func wait(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func parseJournal(b []byte) (logs.Entry, string, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return logs.Entry{}, "", false
	}
	msg := journalString(m["MESSAGE"])
	if msg == "" {
		return logs.Entry{}, "", false
	}
	ts := time.Now()
	if us, err := strconv.ParseInt(journalString(m["__REALTIME_TIMESTAMP"]), 10, 64); err == nil {
		ts = time.UnixMicro(us)
	}
	ident := journalString(m["SYSLOG_IDENTIFIER"])
	if ident == "" {
		ident = journalString(m["_COMM"])
	}
	if ident == "" {
		ident = "kernel"
	}
	level := logs.LevelInfo
	if p, err := strconv.Atoi(journalString(m["PRIORITY"])); err == nil {
		switch {
		case p <= 2:
			level = logs.LevelFatal
		case p == 3:
			level = logs.LevelError
		case p == 4:
			level = logs.LevelWarn
		case p == 7:
			level = logs.LevelDebug
		}
	}
	return logs.Entry{Time: ts, Source: SystemSourceID, SourceName: SystemSourceName(),
		Channel: ident, Level: level, Message: strings.TrimRight(msg, "\n")}, journalString(m["__CURSOR"]), true
}

// journalString decodes a journal field which is either a string or a byte array.
func journalString(r json.RawMessage) string {
	if len(r) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(r, &s) == nil {
		return s
	}
	var bs []byte
	var ints []int
	if json.Unmarshal(r, &ints) == nil {
		bs = make([]byte, len(ints))
		for i, v := range ints {
			bs[i] = byte(v)
		}
		return strings.ToValidUTF8(string(bs), "\uFFFD")
	}
	return ""
}
