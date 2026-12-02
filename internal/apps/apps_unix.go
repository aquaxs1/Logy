//go:build !windows

package apps

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const isWindows = false

type desktopEntry struct {
	ID        string // desktop file id without .desktop
	Name      string
	Exec      string // basename of the executable
	WMClass   string
	Icon      string
	NoDisplay bool
}

var (
	deskMu    sync.Mutex
	deskCache []desktopEntry
	deskTime  time.Time
)

func desktopDirs() []string {
	home, _ := os.UserHomeDir()
	dirs := []string{
		filepath.Join(home, ".local/share/applications"),
		filepath.Join(home, ".local/share/flatpak/exports/share/applications"),
		"/var/lib/flatpak/exports/share/applications",
		"/var/lib/snapd/desktop/applications",
		"/usr/local/share/applications",
		"/usr/share/applications",
	}
	if x := os.Getenv("XDG_DATA_DIRS"); x != "" {
		for _, d := range strings.Split(x, ":") {
			dirs = append(dirs, filepath.Join(d, "applications"))
		}
	}
	return dirs
}

func desktopEntries() []desktopEntry {
	deskMu.Lock()
	defer deskMu.Unlock()
	if deskCache != nil && time.Since(deskTime) < 2*time.Minute {
		return deskCache
	}
	seen := map[string]bool{}
	var out []desktopEntry
	for _, d := range desktopDirs() {
		files, _ := filepath.Glob(filepath.Join(d, "*.desktop"))
		for _, f := range files {
			id := strings.TrimSuffix(filepath.Base(f), ".desktop")
			if seen[id] {
				continue
			}
			seen[id] = true
			if e, ok := parseDesktop(f); ok {
				e.ID = id
				out = append(out, e)
			}
		}
	}
	deskCache, deskTime = out, time.Now()
	return out
}

func parseDesktop(path string) (desktopEntry, bool) {
	f, err := os.Open(path)
	if err != nil {
		return desktopEntry{}, false
	}
	defer f.Close()
	var e desktopEntry
	inMain := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			inMain = line == "[Desktop Entry]"
			continue
		}
		if !inMain {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "Name":
			e.Name = v
		case "Exec":
			e.Exec = execBase(v)
		case "StartupWMClass":
			e.WMClass = strings.ToLower(v)
		case "Icon":
			e.Icon = v
		case "NoDisplay", "Hidden":
			if v == "true" {
				e.NoDisplay = true
			}
		case "Type":
			if v != "Application" {
				return e, false
			}
		}
	}
	return e, e.Name != ""
}

// execBase extracts the program name from an Exec= line, skipping env and
// flatpak wrappers.
func execBase(v string) string {
	fields := strings.Fields(v)
	for i := 0; i < len(fields); i++ {
		f := strings.Trim(fields[i], `"'`)
		switch {
		case f == "env" || strings.Contains(f, "=") && !strings.HasPrefix(f, "/"):
			continue
		case filepath.Base(f) == "flatpak":
			for _, a := range fields[i+1:] {
				if strings.HasPrefix(a, "--command=") {
					return strings.ToLower(strings.TrimPrefix(a, "--command="))
				}
			}
			for _, a := range fields[i+1:] {
				if !strings.HasPrefix(a, "-") && a != "run" {
					return strings.ToLower(a)
				}
			}
		default:
			return strings.ToLower(filepath.Base(f))
		}
	}
	return ""
}

var ignoredExe = map[string]bool{
	"logy": true, "gnome-shell": true, "plasmashell": true, "kwin_x11": true, "kwin_wayland": true,
	"xdg-desktop-portal": true, "nautilus": false, "gnome-terminal-server": false, "bash": true, "sh": true,
}

// Running lists GUI applications of the current user.
func Running() []Proc {
	entries := desktopEntries()
	byExe := map[string]desktopEntry{}
	for _, e := range entries {
		if e.NoDisplay {
			continue
		}
		for _, k := range []string{e.Exec, e.WMClass, strings.ToLower(e.ID)} {
			if k != "" {
				if _, ok := byExe[k]; !ok {
					byExe[k] = e
				}
			}
		}
	}
	uid := os.Getuid()
	dirs, _ := os.ReadDir("/proc")
	apps := map[string]*Proc{}
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		pdir := filepath.Join("/proc", d.Name())
		if st, err := os.Stat(pdir); err != nil || int(st.Sys().(*syscall.Stat_t).Uid) != uid {
			continue
		}
		exe, _ := os.Readlink(filepath.Join(pdir, "exe"))
		argv0 := ""
		if b, err := os.ReadFile(filepath.Join(pdir, "cmdline")); err == nil {
			argv0 = strings.SplitN(string(b), "\x00", 2)[0]
		}
		flatpakID := environValue(pdir, "FLATPAK_ID")
		var entry desktopEntry
		found := false
		for _, k := range []string{strings.ToLower(flatpakID), strings.ToLower(filepath.Base(exe)), strings.ToLower(filepath.Base(argv0))} {
			if k == "" || ignoredExe[k] {
				continue
			}
			if e, ok := byExe[k]; ok {
				entry, found = e, true
				break
			}
		}
		if !found {
			continue
		}
		key := entry.ID
		p := apps[key]
		if p == nil {
			exePath := exe
			if flatpakID != "" || exePath == "" {
				exePath = "/" + entry.ID
			}
			p = &Proc{PID: pid, Exe: exePath, Name: entry.Name, IconSrc: entry.Icon}
			if flatpakID != "" {
				home, _ := os.UserHomeDir()
				p.Hints = append(p.Hints, filepath.Join(home, ".var/app", flatpakID))
			}
			apps[key] = p
		}
		p.OpenLogs = append(p.OpenLogs, openLogs(pdir)...)
	}
	out := make([]Proc, 0, len(apps))
	for _, p := range apps {
		p.OpenLogs = dedupe(p.OpenLogs)
		out = append(out, *p)
	}
	return out
}

