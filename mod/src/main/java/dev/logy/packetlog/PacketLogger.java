package dev.logy.packetlog;

import com.google.gson.Gson;
import io.netty.channel.ChannelDuplexHandler;
import io.netty.channel.ChannelHandlerContext;
import io.netty.channel.ChannelPipeline;
import io.netty.channel.ChannelPromise;
import net.fabricmc.loader.api.FabricLoader;
import net.minecraft.network.Connection;
import net.minecraft.network.protocol.BundlePacket;
import net.minecraft.network.protocol.Packet;
import net.minecraft.network.protocol.PacketFlow;
import net.minecraft.network.protocol.game.ServerboundMovePlayerPacket;

import java.io.BufferedWriter;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.Reader;
import java.net.SocketAddress;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardCopyOption;
import java.nio.file.StandardOpenOption;
import java.time.OffsetDateTime;
import java.time.format.DateTimeFormatter;
import java.time.temporal.ChronoUnit;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.atomic.AtomicLong;
import java.util.regex.Pattern;

/**
 * Schreibt alle Pakete einer Verbindung lesbar nach logs/logy-packets.log.
 * Format pro Zeile: ISO-Zeit, Level, Richtung, Paket-ID, Inhalt.
 */
public final class PacketLogger {
    private static final String HANDLER_NAME = "logy_packetlog";
    private static final DateTimeFormatter TS = DateTimeFormatter.ISO_OFFSET_DATE_TIME;
    private static final Pattern IDENTITY = Pattern.compile("^[\\w.$]+@[0-9a-f]+$");

    static Config config;
    private static final LinkedBlockingQueue<String> QUEUE = new LinkedBlockingQueue<>(100_000);
    private static final AtomicLong DROPPED = new AtomicLong();
    private static volatile boolean started;
    private static Path file;
    private static List<Pattern> include = List.of();
    private static List<Pattern> exclude = List.of();
    private static List<Pattern> excludeSent = List.of();

    // Statistik (auch gefilterte Pakete werden gezählt)
    private static final Map<String, Long> STATS = new HashMap<>();
    private static long statIn, statOut, statFiltered;

    private PacketLogger() {}

    /** Konfiguration der Mod (aus dem Jar, überschreibbar durch config/logy-packetlog.json). */
    public static final class Config {
        public boolean inbound = true;
        public boolean outbound = true;
        public boolean content = true;
        public int maxContentLength = 400;
        public int summarySeconds = 10;
        public int maxFileMB = 200;
        public List<String> include = new ArrayList<>();
        /** Ausgeblendete Pakete vom Server (S→C), z.B. Chunk- und Entity-Updates. */
        public List<String> exclude = new ArrayList<>();
        /** Ausgeblendete Pakete an den Server (C→S); standardmäßig fast nichts. */
        public List<String> excludeSent = new ArrayList<>(List.of("*:client_tick_end"));
        /** Gesendete Bewegungen höchstens einmal pro Sekunde (mit Anzahl) zeigen. */
        public boolean throttleMovement = true;
        /** Gesendete Pakete zusätzlich als lesbare Aktion ("Befehl: /home"). */
        public boolean actions = true;
        /** Live-Verbindung zur Logy-App auf diesem PC. */
        public boolean liveLink = true;
        public int logyPort = 7878;
    }

    /** Startet den Logger (idempotent); wird vom Mod-Initializer und beim ersten Paket aufgerufen. */
    public static synchronized void start() {
        if (started) return;
        started = true;
        config = loadConfig();
        include = compile(config.include);
        exclude = compile(config.exclude);
        excludeSent = compile(config.excludeSent);
        Path dir = FabricLoader.getInstance().getGameDir().resolve("logs");
        file = dir.resolve("logy-packets.log");
        try {
            Files.createDirectories(dir);
            if (Files.exists(file)) {
                Files.move(file, dir.resolve("logy-packets.old.log"), StandardCopyOption.REPLACE_EXISTING);
            }
        } catch (Exception ignored) {
        }
        Thread t = new Thread(PacketLogger::writerLoop, "Logy-PacketLog-Writer");
        t.setDaemon(true);
        t.start();
        if (config.summarySeconds > 0) {
            Thread s = new Thread(PacketLogger::summaryLoop, "Logy-PacketLog-Summary");
            s.setDaemon(true);
            s.start();
        }
        line("INFO", "Logy", "Paket-Logger gestartet (" + FabricLoader.getInstance().getEnvironmentType()
                + "), Datei: " + file.toAbsolutePath());
    }

    private static Config loadConfig() {
        Gson gson = new Gson();
        Path override = FabricLoader.getInstance().getConfigDir().resolve("logy-packetlog.json");
        try {
            if (Files.exists(override)) {
                try (Reader r = Files.newBufferedReader(override, StandardCharsets.UTF_8)) {
                    Config c = gson.fromJson(r, Config.class);
                    if (c != null) return c;
                }
            }
            try (InputStream in = PacketLogger.class.getResourceAsStream("/logy-packetlog.json")) {
                if (in != null) {
                    Config c = gson.fromJson(new InputStreamReader(in, StandardCharsets.UTF_8), Config.class);
                    if (c != null) return c;
                }
            }
        } catch (Exception e) {
            System.err.println("[Logy] Konfiguration fehlerhaft, verwende Standard: " + e);
        }
        return new Config();
    }

