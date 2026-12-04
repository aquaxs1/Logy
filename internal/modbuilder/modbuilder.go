// Package modbuilder builds and installs the Logy packet logger mod for
// Minecraft (Fabric). The mod jars are compiled in CI (see mod/) and embedded;
// the builder writes the user's options into the jar and installs it into a
// Minecraft installation, launcher instance or server folder.
package modbuilder

import (
	"archive/zip"
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

//go:embed mods
var modsFS embed.FS

// Variant is one build of the mod for a range of Minecraft versions.
type Variant struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Range     string `json:"range"`
	File      string `json:"file"`
	Available bool   `json:"available"`
}

var variants = []Variant{
	{ID: "26", Label: "Minecraft 26.x", Range: "26.1 und neuer", File: "logy-packetlog-26.jar"},
	{ID: "1.21", Label: "Minecraft 1.20.5 – 1.21.x", Range: "1.20.5 bis 1.21.11", File: "logy-packetlog-1.21.jar"},
}

// Variants lists the mod builds contained in this Logy build.
func Variants() []Variant {
	out := make([]Variant, len(variants))
	for i, v := range variants {
		_, err := fs.Stat(modsFS, "mods/"+v.File)
		v.Available = err == nil
		out[i] = v
	}
	return out
}

// VariantFor picks the variant for a Minecraft version ("" if unsupported).
func VariantFor(mc string) string {
	if mc == "" {
		return ""
	}
	if !strings.HasPrefix(mc, "1.") {
		return "26"
	}
	var minor, patch int
	fmt.Sscanf(strings.TrimPrefix(mc, "1."), "%d.%d", &minor, &patch)
	if minor == 21 || (minor == 20 && patch >= 5) {
		return "1.21"
	}
	return ""
}

// Options are written into the mod's logy-packetlog.json.
type Options struct {
	Inbound          bool     `json:"inbound"`
	Outbound         bool     `json:"outbound"`
	Content          bool     `json:"content"`
	MaxContentLength int      `json:"maxContentLength"`
	SummarySeconds   int      `json:"summarySeconds"`
	MaxFileMB        int      `json:"maxFileMB"`
	Include          []string `json:"include"`
	Exclude          []string `json:"exclude"`
	ExcludeSent      []string `json:"excludeSent"`
	ThrottleMovement bool     `json:"throttleMovement"`
	Actions          bool     `json:"actions"`
	LiveLink         bool     `json:"liveLink"`
	LogyPort         int      `json:"logyPort"`
}

// DefaultExclude hides very frequent packets (movement, chunks, keep-alive …).
var DefaultExclude = []string{
	"*:keep_alive", "*:ping", "*:pong", "*:ping_request", "*:pong_response",
	"*:move_entity_*", "*:move_minecart_along_track", "*:set_entity_motion", "*:rotate_head",
	"*:teleport_entity", "*:entity_position_sync", "*:set_entity_data", "*:update_attributes",
	"*:level_chunk_with_light", "*:light_update", "*:forget_level_chunk", "*:chunk_batch_*", "*:chunks_biomes",
	"*:set_time", "*:bundle_delimiter",
	"*:section_blocks_update", "*:block_update", "*:sound", "*:sound_entity", "*:level_particles",
	"*:set_equipment", "*:animate", "*:set_chunk_cache_center", "*:block_destruction",
}

// DefaultOptions returns the recommended settings.
func DefaultOptions() Options {
	return Options{Inbound: true, Outbound: true, Content: true, MaxContentLength: 400, SummarySeconds: 10,
		MaxFileMB: 200, Exclude: DefaultExclude, ExcludeSent: []string{"*:client_tick_end"},
		ThrottleMovement: true, Actions: true, LiveLink: true, LogyPort: 7878}
}