func environValue(pdir, key string) string {
	b, err := os.ReadFile(filepath.Join(pdir, "environ"))
	if err != nil {
		return ""
	}
	for _, kv := range strings.Split(string(b), "\x00") {
		if strings.HasPrefix(kv, key+"=") {
			return kv[len(key)+1:]
		}
	}
	return ""
}

func openLogs(pdir string) []string {
	fds, err := os.ReadDir(filepath.Join(pdir, "fd"))
	if err != nil {
		return nil
	}
	var out []string
	for _, fd := range fds {
		t, err := os.Readlink(filepath.Join(pdir, "fd", fd.Name()))
		if err == nil && strings.HasPrefix(t, "/") && !strings.HasPrefix(t, "/dev/") && !strings.HasPrefix(t, "/proc/") && IsLogFile(t) {
			out = append(out, t)
		}
	}
	return out
}

func dedupe(v []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range v {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// InstalledApps lists applications from .desktop files.
func InstalledApps() []Installed {
	var out []Installed
	for _, e := range desktopEntries() {
		if e.NoDisplay {
			continue
		}
		out = append(out, Installed{ID: cleanID(e.ID), Name: e.Name, Exe: "/" + e.ID, IconSrc: e.Icon})
	}
	return out
}

// InstalledSearchNames returns names to search for when discovering logs of an installed app.
func installedNames(a Installed) (names, companies, dirs []string) {
	names = []string{a.Name, strings.TrimPrefix(filepath.Base(a.Exe), "/")}
	parts := strings.Split(strings.TrimPrefix(a.Exe, "/"), ".")
	if len(parts) >= 3 { // reverse-DNS flatpak ids: com.vendor.App
		names = append(names, parts[len(parts)-1])
		companies = append(companies, parts[len(parts)-2])
		home, _ := os.UserHomeDir()
		dirs = append(dirs, filepath.Join(home, ".var/app", strings.TrimPrefix(a.Exe, "/")))
	}
	return
}

// Icon loads an application icon. src is an icon file path or a theme icon name.
func Icon(src string) ([]byte, string, error) {
	if src == "" {
		return nil, "", errors.New("kein Icon")
	}
	if strings.HasPrefix(src, "/") {
		return readIcon(src)
	}
	home, _ := os.UserHomeDir()
	bases := []string{filepath.Join(home, ".local/share/icons"), filepath.Join(home, ".icons"),
		filepath.Join(home, ".local/share/flatpak/exports/share/icons"), "/var/lib/flatpak/exports/share/icons",
		"/usr/local/share/icons", "/usr/share/icons"}
	themes := []string{"hicolor", "Papirus", "Adwaita", "breeze", "Yaru", "elementary"}
	sizes := []string{"256x256", "128x128", "96x96", "64x64", "48x48", "scalable", "512x512", "32x32"}
	for _, b := range bases {
		for _, t := range themes {
			for _, s := range sizes {
				for _, ext := range []string{".png", ".svg"} {
					if data, ct, err := readIcon(filepath.Join(b, t, s, "apps", src+ext)); err == nil {
						return data, ct, nil
					}
				}
			}
		}
	}
	for _, ext := range []string{".png", ".svg"} {
		if data, ct, err := readIcon(filepath.Join("/usr/share/pixmaps", src+ext)); err == nil {
			return data, ct, nil
		}
	}
	return nil, "", errors.New("Icon nicht gefunden")
}

func readIcon(path string) ([]byte, string, error) {
	ct := ""
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		ct = "image/png"
	case ".svg":
		ct = "image/svg+xml"
	default:
		return nil, "", errors.New("unbekanntes Format")
	}
	st, err := os.Stat(path)
	if err != nil || st.Size() > 4<<20 {
		return nil, "", errors.New("nicht lesbar")
	}
	b, err := os.ReadFile(path)
	return b, ct, err
}

// DisplayName returns a readable name for an executable.
func DisplayName(exe string) string {
	if exe == "" {
		return ""
	}
	return filepath.Base(exe)
}