    private static List<Pattern> compile(List<String> globs) {
        List<Pattern> out = new ArrayList<>();
        if (globs == null) return out;
        for (String g : globs) {
            if (g == null || g.isBlank()) continue;
            String re = Pattern.quote(g.trim().toLowerCase()).replace("*", "\\E.*\\Q");
            out.add(Pattern.compile(re));
        }
        return out;
    }

    /** Fügt den Logger in die Pipeline einer frisch aktivierten Verbindung ein. */
    public static void attach(Connection connection, ChannelHandlerContext ctx) {
        try {
            start();
            ChannelPipeline p = ctx.pipeline();
            if (p.get(HANDLER_NAME) != null) return;
            Handler handler = new Handler(connection);
            p.addBefore(ctx.name(), HANDLER_NAME, handler);
            boolean clientSide = connection.getReceiving() == PacketFlow.CLIENTBOUND;
            String a = addr(ctx.channel().remoteAddress());
            handler.peer = a;
            String msg = (clientSide ? "Client verbunden mit Server " : "Client verbunden von ") + a;
            line("INFO", "Verbindung", msg);
            LogyLink.connectionOpened(clientSide, a);
            LogyLink.packet("INFO", "Verbindung", msg);
        } catch (Throwable t) {
            line("ERROR", "Logy", "Konnte Verbindung nicht überwachen: " + t);
        }
    }

    private static String addr(SocketAddress a) {
        return a == null ? "(lokal)" : a.toString();
    }

    static final class Handler extends ChannelDuplexHandler {
        private final boolean clientSide;
        /** Gegenstelle (auf dem Server: der Spieler-Client), für Aktionszeilen. */
        String peer = "";
        long lastMove;
        int movesSkipped;

        Handler(Connection c) {
            boolean cs;
            try {
                cs = c.getReceiving() == PacketFlow.CLIENTBOUND;
            } catch (Throwable t) {
                cs = FabricLoader.getInstance().getEnvironmentType().name().equals("CLIENT");
            }
            this.clientSide = cs;
        }

        @Override
        public void channelRead(ChannelHandlerContext ctx, Object msg) throws Exception {
            if (config.inbound && msg instanceof Packet<?> p) {
                packet(this, true, clientSide, p);
            }
            super.channelRead(ctx, msg);
        }

        @Override
        public void write(ChannelHandlerContext ctx, Object msg, ChannelPromise promise) throws Exception {
            if (config.outbound && msg instanceof Packet<?> p) {
                packet(this, false, clientSide, p);
            }
            super.write(ctx, msg, promise);
        }

        @Override
        public void channelInactive(ChannelHandlerContext ctx) throws Exception {
            String msg = "Verbindung getrennt: " + addr(ctx.channel().remoteAddress());
            line("WARN", "Verbindung", msg);
            LogyLink.connectionClosed(clientSide);
            LogyLink.packet("WARN", "Verbindung", msg);
            super.channelInactive(ctx);
        }

        @Override
        public void exceptionCaught(ChannelHandlerContext ctx, Throwable cause) throws Exception {
            String msg = "Netzwerkfehler (" + addr(ctx.channel().remoteAddress()) + "): " + cause;
            line("ERROR", "Verbindung", msg);
            LogyLink.packet("ERROR", "Verbindung", msg);
            super.exceptionCaught(ctx, cause);
        }
    }

    private static void packet(Handler h, boolean inbound, boolean clientSide, Packet<?> p) {
        if (p instanceof BundlePacket<?> b) {
            for (Object sub : b.subPackets()) {
                if (sub instanceof Packet<?> sp) packet(h, inbound, clientSide, sp);
            }
            return;
        }
        // Richtung aus Sicht des Spiels: S→C = Server an Client, C→S = Client an Server.
        boolean toClient = inbound == clientSide;
        String dir = toClient ? "S→C" : "C→S";
        String id = packetId(p);
        String key = id.toLowerCase();
        boolean shown = (include.isEmpty() || matches(include, key)) && !matches(toClient ? exclude : excludeSent, key);
        // Gesendete Bewegungen (bis zu 20 pro Sekunde) zusammenfassen.
        String moveNote = "";
        if (shown && !toClient && config.throttleMovement && p instanceof ServerboundMovePlayerPacket) {
            long now = System.currentTimeMillis();
            if (now - h.lastMove < 1000) {
                h.movesSkipped++;
                shown = false;
            } else {
                if (h.movesSkipped > 0) moveNote = " (+" + h.movesSkipped + " weitere seit der letzten Zeile)";
                h.lastMove = now;
                h.movesSkipped = 0;
            }
        }
        synchronized (STATS) {
            if (inbound) statIn++; else statOut++;
            if (!shown) statFiltered++;
            STATS.merge(id, 1L, Long::sum);
        }
        if (!shown) return;
        String level = key.contains("disconnect") || key.endsWith(":login_disconnect") ? "WARN" : "INFO";
        StringBuilder sb = new StringBuilder(id);
        if (config.content) {
            String c = content(p);
            if (!c.isEmpty()) sb.append("  ").append(c);
        }
        sb.append(moveNote);
        line(level, dir, sb.toString());
        LogyLink.packet(level, dir, sb.toString());
        // Was an den Server geht, zusätzlich als lesbare Aktion.
        if (!toClient && config.actions) {
            String action = Actions.describe(p);
            if (action != null) {
                if (!clientSide && !h.peer.isEmpty()) action = "[" + h.peer + "] " + action;
                action += moveNote;
                line("INFO", "Aktion", action);
                LogyLink.action(action);
            }
        }
    }