// Build returns the mod jar for a variant with the given options embedded.
func Build(variant string, opt Options) ([]byte, string, error) {
	var v *Variant
	for i := range variants {
		if variants[i].ID == variant {
			v = &variants[i]
		}
	}
	if v == nil {
		return nil, "", fmt.Errorf("unbekannte Variante %q", variant)
	}
	src, err := modsFS.ReadFile("mods/" + v.File)
	if err != nil {
		return nil, "", errors.New("dieser Logy-Build enthält die Mod nicht (nur in den offiziellen Builds enthalten)")
	}
	if opt.MaxContentLength <= 0 {
		opt.MaxContentLength = 400
	}
	if opt.MaxFileMB <= 0 {
		opt.MaxFileMB = 200
	}
	if opt.LogyPort <= 0 {
		opt.LogyPort = 7878
	}
	if opt.Include == nil {
		opt.Include = []string{}
	}
	if opt.Exclude == nil {
		opt.Exclude = []string{}
	}
	if opt.ExcludeSent == nil {
		opt.ExcludeSent = []string{}
	}
	cfg, _ := json.MarshalIndent(opt, "", "  ")

	zr, err := zip.NewReader(bytes.NewReader(src), int64(len(src)))
	if err != nil {
		return nil, "", err
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, f := range zr.File {
		if f.Name == "logy-packetlog.json" {
			continue
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Method: f.Method, Modified: f.Modified})
		if err != nil {
			return nil, "", err
		}
		rc, err := f.Open()
		if err != nil {
			return nil, "", err
		}
		_, err = io.Copy(w, rc)
		rc.Close()
		if err != nil {
			return nil, "", err
		}
	}
	w, err := zw.Create("logy-packetlog.json")
	if err != nil {
		return nil, "", err
	}
	_, _ = w.Write(cfg)
	if err := zw.Close(); err != nil {
		return nil, "", err
	}
	return out.Bytes(), v.File, nil
}

// Target is a Minecraft installation, launcher instance or server.
type Target struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"` // client, instance, server
	Launcher  string `json:"launcher,omitempty"`
	Dir       string `json:"dir"`
	Version   string `json:"version,omitempty"`
	Loader    string `json:"loader,omitempty"`
	Fabric    bool   `json:"fabric"`
	Installed string `json:"installed,omitempty"` // path of an installed Logy mod
	Variant   string `json:"variant,omitempty"`
}

var nonID = regexp.MustCompile(`[^a-z0-9]+`)

func targetID(dir string) string {
	return strings.Trim(nonID.ReplaceAllString(strings.ToLower(dir), "-"), "-")
}

