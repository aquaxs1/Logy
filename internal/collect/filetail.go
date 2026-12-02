package collect

import (
	"bytes"
	"context"
	"io"
	iofs "io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/aquaxs1/logy/internal/apps"
	"github.com/aquaxs1/logy/internal/config"
	"github.com/aquaxs1/logy/internal/logs"
)

const (
	initialTailBytes = 256 * 1024
	maxReadPerTick   = 4 * 1024 * 1024
	pollInterval     = time.Second
	globInterval     = 5 * time.Second
)

type fileState struct {
	offset    int64
	partial   []byte
	utf16     bool
	skipFirst bool
	read      bool // first chunk already ingested
}

// fileTailer follows all files matching a source's glob patterns.
type fileTailer struct {
	src      config.Source
	maxFiles int
	sink     *Sink
	files    map[string]*fileState
	started  time.Time
	firstRun bool
}

func newFileTailer(src config.Source, maxFiles int, sink *Sink) *fileTailer {
	if maxFiles <= 0 {
		maxFiles = 5
	}
	return &fileTailer{src: src, maxFiles: maxFiles, sink: sink, files: map[string]*fileState{}, started: time.Now(), firstRun: true}
}

// ResolvePaths expands a source's patterns into existing files, newest first.
func ResolvePaths(patterns []string, max int) []string {
	type fi struct {
		path string
		mod  time.Time
	}
	seen := map[string]bool{}
	var found []fi
	for _, p := range patterns {
		if strings.TrimSpace(p) == "" {
			continue
		}
		var matches []string
		if strings.HasSuffix(p, "**") {
			matches = walkLogFiles(config.ExpandPath(strings.TrimSuffix(p, "**")))
		} else {
			var err error
			if matches, err = filepath.Glob(config.ExpandPath(p)); err != nil {
				continue
			}
		}
		for _, m := range matches {
			if seen[m] {
				continue
			}
			st, err := os.Stat(m)
			if err != nil || st.IsDir() {
				continue
			}
			seen[m] = true
			found = append(found, fi{m, st.ModTime()})
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].mod.After(found[j].mod) })
	if max > 0 && len(found) > max {
		found = found[:max]
	}
	out := make([]string, len(found))
	for i, f := range found {
		out[i] = f.path
	}
	return out
}

// walkLogFiles lists log-like files in a folder (up to 4 levels deep).
func walkLogFiles(dir string) []string {
	var out []string
	visited := 0
	_ = filepath.WalkDir(dir, func(p string, d iofs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if visited++; visited > 20000 {
			return filepath.SkipAll
		}
		if d.IsDir() {
			if rel, _ := filepath.Rel(dir, p); strings.Count(rel, string(filepath.Separator)) >= 4 {
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".log", ".txt", ".out", ".err", ".jsonl":
			out = append(out, p)
		default:
			if apps.IsLogFile(p) {
				out = append(out, p)
			}
		}
		return nil
	})
	return out
}

func (t *fileTailer) run(ctx context.Context) {
	var tracked []string
	lastGlob := time.Time{}
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	for {
		if time.Since(lastGlob) >= globInterval {
			tracked = ResolvePaths(t.src.Paths, t.maxFiles)
			lastGlob = time.Now()
			// Oldest first so initial history is ingested in order.
			for i, j := 0, len(tracked)-1; i < j; i, j = i+1, j-1 {
				tracked[i], tracked[j] = tracked[j], tracked[i]
			}
		}
		for _, p := range tracked {
			t.poll(p)
		}
		t.firstRun = false
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (t *fileTailer) poll(path string) {
	st, err := os.Stat(path)
	if err != nil {
		return
	}
	fs := t.files[path]
	if fs == nil {
		fs = &fileState{utf16: hasUTF16BOM(path)}
		t.files[path] = fs
		// Files that already existed when Logy started: only read the tail.
		// Files that appeared later: read from the beginning.
		if t.firstRun || st.ModTime().Before(t.started) {
			if st.Size() > initialTailBytes {
				fs.offset = (st.Size() - initialTailBytes) &^ 1
				fs.skipFirst = true
			}
		}
	}
	if st.Size() < fs.offset { // truncated / rotated
		fs.offset = 0
		fs.partial = nil
	}
	if st.Size() == fs.offset {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	start := fs.offset
	n := st.Size() - fs.offset
	if n > maxReadPerTick {
		n = maxReadPerTick
	}
	buf := make([]byte, n)
	read, err := f.ReadAt(buf, fs.offset)
	if err != nil && err != io.EOF {
		return
	}
	buf = buf[:read]
	fs.offset += int64(read)
	if start == 0 && bytes.HasPrefix(buf, []byte{0xFF, 0xFE}) {
		buf = buf[2:]
	}
	data := append(fs.partial, buf...)
	lastNL := lastNewline(data, fs.utf16)
	if lastNL < 0 {
		fs.partial = data
		return
	}
	step := 1
	if fs.utf16 {
		step = 2
	}
	fs.partial = append([]byte(nil), data[lastNL+step:]...)
	chunk := data[:lastNL]
	if fs.utf16 {
		chunk = decodeUTF16(chunk)
	}
	// The first line of an initial tail read is likely cut in half.
	if fs.skipFirst {
		fs.skipFirst = false
		if i := bytes.IndexByte(chunk, '\n'); i >= 0 {
			chunk = chunk[i+1:]
		}
	}
	ref := time.Now()
	if !fs.read {
		ref = st.ModTime()
	}
	entries := ParseLines(string(chunk), ref, t.src.ID, t.src.Name, filepath.Base(path))
	if fs.read {
		t.sink.Live(entries)
	} else {
		// First read: older lines go to the archive, fresh ones to the live view.
		fs.read = true
		t.sink.Initial(entries)
	}
}

func hasUTF16BOM(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 2)
	n, _ := f.Read(b)
	return n == 2 && b[0] == 0xFF && b[1] == 0xFE
}

func lastNewline(b []byte, utf16le bool) int {
	if !utf16le {
		return bytes.LastIndexByte(b, '\n')
	}
	for i := len(b) - 2; i >= 0; i-- {
		if i%2 == 0 && b[i] == '\n' && b[i+1] == 0 {
			return i
		}
	}
	return -1
}

func decodeUTF16(b []byte) []byte {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return []byte(string(utf16.Decode(u)))
}

// ParseLines splits a chunk of log text into entries, merging continuation
// lines (stack traces) into the preceding entry.
func ParseLines(chunk string, ref time.Time, sourceID, sourceName, channel string) []logs.Entry {
	if !utf8.ValidString(chunk) {
		chunk = strings.ToValidUTF8(chunk, "\uFFFD")
	}
	var out []logs.Entry
	lastTime := time.Time{}
	prevHadTime := false
	for _, line := range strings.Split(chunk, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		ts, ok := logs.ParseTime(line, ref)
		// Lines without their own timestamp that follow a timestamped record
		// (stack traces, wrapped messages) belong to that record.
		if len(out) > 0 && (logs.IsContinuation(line) || (!ok && prevHadTime)) {
			prev := &out[len(out)-1]
			if len(prev.Message) < 64*1024 {
				prev.Message += "\n" + line
			}
			continue
		}
		prevHadTime = ok
		if !ok {
			ts = lastTime
			if ts.IsZero() {
				ts = ref
			}
		}
		lastTime = ts
		out = append(out, logs.Entry{
			Time: ts, Source: sourceID, SourceName: sourceName, Channel: channel,
			Level: logs.DetectLevel(line), Message: line,
		})
	}
	return out
}
