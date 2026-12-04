<p align="center"><img src="assets/logy.png" width="96" alt="Logy"></p>

# Logy

**Logy** ist ein zentrales Log-Tool: Es erkennt automatisch, welche Apps gerade geöffnet sind (z.B. Firefox, Roblox, Minecraft), findet deren Log-Dateien und zeigt sie zusammen mit den Logs des Betriebssystems (Windows-Ereignisanzeige bzw. Linux-journald/syslog) live und durchsuchbar an. KI-Agenten können über **MCP** angeschlossen werden und alle Funktionen selbst nutzen.

Logy ist eine Desktop-App mit eigenem Fenster, ohne Konsole und ohne Browser. Unter Windows ist es eine einzelne `logy.exe`.

## Funktionen

- **Automatische App-Erkennung**: Jede geöffnete App bekommt einen eigenen Reiter mit ihrem Logo (aus der `.exe` bzw. dem Icon-Theme). Ein grüner Punkt zeigt, dass sie läuft. Ganz links steht „Alle“ (alles zusammen, zeitlich sortiert), daneben das System.
- **Frische Logs bei jedem Start**: Die Live-Ansicht zeigt nur, was seit dem Öffnen von Logy passiert ist. Die vorherige Sitzung wandert beim Start ins **Archiv** und wird dort 30 Tage aufbewahrt (einstellbar). Ältere Zeilen, die beim Start schon in den Log-Dateien standen, landen dort als „Vor dem Start“. Archivierte Sitzungen lassen sich genauso durchsuchen, filtern, kopieren und herunterladen.
- **Datenverkehr**: Zeigt, welche App gerade mit welchem Server verbunden ist (Hostname, IP, Port, Dienst, Dauer), dazu Download und Upload als Live-Diagramm. Das Öffnen und Trennen von Verbindungen landet zusätzlich im Reiter „Netzwerk“.
- **Minecraft live (Mod-Builder)**: Logy baut eine Fabric-Mod und installiert sie mit einem Klick. Sobald Minecraft läuft, verbindet sie sich mit Logy. Im Reiter **Minecraft** siehst du dann jede Sitzung (Client oder Server, Spieler, Version, Loader, Mods, verbundener Server), alle Spiel-Logs von Client und Server und jedes Paket (Chat, Logins, Kicks, Befehle …).
- **Live**: Neue Zeilen erscheinen sofort, die Ansicht lässt sich pausieren.
- **Suchen**: Volltext, optional als regulärer Ausdruck (`.*`) und mit Groß-/Kleinschreibung (`Aa`). Treffer werden hervorgehoben.
- **Filtern**: nach Level (Fatal, Fehler, Warnung, Info, Debug, Trace; Doppelklick zeigt nur ein Level) und nach Zeitraum.
- **Kopieren**: Auswahl (Klick, Strg+Klick, Umschalt+Klick, Strg+A) oder alle sichtbaren Einträge, auch mit Strg+C.
- **Download**: der aktuelle Filter als `.txt`, `.csv` oder `.json`.
- **Details & Kontext**: Ein Klick zeigt den kompletten Eintrag (z.B. einen Java-Stacktrace). Ein Doppelklick zeigt die Zeilen davor und danach.
- **KI-Agenten**: MCP-Server über HTTP und stdio, mehr dazu unten.

## Installation

Die fertigen Dateien liegen unter **Releases**. Jeder Build steht außerdem unter **Actions → Build → Artifacts**.

### Windows 10/11