// Targets finds Minecraft installations and launcher instances.
func Targets(extra []string) []Target {
	home, _ := os.UserHomeDir()
	appdata := os.Getenv("APPDATA")
	var out []Target
	add := func(t Target) {
		if st, err := os.Stat(t.Dir); err != nil || !st.IsDir() {
			return
		}
		t.ID = targetID(t.Dir)
		for _, o := range out {
			if o.ID == t.ID {
				return
			}
		}
		inspect(&t)
		out = append(out, t)
	}
	var mcDir string
	if runtime.GOOS == "windows" {
		mcDir = filepath.Join(appdata, ".minecraft")
	} else {
		mcDir = filepath.Join(home, ".minecraft")
	}
	add(Target{Name: "Minecraft (Standard-Launcher)", Kind: "client", Launcher: "Minecraft Launcher", Dir: mcDir})

	type launcher struct{ name, glob string }
	var ls []launcher
	if runtime.GOOS == "windows" {
		local := os.Getenv("LOCALAPPDATA")
		ls = []launcher{
			{"Prism Launcher", filepath.Join(appdata, "PrismLauncher", "instances", "*")},
			{"MultiMC", filepath.Join(home, "MultiMC", "instances", "*")},
			{"CurseForge", filepath.Join(home, "curseforge", "minecraft", "Instances", "*")},
			{"Modrinth App", filepath.Join(appdata, "ModrinthApp", "profiles", "*")},
			{"Modrinth App", filepath.Join(appdata, "com.modrinth.theseus", "profiles", "*")},
			{"ATLauncher", filepath.Join(appdata, "ATLauncher", "instances", "*")},
			{"GDLauncher", filepath.Join(appdata, "gdlauncher_carbon", "data", "instances", "*", "instance")},
			{"Lunar Client", filepath.Join(local, "lunarclient", "profiles", "*")},
		}
	} else {
		ls = []launcher{
			{"Prism Launcher", filepath.Join(home, ".local/share/PrismLauncher/instances/*")},
			{"Prism Launcher", filepath.Join(home, ".var/app/org.prismlauncher.PrismLauncher/data/PrismLauncher/instances/*")},
			{"MultiMC", filepath.Join(home, ".local/share/multimc/instances/*")},
			{"Modrinth App", filepath.Join(home, ".local/share/ModrinthApp/profiles/*")},
			{"Modrinth App", filepath.Join(home, ".local/share/com.modrinth.theseus/profiles/*")},
			{"ATLauncher", filepath.Join(home, ".local/share/ATLauncher/instances/*")},
		}
	}
	for _, l := range ls {
		dirs, _ := filepath.Glob(l.glob)
		sort.Strings(dirs)
		for _, d := range dirs {
			game := d
			// Prism/MultiMC: <instance>/.minecraft oder <instance>/minecraft
			for _, sub := range []string{".minecraft", "minecraft"} {
				if st, err := os.Stat(filepath.Join(d, sub)); err == nil && st.IsDir() {
					game = filepath.Join(d, sub)
				}
			}
			add(Target{Name: filepath.Base(d), Kind: "instance", Launcher: l.name, Dir: game})
		}
	}
	for _, d := range extra {
		add(Target{Name: filepath.Base(d), Kind: "server", Dir: d})
	}
	return out
}

var (
	fabricVersionDir = regexp.MustCompile(`^fabric-loader-[\d.]+-(.+)$`)
	versionRe        = regexp.MustCompile(`(?:^|[-_ .])((?:1\.\d+(?:\.\d+)?)|(?:2\d\.\d+(?:\.\d+)?))(?:$|[-_ ])`)
)

