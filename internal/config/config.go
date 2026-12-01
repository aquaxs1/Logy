// Package config loads and saves Logy's settings (log sources, port, ...).
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Source is an application whose log files Logy collects.
type Source struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Paths   []string `json:"paths"`
	Enabled bool     `json:"enabled"`
	Color   string   `json:"color,omitempty"`
	Hint    string   `json:"hint,omitempty"`
}

// Config is the persisted configuration.
type Config struct {
	Port       int      `json:"port"`
	SystemLogs bool     `json:"systemLogs"`
	MaxEntries int      `json:"maxEntries"`
	MaxFiles   int      `json:"maxFilesPerSource"`
	Sources    []Source `json:"sources"`
}

// DefaultPort is the port the web UI and agent API listen on.
const DefaultPort = 7878

// Dir returns Logy's config directory.
func Dir() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = "."
	}
	return filepath.Join(d, "Logy")
}

// DefaultPath returns the default config file location.
func DefaultPath() string { return filepath.Join(Dir(), "config.json") }

// Default returns the configuration used on first start.
func Default() Config {
	c := Config{Port: DefaultPort, SystemLogs: true, MaxEntries: 200000, MaxFiles: 5}
	if runtime.GOOS == "windows" {
		c.Sources = []Source{
			{ID: "firefox", Name: "Firefox", Enabled: true, Color: "#ff7139",
				Paths: []string{`{LOGY}\firefox\*`, `%APPDATA%\Mozilla\Firefox\Profiles\*\*.log`},
				Hint:  `Firefox schreibt nur Logs, wenn es aktiviert ist: about:logging öffnen, "In Datei protokollieren" wählen und als Pfad den Ordner firefox im Logy-Konfigurationsordner angeben.`},
			{ID: "roblox", Name: "Roblox", Enabled: true, Color: "#e2231a",
				Paths: []string{`%LOCALAPPDATA%\Roblox\logs\*.log`}},
			{ID: "minecraft", Name: "Minecraft", Enabled: true, Color: "#62b47a",
				Paths: []string{`%APPDATA%\.minecraft\logs\latest.log`, `%APPDATA%\.minecraft\logs\debug.log`}},
		}
	} else {
		c.Sources = []Source{
			{ID: "firefox", Name: "Firefox", Enabled: true, Color: "#ff7139",
				Paths: []string{`{LOGY}/firefox/*`, `~/.mozilla/firefox/*/*.log`},
				Hint:  `Firefox schreibt nur Logs, wenn es aktiviert ist: about:logging öffnen, "In Datei protokollieren" wählen und als Pfad den Ordner firefox im Logy-Konfigurationsordner angeben.`},
			{ID: "roblox", Name: "Roblox", Enabled: true, Color: "#e2231a",
				Paths: []string{`~/.var/app/org.vinegarhq.Sober/data/sober/appData/logs/*.log`, `~/.local/share/vinegar/logs/*.log`}},
			{ID: "minecraft", Name: "Minecraft", Enabled: true, Color: "#62b47a",
				Paths: []string{`~/.minecraft/logs/latest.log`, `~/.minecraft/logs/debug.log`}},
		}
	}
	return c
}

// Load reads the config file, creating it with defaults if it does not exist.
func Load(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		c := Default()
		return c, Save(path, c)
	}
	if err != nil {
		return Config{}, err
	}
	c := Default()
	c.Sources = nil
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, err
	}
	if c.Port == 0 {
		c.Port = DefaultPort
	}
	if c.MaxEntries <= 0 {
		c.MaxEntries = 200000
	}
	if c.MaxFiles <= 0 {
		c.MaxFiles = 5
	}
	return c, nil
}

// Save writes the config file atomically.
func Save(path string, c Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

var winEnvRe = regexp.MustCompile(`%([A-Za-z0-9_()]+)%`)

// ExpandPath resolves ~, {LOGY}, %VAR% and $VAR in a path pattern.
func ExpandPath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.ReplaceAll(p, "{LOGY}", Dir())
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if h, err := os.UserHomeDir(); err == nil {
			p = h + p[1:]
		}
	}
	p = winEnvRe.ReplaceAllStringFunc(p, func(m string) string {
		if v, ok := os.LookupEnv(m[1 : len(m)-1]); ok {
			return v
		}
		return m
	})
	if strings.Contains(p, "$") {
		p = os.ExpandEnv(p)
	}
	return filepath.Clean(p)
}

var idCleanRe = regexp.MustCompile(`[^a-z0-9]+`)

// MakeID derives a source id from a display name.
func MakeID(name string) string {
	id := strings.Trim(idCleanRe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if id == "" {
		id = "app"
	}
	return id
}