`logy-windows-x64.zip` entpacken und `logy.exe` starten. Das Fenster nutzt die *Microsoft Edge WebView2 Runtime*, die in Windows 10/11 bereits enthalten ist. Falls sie fehlt, weist Logy beim Start darauf hin ([Download](https://go.microsoft.com/fwlink/p/?LinkId=2124703)).

### Linux (x64)

Benötigt GTK 3 und WebKitGTK 4.1. Auf Desktops mit GNOME ist das meist schon installiert:

```bash
sudo apt install libwebkit2gtk-4.1-0        # Debian/Ubuntu 22.04+
sudo dnf install webkit2gtk4.1              # Fedora
sudo pacman -S webkit2gtk-4.1               # Arch

tar -xzf logy-linux-x64.tar.gz
./logy
# optional ins Anwendungsmenü aufnehmen:
install -Dm755 logy ~/.local/bin/logy
install -Dm644 logy.png ~/.local/share/icons/hicolor/256x256/apps/logy.png
install -Dm644 logy.desktop ~/.local/share/applications/logy.desktop
```

### Befehle

```
logy                 App mit Fenster starten (Standard)
logy --browser       Oberfläche stattdessen im Browser öffnen
logy serve           nur Hintergrunddienst (API + MCP), kein Fenster
logy mcp             MCP über stdio für KI-Agenten
logy version
Optionen: --port 7878  --config pfad
```

Wird das Fenster geschlossen, beendet sich Logy. Ein zweiter Start öffnet ein weiteres Fenster zur laufenden Instanz. Logys eigene Meldungen landen in `logy.log` im Konfigurationsordner.

## Apps und Quellen

Logy prüft alle paar Sekunden, welche Apps ein Fenster geöffnet haben, und sucht deren Logs:

1. **Bekannte Apps** mit festen Log-Orten: Minecraft, Roblox, Firefox, Steam, Discord, Epic Games Launcher, OBS Studio und Visual Studio Code.
2. **Geöffnete Log-Dateien** des Prozesses (Linux).
3. **Typische Orte**: `%LOCALAPPDATA%`, `%APPDATA%`, `AppData\LocalLow` (Unity-Spiele), `%PROGRAMDATA%`, `Dokumente` und der Programmordner bzw. `~/.config`, `~/.local/share`, `~/.cache` und Flatpak-Ordner. Gesucht wird nach `*.log` sowie `*.txt` in Log-Ordnern, die in den letzten 30 Tagen geändert wurden.

Hat die Erkennung nichts oder das Falsche gefunden, öffne den Reiter und klicke auf **Ordner wählen** oder **Dateien wählen**. Alternativ geht das unter **Einstellungen → Apps & Quellen → Pfade**. Dort kannst du außerdem

- eine **installierte App aus der Liste** hinzufügen (Windows: alle Programme aus „Apps & Features“; Linux: alle Programme aus dem Anwendungsmenü). Logy sucht dann deren Logs.
- einen **Ordner** hinzufügen (alle Log-Dateien darin und in Unterordnern) oder einzelne **Dateien**. Beides wählst du im eingebauten Dateibrowser aus.

Pfade dürfen Platzhalter enthalten:

| Platzhalter | Bedeutung |
|---|---|
| `*` | beliebige Zeichen (Glob), z.B. `logs\*.log` |
| `<ordner>\**` | alle Log-Dateien im Ordner und seinen Unterordnern |
| `~` | Benutzerordner |
| `%APPDATA%`, `%LOCALAPPDATA%`, … | Windows-Umgebungsvariablen |
| `$HOME`, `$XDG_…` | Linux-Umgebungsvariablen |
| `{LOGY}` | Logy-Konfigurationsordner |

> **Firefox** schreibt standardmäßig keine Log-Dateien. Öffne `about:logging`, wähle „In Datei protokollieren“ und gib als Pfad den Ordner `firefox` im Logy-Konfigurationsordner an. Unter Windows ist das `%APPDATA%\Logy\firefox`, unter Linux `~/.config/Logy/firefox`.

Logy speichert im Ordner `%APPDATA%\Logy` (Windows) bzw. `~/.config/Logy` (Linux):

| Datei/Ordner | Inhalt |
|---|---|
| `config.json` | Einstellungen und manuell hinzugefügte Quellen |
| `archive/` | Archivierte Sitzungen (gzip-komprimiertes JSON Lines) |
| `icons/` | Zwischengespeicherte App-Logos |
| `logy.log` | Logys eigene Meldungen |

Pro Quelle werden die 5 neuesten passenden Dateien verfolgt.

**Systemlogs:** Unter Windows liest Logy die Protokolle *System*, *Application* und *Setup*. *Security* kommt nur dazu, wenn Logy als Administrator läuft. Unter Linux kommen die Systemlogs aus `journalctl`, ersatzweise aus `/var/log/syslog` bzw. `/var/log/messages`.

## Datenverkehr

Der Button **Datenverkehr** zeigt alle offenen Netzwerkverbindungen, gruppiert nach App und mit App-Logo. Zu jeder Verbindung siehst du die Gegenstelle mit Hostname (Reverse-DNS), IP und Port, den Dienst (z.B. HTTPS oder Minecraft), das Protokoll (TCP/UDP) und wie lange sie schon besteht. Oben stehen Download und Upload pro Sekunde mit einem Diagramm der letzten 2 Minuten.

- Logy sieht nur **Metadaten** (wer mit wem), keine Inhalte. Verschlüsselter Verkehr bleibt verschlüsselt.
- Die Datenmenge wird für alle Netzwerkadapter zusammen gemessen. Pro App liefert Windows sie nur mit Administratorrechten.
- UDP-Sockets werden nur für erkannte Apps angezeigt, sonst wäre die Liste voller System-Sockets.
- Abschalten lässt sich die Überwachung unter Einstellungen → Allgemein.

## Minecraft live (Mod-Builder)

Was Minecraft-Server und -Client austauschen, ist auf dem Netzwerk verschlüsselt und komprimiert. Deshalb liest die Logy-Mod die Pakete **im Spiel selbst** mit, nachdem sie entschlüsselt und dekodiert wurden.

1. Klicke auf **Mod-Builder**.
2. Wähle das Ziel. Logy findet den Standard-Launcher (`.minecraft`), Instanzen von Prism Launcher, MultiMC, CurseForge, Modrinth App und ATLauncher. Server-Ordner fügst du selbst hinzu.
3. Die Minecraft-Version wird erkannt: **1.20.5 – 1.21.x** oder **26.x**.
4. Wähle die Optionen: empfangene und/oder gesendete Pakete, Paketinhalt, häufige Pakete ausblenden (Bewegung, Chunks, Keep-Alive …), Statistik-Intervall und maximale Dateigröße.
5. Klicke auf **Mod bauen & installieren**. Logy schreibt deine Einstellungen in die Mod, legt sie in den `mods`-Ordner (eine ältere Logy-Mod wird ersetzt) und richtet den passenden Reiter ein.

Voraussetzung ist der **[Fabric Loader](https://fabricmc.net/use/)** auf dem Client, dem Server oder beiden; Fabric API wird nicht benötigt.

### Der Reiter „Minecraft“

Startet Minecraft oder ein Minecraft-Server mit der Mod **auf demselben PC**, meldet sich die Mod bei Logy (`http://127.0.0.1:7878/api/minecraft/events`). Daraufhin erscheint der Reiter **Minecraft**:

- **Sitzungskarten** für jeden Client und Server, mit Live-/Beendet-Status. Client-Karten zeigen den Spielernamen, Minecraft- und Fabric-Version, die Anzahl der Mods, mit welchem Server der Client gerade verbunden ist und seit wann er läuft. Server-Karten zeigen Servername (MOTD), Welt, Port und offene Verbindungen. Dazu kommen jeweils die Zähler für Logzeilen, Pakete und Fehler.
- Filter über die Schalter oben, ein Klick auf eine Karte zeigt nur diese Sitzung:
  - **Spiel-Log**: alle Zeilen aus dem Spiel-Log (dasselbe wie `latest.log`, inklusive Stacktraces).
  - **Aktionen**: was du an den Server schickst, lesbar auf Deutsch. Zum Beispiel `Chat: „hi“`, `Befehl: /home`, `Block abgebaut bei 12 64 -3 (Seite oben)`, `Rechtsklick auf Block …`, `Hotbar-Slot 3 gewählt`, `Inventar-Klick: Slot 36 …`, `Sprinten begonnen`, `Bewegung: Position … · Blick … · am Boden`, `Schild beschrieben …`, `Respawn`. Auf einem Server steht davor, von welchem Client die Aktion kam.
  - **An Server (C→S)**: jedes Paket vom Client an den Server, mit Inhalt.
  - **Vom Server (S→C)**: jedes Paket vom Server an den Client, mit Inhalt.
  - **Sitzungen**: gestartet, verbunden, getrennt, beendet, abgestürzt, dazu die Statistik.

**Was ausgeblendet wird:** Gesendetes wird **vollständig** geloggt. Nur deine Bewegungen fasst die Mod zu höchstens einer Zeile pro Sekunde zusammen (mit Anzahl), und `client_tick_end` (20× pro Sekunde, ohne Inhalt) fehlt. Vom Server wird standardmäßig Rauschen ausgeblendet: Chunks, Entity-Bewegungen, Sounds, Partikel. Beides lässt sich im Mod-Builder abschalten. Den Inhalt eines Pakets liest die Mod notfalls per Reflection aus. Unter 1.21.x heißen die Felder im Spiel `field_12345`, dort werden nur die Werte gezeigt.
- Läuft Logy beim Spielstart noch nicht, puffert die Mod die letzten 5000 Ereignisse und schickt sie nach, sobald Logy erreichbar ist.
- Meldet sich eine Sitzung 20 Sekunden lang nicht mehr, markiert Logy sie als beendet und vermerkt „Spiel beendet oder abgestürzt?“.

Die Live-Verbindung geht nur zu Logy auf demselben Computer (127.0.0.1). Bei einem Server auf einem anderen Rechner bleibt dort die Datei `logs/logy-packets.log`.

Zusätzlich schreibt die Mod alle Pakete nach `logs/logy-packets.log`:

```
2026-12-02T20:37:59.123+01:00 INFO  [C→S] minecraft:chat  [message=Hallo Welt, …]
2026-12-02T20:38:02.456+01:00 WARN  [S→C] minecraft:disconnect  [reason=…]
2026-12-02T20:38:09.000+01:00 DEBUG [Statistik] Statistik 10s: 523 empfangen, 120 gesendet, 480 ausgeblendet. Häufigste: …
```

`S→C` heißt Server an Client, `C→S` Client an Server. Bei jedem Spielstart wird die Datei neu begonnen; die vorherige bleibt als `logy-packets.old.log` erhalten, frühere Sitzungen liegen außerdem im Logy-Archiv. Feineinstellungen sind auch nachträglich in `config/logy-packetlog.json` möglich. Dort gibt es `include`, `exclude` (Pakete vom Server) und `excludeSent` (Pakete an den Server), jeweils mit Platzhaltern wie `*:move_*`. Außerdem `throttleMovement`, `actions`, `liveLink` (Verbindung zu Logy an/aus) und `logyPort`.

Der Quellcode der Mod liegt in `mod/`:

```bash
cd mod
./gradlew build              # Minecraft 1.21.x
./gradlew build -Pmc=26.1    # Minecraft 26.x
```

Zum Bauen wird Java 25 gebraucht. Die fertigen Jars landen in `mod/build/libs`. Für einen lokalen Logy-Build mit Mod kopierst du sie als `logy-packetlog-1.21.jar` bzw. `logy-packetlog-26.jar` nach `internal/modbuilder/mods/`.

> Bitte nur auf eigenen Servern bzw. mit Einverständnis der Betreiber verwenden. Die Mod liest ausschließlich die Verbindung der eigenen Minecraft-Installation mit.

## KI-Agenten (MCP)

Logy ist ein [Model Context Protocol](https://modelcontextprotocol.io) Server. Der Dialog „🤖 KI-Agenten“ in der Oberfläche zeigt die fertigen Konfigurationen an.

**HTTP** (Logy muss laufen): `http://127.0.0.1:7878/mcp`

```bash
claude mcp add --transport http logy http://127.0.0.1:7878/mcp
```

**stdio**, z.B. für Claude Desktop oder Cursor:

```json
{
  "mcpServers": {
    "logy": { "command": "C:\\Tools\\logy.exe", "args": ["mcp"] }
  }
}
```

Läuft Logy bereits, leitet `logy mcp` alle Anfragen an diese Instanz weiter, sodass Agent und Oberfläche dieselben Daten sehen. Läuft Logy noch nicht, startet `logy mcp` es selbst im Hintergrund.

### Tools

| Tool | Zweck |
|---|---|
| `list_sources` | Alle Reiter: System, erkannte laufende Apps, manuelle Quellen (Status, Pfade, Dateien, Zähler) |
| `list_archives` | Archivierte Sitzungen; deren ID funktioniert als `archive` bei Abfrage, Zusammenfassung und Export |
| `query_logs` | Suchen und filtern (Quelle, Level, Mindest-Level, Text/Regex, Zeitraum, Limit/Offset) |
| `get_log_context` | Zeilen vor und nach einem Eintrag |
| `summarize_problems` | Warnungen und Fehler gruppiert mit Häufigkeit, guter Einstieg für eine Analyse |
| `get_stats` | Zähler pro Quelle und Level |
| `export_logs` | Export als txt/csv/json, als Antwort oder in eine Datei |
| `find_log_files` | Pfadmuster testen |
| `list_installed_apps` / `add_installed_app` | Installierte Apps auflisten und als Reiter hinzufügen |
| `list_connections` | Aktuelle Netzwerkverbindungen pro App und Datenrate |
| `list_minecraft_sessions` | Live verbundene Minecraft-Clients und -Server mit Spieler, Version, Loader, Zählern |
| `list_minecraft_targets` / `install_packet_logger` | Minecraft-Installationen finden und die Logy-Mod installieren |
| `add_source` / `update_source` / `remove_source` | Reiter verwalten (auch Pfade erkannter Apps korrigieren) |

## REST-API

| Methode & Pfad | Beschreibung |
|---|---|
| `GET /api/logs?sources=&levels=&minLevel=&q=&regex=1&case=1&since=&until=&limit=&offset=` | Einträge abfragen |
| `GET /api/export?format=txt\|csv\|json&…` | Download |
| `GET /api/stream` | Server-Sent Events mit neuen Einträgen |
| `GET /api/stats` | Zähler |
| `GET/POST /api/sources`, `PUT/DELETE /api/sources/{id}` | Quellen verwalten |
| `GET /api/logs/{id}/context?n=25` | Kontext |
| `GET /api/archive`, `DELETE /api/archive/{id}` | Archiv; alle Abfragen akzeptieren `&archive=<id>` |
| `GET /api/installed`, `POST /api/installed/{id}` | Installierte Apps |
| `GET /api/icons/{id}` | App-Logo |
| `GET /api/traffic` | Verbindungen und Datenrate |
| `GET /api/minecraft`, `POST /api/minecraft/events` | Minecraft-Sitzungen bzw. Empfang von der Mod |
| `GET /api/modbuilder`, `POST /api/modbuilder/install`, `GET /api/modbuilder/download` | Mod-Builder |
| `GET/PUT /api/settings` | Aufbewahrung, App-Erkennung, Systemlogs |
| `POST /mcp` | MCP (JSON-RPC 2.0) |

`since`/`until` akzeptieren RFC3339, `2006-01-02 15:04`, Unix-Millisekunden oder relative Angaben wie `15m`, `2h`, `1d`.

## Sicherheit

Logy lauscht ausschließlich auf `127.0.0.1`. Anfragen mit fremdem `Host`- oder `Origin`-Header werden abgelehnt (Schutz vor DNS-Rebinding). Die Log-Dateien werden nur gelesen, nie verändert.

## Entwickeln

```bash
go test ./...
go run . --port 7979
# Windows-Build von Linux aus (ohne Konsole):
GOOS=windows GOARCH=amd64 go build -ldflags "-H windowsgui" -o logy.exe .
```

Das Design folgt dem **AQX-Stil** (aqua.is-a.dev): ein schwarzer Sternenhimmel mit Farbschein, Liquid-Glas-Flächen mit Lichtkante und Maus-Lichtfleck, Karten, die sich zur Maus neigen, Pillen-Buttons mit Leuchten, ein magnetischer Haupt-Button mit Lichtstreif und als Schriften Bodoni Moda, Inter Tight und JetBrains Mono (alle SIL OFL, mitgeliefert in `internal/server/web/fonts`). Das Aussehen steckt in `internal/server/web/theme.css`, die Effekte am Ende von `app.js`. Wer im System „Bewegung reduzieren“ eingestellt hat, bekommt keine Animationen. Das Logo liegt als Vektorgrafik in `assets/logo.svg`, die Icons der Oberfläche stammen aus [Lucide](https://lucide.dev) (ISC-Lizenz). Logy ist in Go geschrieben. Die Oberfläche (`internal/server/web`) ist in die Binärdatei eingebettet. Das Fenster öffnet `internal/gui`: unter Windows mit WebView2 (reines Go, kein cgo), unter Linux mit GTK3/WebKitGTK (cgo, `libgtk-3-dev libwebkit2gtk-4.1-dev`). Icon, Manifest und Versionsinfo der `.exe` kommen aus `winres/` (erzeugt mit `go-winres make --in winres/winres.json --arch amd64 --out rsrc`).