// inspect fills in version, loader and existing installation of a target.
func inspect(t *Target) {
	if strings.HasSuffix(t.Dir, ".minecraft") && t.Kind == "client" {
		// Standard-Launcher: installierte Fabric-Profile in versions/
		vs, _ := os.ReadDir(filepath.Join(t.Dir, "versions"))
		best := ""
		for _, v := range vs {
			if m := fabricVersionDir.FindStringSubmatch(v.Name()); m != nil {
				t.Fabric = true
				if best == "" || compareMC(m[1], best) > 0 {
					best = m[1]
				}
			}
		}
		if best != "" {
			t.Version, t.Loader = best, "Fabric"
		}
	}
	// Prism/MultiMC: mmc-pack.json im Instanzordner
	if b, err := os.ReadFile(filepath.Join(filepath.Dir(t.Dir), "mmc-pack.json")); err == nil {
		var pack struct {
			Components []struct {
				UID     string `json:"uid"`
				Version string `json:"version"`
			} `json:"components"`
		}
		if json.Unmarshal(b, &pack) == nil {
			for _, c := range pack.Components {
				switch c.UID {
				case "net.minecraft":
					t.Version = c.Version
				case "net.fabricmc.fabric-loader":
					t.Fabric, t.Loader = true, "Fabric"
				case "net.minecraftforge":
					t.Loader = "Forge"
				case "net.neoforged":
					t.Loader = "NeoForge"
				case "org.quiltmc.quilt-loader":
					t.Fabric, t.Loader = true, "Quilt"
				}
			}
		}
	}
	// Modrinth App: profile.json
	if b, err := os.ReadFile(filepath.Join(t.Dir, "profile.json")); err == nil {
		var p struct {
			Metadata struct {
				GameVersion string `json:"game_version"`
				Loader      string `json:"loader"`
			} `json:"metadata"`
			GameVersion string `json:"game_version"`
			Loader      string `json:"loader"`
		}
		if json.Unmarshal(b, &p) == nil {
			gv, ld := p.GameVersion, p.Loader
			if gv == "" {
				gv, ld = p.Metadata.GameVersion, p.Metadata.Loader
			}
			if gv != "" {
				t.Version = gv
			}
			if ld != "" {
				t.Loader = strings.ToUpper(ld[:1]) + ld[1:]
				t.Fabric = ld == "fabric" || ld == "quilt"
			}
		}
	}
	// CurseForge: minecraftinstance.json
	if b, err := os.ReadFile(filepath.Join(t.Dir, "minecraftinstance.json")); err == nil {
		var p struct {
			GameVersion   string `json:"gameVersion"`
			BaseModLoader struct {
				Name string `json:"name"`
			} `json:"baseModLoader"`
		}
		if json.Unmarshal(b, &p) == nil {
			t.Version = p.GameVersion
			if n := strings.ToLower(p.BaseModLoader.Name); n != "" {
				t.Fabric = strings.HasPrefix(n, "fabric")
				t.Loader = strings.SplitN(p.BaseModLoader.Name, "-", 2)[0]
			}
		}
	}
	// Server: Fabric-Launcher-Jar im Ordner
	if t.Kind == "server" {
		jars, _ := filepath.Glob(filepath.Join(t.Dir, "*.jar"))
		for _, j := range jars {
			n := strings.ToLower(filepath.Base(j))
			if strings.Contains(n, "fabric") {
				t.Fabric, t.Loader = true, "Fabric"
			}
			if t.Version == "" {
				if m := versionRe.FindStringSubmatch(strings.TrimSuffix(n, ".jar")); m != nil {
					t.Version = m[1]
				}
			}
		}
		if _, err := os.Stat(filepath.Join(t.Dir, ".fabric")); err == nil {
			t.Fabric, t.Loader = true, "Fabric"
		}
	}
	if t.Version == "" && t.Kind == "instance" {
		if m := versionRe.FindStringSubmatch(t.Name); m != nil {
			t.Version = m[1]
		}
	}
	t.Variant = VariantFor(t.Version)
	if found, _ := filepath.Glob(filepath.Join(t.Dir, "mods", "logy-packetlog*.jar")); len(found) > 0 {
		t.Installed = found[0]
	}
}

// compareMC compares Minecraft versions ("1.21.1" < "1.21.10" < "26.1").
func compareMC(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			fmt.Sscanf(pa[i], "%d", &x)
		}
		if i < len(pb) {
			fmt.Sscanf(pb[i], "%d", &y)
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// Install writes the mod into <dir>/mods (replacing older Logy mod versions)
// and returns the path of the jar and of the packet log file.
func Install(dir, variant string, opt Options) (jarPath, logPath string, err error) {
	data, name, err := Build(variant, opt)
	if err != nil {
		return "", "", err
	}
	mods := filepath.Join(dir, "mods")
	if err := os.MkdirAll(mods, 0o755); err != nil {
		return "", "", err
	}
	old, _ := filepath.Glob(filepath.Join(mods, "logy-packetlog*.jar"))
	for _, o := range old {
		_ = os.Remove(o)
	}
	jarPath = filepath.Join(mods, name)
	if err := os.WriteFile(jarPath, data, 0o644); err != nil {
		return "", "", err
	}
	// Eine evtl. vorhandene Konfigurationsdatei würde die neuen Optionen überschreiben.
	_ = os.Remove(filepath.Join(dir, "config", "logy-packetlog.json"))
	return jarPath, filepath.Join(dir, "logs", "logy-packets.log"), nil
}

// Uninstall removes the Logy mod from <dir>/mods.
func Uninstall(dir string) error {
	old, _ := filepath.Glob(filepath.Join(dir, "mods", "logy-packetlog*.jar"))
	if len(old) == 0 {
		return errors.New("die Mod ist hier nicht installiert")
	}
	for _, o := range old {
		if err := os.Remove(o); err != nil {
			return err
		}
	}
	return nil
}
