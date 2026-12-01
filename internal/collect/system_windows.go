//go:build windows

package collect

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/aquaxs1/logy/internal/logs"
)

// SystemSourceName is the display name of the OS log tab.
func SystemSourceName() string { return "Windows" }

// Event logs read from the Windows Event Log. Security needs admin rights and
// is silently skipped otherwise.
var windowsLogs = []string{"System", "Application", "Security", "Setup"}

type winEvent struct {
	Log      string `json:"n"`
	RecordID int64  `json:"r"`
	Time     string `json:"t"`
	Level    int    `json:"l"`
	Provider string `json:"p"`
	EventID  int64  `json:"i"`
	Message  string `json:"m"`
}

func runSystem(ctx context.Context, store *logs.Store) {
	last := map[string]int64{}
	since := map[string]time.Time{}
	for ctx.Err() == nil {
		events, err := queryWinEvents(ctx, since)
		if err == nil {
			// Get-WinEvent returns newest first; ingest oldest first.
			var batch []logs.Entry
			for i := len(events) - 1; i >= 0; i-- {
				ev := events[i]
				if ev.RecordID <= last[ev.Log] {
					continue
				}
				last[ev.Log] = ev.RecordID
				t, err := time.Parse(time.RFC3339Nano, ev.Time)
				if err != nil {
					t = time.Now()
				}
				if t.After(since[ev.Log]) {
					since[ev.Log] = t
				}
				msg := strings.TrimSpace(ev.Message)
				if msg == "" {
					msg = fmt.Sprintf("(keine Beschreibung) Ereignis-ID %d", ev.EventID)
				}
				batch = append(batch, logs.Entry{
					Time: t, Source: SystemSourceID, SourceName: SystemSourceName(),
					Channel: fmt.Sprintf("%s · %s · %d", ev.Log, ev.Provider, ev.EventID),
					Level:   winLevel(ev.Level), Message: msg,
				})
			}
			sort.SliceStable(batch, func(i, j int) bool { return batch[i].Time.Before(batch[j].Time) })
			store.Add(batch...)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}

func winLevel(l int) string {
	switch l {
	case 1:
		return logs.LevelFatal
	case 2:
		return logs.LevelError
	case 3:
		return logs.LevelWarn
	case 5:
		return logs.LevelDebug
	default:
		return logs.LevelInfo
	}
}

func queryWinEvents(ctx context.Context, since map[string]time.Time) ([]winEvent, error) {
	var parts []string
	for _, name := range windowsLogs {
		if t, ok := since[name]; ok {
			parts = append(parts, fmt.Sprintf("@{n='%s'; f=@{LogName='%s'; StartTime=[datetime]::Parse('%s').ToLocalTime()}; c=2000}",
				name, name, t.Add(-time.Second).UTC().Format(time.RFC3339)))
		} else {
			parts = append(parts, fmt.Sprintf("@{n='%s'; f=@{LogName='%s'}; c=500}", name, name))
		}
	}
	script := fmt.Sprintf(`$ErrorActionPreference='SilentlyContinue'
[Console]::OutputEncoding=[System.Text.Encoding]::UTF8
$all = foreach ($q in @(%s)) {
  Get-WinEvent -FilterHashtable $q.f -MaxEvents $q.c | ForEach-Object {
    [pscustomobject]@{ n=$q.n; r=$_.RecordId; t=$_.TimeCreated.ToUniversalTime().ToString('o'); l=[int]$_.Level; p=$_.ProviderName; i=$_.Id; m=$_.Message }
  }
}
ConvertTo-Json -Compress -Depth 2 -InputObject @($all)`, strings.Join(parts, ", "))

	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "powershell.exe", "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Bypass", "-EncodedCommand", encodePS(script))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	out = []byte(strings.TrimSpace(strings.TrimPrefix(string(out), "\ufeff")))
	if len(out) == 0 {
		return nil, nil
	}
	var events []winEvent
	if out[0] == '{' {
		var one winEvent
		if err := json.Unmarshal(out, &one); err != nil {
			return nil, err
		}
		return []winEvent{one}, nil
	}
	if err := json.Unmarshal(out, &events); err != nil {
		return nil, err
	}
	return events, nil
}

func encodePS(s string) string {
	u := utf16.Encode([]rune(s))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		b[2*i] = byte(v)
		b[2*i+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(b)
}
