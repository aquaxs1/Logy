package modbuilder

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestVariantFor(t *testing.T) {
	cases := map[string]string{"1.21.1": "1.21", "1.21.11": "1.21", "1.20.6": "1.21", "1.20.4": "", "1.19.2": "", "26.1": "26", "26.3": "26", "": ""}
	for in, want := range cases {
		if got := VariantFor(in); got != want {
			t.Errorf("VariantFor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildAndInstall(t *testing.T) {
	var v string
	for _, x := range Variants() {
		if x.Available {
			v = x.ID
		}
	}
	if v == "" {
		t.Skip("keine Mod-Jars eingebettet (werden in der CI gebaut)")
	}
	opt := DefaultOptions()
	opt.Content = false
	opt.Exclude = []string{"*:foo"}
	data, name, err := Build(v, opt)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, f := range zr.File {
		found[f.Name] = true
		if f.Name == "logy-packetlog.json" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			var got Options
			if err := json.Unmarshal(b, &got); err != nil || got.Content || len(got.Exclude) != 1 {
				t.Fatalf("config not embedded: %s", b)
			}
		}
	}
	for _, need := range []string{"fabric.mod.json", "logy-packetlog.json", "logy-packetlog.mixins.json"} {
		if !found[need] {
			t.Errorf("%s fehlt im Jar", need)
		}
	}

	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "mods"), 0o755)
	os.WriteFile(filepath.Join(dir, "mods", "logy-packetlog-old.jar"), []byte("x"), 0o644)
	jar, logPath, err := Install(dir, v, opt)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(jar) != name || filepath.Base(logPath) != "logy-packets.log" {
		t.Fatalf("unexpected paths %s %s", jar, logPath)
	}
	if _, err := os.Stat(filepath.Join(dir, "mods", "logy-packetlog-old.jar")); err == nil {
		t.Fatal("old mod version not removed")
	}
	tg := Targets([]string{dir})
	ok := false
	for _, x := range tg {
		if x.Dir == dir && x.Installed != "" && x.Kind == "server" {
			ok = true
		}
	}
	if !ok {
		t.Fatalf("installed target not detected: %+v", tg)
	}
	if err := Uninstall(dir); err != nil {
		t.Fatal(err)
	}
}

func TestInspectPrism(t *testing.T) {
	inst := t.TempDir()
	game := filepath.Join(inst, "minecraft")
	os.MkdirAll(game, 0o755)
	os.WriteFile(filepath.Join(inst, "mmc-pack.json"), []byte(`{"components":[{"uid":"net.minecraft","version":"1.21.4"},{"uid":"net.fabricmc.fabric-loader","version":"0.16.9"}]}`), 0o644)
	tg := Target{Dir: game, Kind: "instance"}
	inspect(&tg)
	if tg.Version != "1.21.4" || !tg.Fabric || tg.Variant != "1.21" {
		t.Fatalf("bad inspection: %+v", tg)
	}
}

func TestServerVersionFromJar(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "fabric-server-mc.1.21.1-loader.0.16.14-launcher.1.1.0.jar"), nil, 0o644)
	tg := Target{Dir: dir, Kind: "server"}
	inspect(&tg)
	if tg.Version != "1.21.1" || !tg.Fabric || tg.Variant != "1.21" {
		t.Fatalf("bad server inspection: %+v", tg)
	}
}