    private static boolean matches(List<Pattern> pats, String key) {
        for (Pattern pt : pats) if (pt.matcher(key).matches()) return true;
        return false;
    }

    /** Lesbare Paket-ID, z.B. "minecraft:system_chat" (ab 1.20.5), sonst der Klassenname. */
    static String packetId(Packet<?> p) {
        try {
            var type = p.type();
            if (type != null) return String.valueOf(type.id());
        } catch (Throwable ignored) {
        }
        return p.getClass().getSimpleName();
    }

    private static String content(Packet<?> p) {
        String s;
        try {
            s = String.valueOf(p);
        } catch (Throwable t) {
            return "";
        }
        if (IDENTITY.matcher(s).matches()) {
            // Normale Klasse ohne toString(): Felder auslesen.
            try {
                s = Dump.of(p);
            } catch (Throwable t) {
                return "";
            }
            if (s.isEmpty()) return "";
        }
        // "ClientboundXyzPacket[a=1]" -> "[a=1]"; Paketname steht schon in der ID.
        int br = s.indexOf('[');
        if (br > 0 && br < 80 && s.endsWith("]")) s = s.substring(br);
        s = s.replace('\n', ' ').replace('\r', ' ');
        int max = Math.max(40, config.maxContentLength);
        if (s.length() > max) s = s.substring(0, max) + "…";
        return s;
    }

    static void line(String level, String dir, String msg) {
        String ts = OffsetDateTime.now().truncatedTo(ChronoUnit.MILLIS).format(TS);
        if (!QUEUE.offer(ts + " " + String.format("%-5s", level) + " [" + dir + "] " + msg)) {
            DROPPED.incrementAndGet();
        }
    }

    private static void summaryLoop() {
        while (true) {
            try {
                Thread.sleep(config.summarySeconds * 1000L);
            } catch (InterruptedException e) {
                return;
            }
            long in, out, filtered;
            List<Map.Entry<String, Long>> top;
            synchronized (STATS) {
                in = statIn; out = statOut; filtered = statFiltered;
                top = new ArrayList<>(STATS.entrySet());
                statIn = statOut = statFiltered = 0;
                STATS.clear();
            }
            if (in + out == 0) continue;
            top.sort((a, b) -> Long.compare(b.getValue(), a.getValue()));
            StringBuilder sb = new StringBuilder();
            sb.append("Statistik ").append(config.summarySeconds).append("s: ").append(in).append(" empfangen, ")
                    .append(out).append(" gesendet, ").append(filtered).append(" ausgeblendet. Häufigste: ");
            for (int i = 0; i < Math.min(5, top.size()); i++) {
                if (i > 0) sb.append(", ");
                sb.append(top.get(i).getKey()).append(" ×").append(top.get(i).getValue());
            }
            long d = DROPPED.getAndSet(0);
            if (d > 0) sb.append(". ").append(d).append(" Zeilen verworfen (zu viel Verkehr)");
            line("DEBUG", "Statistik", sb.toString());
            LogyLink.packet("DEBUG", "Statistik", sb.toString());
        }
    }

    private static void writerLoop() {
        long max = Math.max(1, config.maxFileMB) * 1024L * 1024L;
        long written = 0;
        boolean capped = false;
        BufferedWriter w = null;
        List<String> batch = new ArrayList<>();
        while (true) {
            try {
                batch.clear();
                batch.add(QUEUE.take());
                QUEUE.drainTo(batch, 5000);
                if (w == null) {
                    w = Files.newBufferedWriter(file, StandardCharsets.UTF_8,
                            StandardOpenOption.CREATE, StandardOpenOption.APPEND);
                }
                for (String l : batch) {
                    if (written > max) {
                        if (!capped) {
                            w.write(OffsetDateTime.now().format(TS) + " WARN  [Logy] Maximale Dateigröße ("
                                    + config.maxFileMB + " MB) erreicht – weitere Pakete werden nicht mehr protokolliert.\n");
                            capped = true;
                        }
                        break;
                    }
                    w.write(l);
                    w.write('\n');
                    written += l.length() + 1;
                }
                w.flush();
            } catch (InterruptedException e) {
                return;
            } catch (Exception e) {
                System.err.println("[Logy] Schreiben fehlgeschlagen: " + e);
                w = null;
                try {
                    Thread.sleep(2000);
                } catch (InterruptedException ie) {
                    return;
                }
            }
        }
    }
}
