// Package apps detects running and installed applications, finds their log
// files and extracts their icons.
package apps

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Proc is a running application (one entry per visible app, not per process).
type Proc struct {
	PID      int
	Exe      string   // full path of the executable
	Name     string   // display name (file description / desktop entry name)
	Title    string   // window title, if known
	Company  string   // publisher, if known
	IconSrc  string   // where to load the icon from (exe path, icon file or theme name)
	OpenLogs []string // log files the process currently has open (Linux)
	Hints    []string // additional directories worth searching (e.g. flatpak data dir)
}

// Installed is an application installed on this computer.
type Installed struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Publisher  string `json:"publisher,omitempty"`
	InstallDir string `json:"installDir,omitempty"`
	Exe        string `json:"exe,omitempty"`
	IconSrc    string `json:"-"`
}

// Key derives a stable identifier from an executable path ("C:\x\Foo.exe" -> "foo").
func Key(exe string) string {
	b := strings.ToLower(filepath.Base(strings.ReplaceAll(exe, `\`, "/")))
	b = strings.TrimSuffix(b, ".exe")
	return cleanID(b)
}

var nonID = regexp.MustCompile(`[^a-z0-9]+`)

func cleanID(s string) string {
	s = strings.Trim(nonID.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if s == "" {
		return "app"
	}
	return s
}

// Known describes an application whose log locations are known.
type Known struct {
	ID         string
	Name       string
	Exes       []string // executable keys (see Key)
	TitleMatch string   // required substring of the window title (case-insensitive), optional
	Windows    []string // path patterns on Windows
	Linux      []string // path patterns on Linux
	Hint       string
}

// Catalog of applications with known log locations.
var Catalog = []Known{
	{ID: "minecraft", Name: "Minecraft", Exes: []string{"javaw", "java", "minecraft", "minecraftlauncher"}, TitleMatch: "minecraft",
		Windows: []string{`%APPDATA%\.minecraft\logs\latest.log`, `%APPDATA%\.minecraft\logs\debug.log`, `%APPDATA%\.minecraft\logs\logy-packets.log`},
		Linux:   []string{`~/.minecraft/logs/latest.log`, `~/.minecraft/logs/debug.log`, `~/.minecraft/logs/logy-packets.log`}},
	{ID: "roblox", Name: "Roblox", Exes: []string{"robloxplayerbeta", "robloxstudiobeta", "robloxplayerlauncher", "sober", "org-vinegarhq-sober"},
		Windows: []string{`%LOCALAPPDATA%\Roblox\logs\*.log`},
		Linux:   []string{`~/.var/app/org.vinegarhq.Sober/data/sober/appData/logs/*.log`, `~/.local/share/vinegar/logs/*.log`}},
	{ID: "firefox", Name: "Firefox", Exes: []string{"firefox", "firefox-bin", "firefox-esr", "org-mozilla-firefox"},
		Windows: []string{`{LOGY}\firefox\*`}, Linux: []string{`{LOGY}/firefox/*`},
		Hint: `Firefox schreibt nur Logs, wenn es aktiviert ist: about:logging öffnen, "In Datei protokollieren" wählen und als Pfad den Ordner firefox im Logy-Konfigurationsordner angeben.`},
	{ID: "steam", Name: "Steam", Exes: []string{"steam", "steamwebhelper"},
		Windows: []string{`%ProgramFiles(x86)%\Steam\logs\*.txt`, `%ProgramFiles%\Steam\logs\*.txt`},
		Linux:   []string{`~/.steam/steam/logs/*.txt`, `~/.local/share/Steam/logs/*.txt`, `~/.var/app/com.valvesoftware.Steam/.local/share/Steam/logs/*.txt`}},
	{ID: "discord", Name: "Discord", Exes: []string{"discord", "discordptb", "discordcanary", "com-discordapp-discord"},
		Windows: []string{`%APPDATA%\discord\logs\*.log`, `%LOCALAPPDATA%\Discord\*.log`},
		Linux:   []string{`~/.config/discord/logs/*.log`, `~/.var/app/com.discordapp.Discord/config/discord/logs/*.log`}},
	{ID: "epicgames", Name: "Epic Games Launcher", Exes: []string{"epicgameslauncher"},
		Windows: []string{`%LOCALAPPDATA%\EpicGamesLauncher\Saved\Logs\*.log`}},
	{ID: "obs", Name: "OBS Studio", Exes: []string{"obs64", "obs", "com-obsproject-studio"},
		Windows: []string{`%APPDATA%\obs-studio\logs\*.txt`},
		Linux:   []string{`~/.config/obs-studio/logs/*.txt`, `~/.var/app/com.obsproject.Studio/config/obs-studio/logs/*.txt`}},
	{ID: "vscode", Name: "Visual Studio Code", Exes: []string{"code", "code-oss", "com-visualstudio-code"},
		Windows: []string{`%APPDATA%\Code\logs\*\*.log`, `%APPDATA%\Code\logs\*\window1\*.log`},
		Linux:   []string{`~/.config/Code/logs/*/*.log`, `~/.config/Code/logs/*/window1/*.log`}},
}

// Match returns the catalog entry for a running process.
func Match(p Proc) (Known, bool) {
	k := Key(p.Exe)
	for _, c := range Catalog {
		for _, e := range c.Exes {
			if e == k && (c.TitleMatch == "" || strings.Contains(strings.ToLower(p.Title+" "+p.Name), c.TitleMatch)) {
				return c, true
			}
		}
	}
	return Known{}, false
}

// IsLogFile reports whether a file looks like a log file.
func IsLogFile(path string) bool {
	l := strings.ToLower(path)
	base := filepath.Base(l)
	ext := filepath.Ext(base)
	switch ext {
	case ".log":
		return true
	case ".txt", ".out", ".err", ".jsonl", ".1", ".0":
		return strings.Contains(base, "log") || strings.Contains(filepath.Base(filepath.Dir(l)), "log")
	}
	return strings.Contains(base, ".log.") // rotated: app.log.1
}

var skipDirs = map[string]bool{
	"node_modules": true, "cache": true, "code cache": true, "gpucache": true, "shadercache": true,
	"service worker": true, "indexeddb": true, "blob_storage": true, "crashpad": true, "dawncache": true,
	"grshadercache": true, "webstorage": true, "extensions": true, ".git": true, "__pycache__": true,
}

// LogDirs are candidate base directories searched for an application's logs.
// The %VAR%/~ placeholders are resolved by the caller (see Discover).
func candidateRoots(names, companies []string) []string {
	home, _ := os.UserHomeDir()
	var roots []string
	add := func(p ...string) { roots = append(roots, filepath.Join(p...)) }
	env := func(k string) string { return os.Getenv(k) }
	for _, n := range names {
		if n == "" {
			continue
		}
		if isWindows {
			for _, b := range []string{env("LOCALAPPDATA"), env("APPDATA"), env("PROGRAMDATA"), filepath.Join(home, "Documents"), filepath.Join(home, "AppData", "LocalLow")} {
				if b != "" {
					add(b, n)
					for _, c := range companies {
						if c != "" {
							add(b, c, n)
						}
					}
				}
			}
			add(home, "."+strings.ToLower(n))
		} else {
			for _, b := range []string{".config", ".local/share", ".local/state", ".cache"} {
				add(home, b, n)
				add(home, b, strings.ToLower(n))
			}
			add(home, "."+strings.ToLower(n))
			for _, c := range companies {
				if c != "" {
					add(home, ".config", c, n)
					add(home, ".config", "unity3d", c, n) // Unity games (Player.log)
				}
			}
		}
	}
	return roots
}

// Discover searches typical places for log files of an application and
// returns glob patterns (one per directory, newest first).
func Discover(names, companies, extraDirs []string) []string {
	roots := append(candidateRoots(variants(names), variants(companies)), extraDirs...)
	type hit struct {
		pattern string
		mod     time.Time
	}
	best := map[string]time.Time{}
	seen := map[string]bool{}
	cutoff := time.Now().Add(-30 * 24 * time.Hour)
	for _, r := range roots {
		r = filepath.Clean(r)
		if r == "." || seen[r] {
			continue
		}
		seen[r] = true
		if st, err := os.Stat(r); err != nil || !st.IsDir() {
			continue
		}
		visited := 0
		_ = filepath.WalkDir(r, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			visited++
			if visited > 6000 {
				return filepath.SkipAll
			}
			if d.IsDir() {
				if p != r && (skipDirs[strings.ToLower(d.Name())] || depth(r, p) > 4) {
					return filepath.SkipDir
				}
				return nil
			}
			if !IsLogFile(p) {
				return nil
			}
			info, err := d.Info()
			if err != nil || info.Size() == 0 || info.ModTime().Before(cutoff) {
				return nil
			}
			pat := filepath.Join(filepath.Dir(p), "*"+filepath.Ext(p))
			if strings.Contains(strings.ToLower(filepath.Base(p)), ".log.") {
				pat = filepath.Join(filepath.Dir(p), "*.log*")
			}
			if info.ModTime().After(best[pat]) {
				best[pat] = info.ModTime()
			}
			return nil
		})
	}
	var hits []hit
	for p, m := range best {
		hits = append(hits, hit{p, m})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].mod.After(hits[j].mod) })
	var out []string
	for i, h := range hits {
		if i >= 4 {
			break
		}
		out = append(out, h.pattern)
	}
	return out
}

func depth(root, p string) int {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return 0
	}
	return strings.Count(rel, string(filepath.Separator)) + 1
}

// variants returns name spellings worth trying ("Foo Bar" -> "Foo Bar", "FooBar", "foo-bar").
func variants(names []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && len(s) > 1 && !seen[strings.ToLower(s)] {
			seen[strings.ToLower(s)] = true
			out = append(out, s)
		}
	}
	for _, n := range names {
		n = strings.TrimSuffix(strings.TrimSuffix(n, ".exe"), ".EXE")
		add(n)
		add(strings.ReplaceAll(n, " ", ""))
		add(strings.ReplaceAll(strings.ToLower(n), " ", "-"))
		// "Foo, Inc." -> "Foo"
		if i := strings.IndexAny(n, ",("); i > 0 {
			add(n[:i])
		}
		for _, suf := range []string{" Inc.", " Inc", " Ltd.", " GmbH", " LLC", " Corporation", " Corp."} {
			add(strings.TrimSuffix(n, suf))
		}
	}
	return out
}

// DiscoverRunning finds log patterns for a running application.
func DiscoverRunning(p Proc) []string {
	var pats []string
	for _, f := range p.OpenLogs {
		pats = append(pats, filepath.Join(filepath.Dir(f), "*"+filepath.Ext(f)))
	}
	names := []string{p.Name, strings.TrimSuffix(filepath.Base(p.Exe), filepath.Ext(p.Exe))}
	extra := append([]string{}, p.Hints...)
	if isWindows && p.Exe != "" {
		extra = append(extra, filepath.Dir(p.Exe))
	}
	pats = append(pats, Discover(names, []string{p.Company}, extra)...)
	return dedupeStrings(pats)
}

// DiscoverInstalled finds log patterns for an installed application.
func DiscoverInstalled(a Installed) []string {
	for _, c := range Catalog {
		if cleanID(c.Name) == a.ID || strings.EqualFold(c.Name, a.Name) {
			if isWindows {
				return c.Windows
			}
			return c.Linux
		}
	}
	names, companies, dirs := installedNames(a)
	return Discover(names, companies, dirs)
}

func dedupeStrings(v []string) []string {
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
