package dev.logy.packetlog;

import com.google.gson.Gson;
import net.fabricmc.api.EnvType;
import net.fabricmc.loader.api.FabricLoader;

import java.io.InputStream;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Properties;
import java.util.UUID;
import java.util.concurrent.ConcurrentLinkedDeque;
import java.util.concurrent.atomic.AtomicInteger;

/**
 * Live-Verbindung zur Logy-App auf diesem PC: schickt Sitzungsinfos, alle
 * Spiel-Logs und die Pakete per HTTP an http://127.0.0.1:&lt;port&gt;/api/minecraft/events.
 * Läuft Logy (noch) nicht, werden die letzten Ereignisse gepuffert und später
 * nachgeschickt.
 *
 * Wichtig: Diese Klasse darf selbst nichts loggen und nichts auf System.out/err
 * schreiben – Minecraft leitet beides in den Logger um, das gäbe eine Schleife.
 */
public final class LogyLink {
    private static final int MAX_BUFFER = 5000;
    private static final int MAX_BATCH = 2000;

    private static final String SESSION = UUID.randomUUID().toString();
    private static final long STARTED = System.currentTimeMillis();
    private static final ConcurrentLinkedDeque<Map<String, Object>> BUFFER = new ConcurrentLinkedDeque<>();
    private static final AtomicInteger SIZE = new AtomicInteger();
    private static final AtomicInteger CONNECTIONS = new AtomicInteger();
    private static final Gson GSON = new Gson();

    private static volatile boolean started;
    private static volatile boolean enabled = true;
    private static volatile String remote = "";
    private static volatile boolean connected;
    private static Map<String, Object> staticInfo;
    private static URI endpoint;

    private LogyLink() {}

    public static synchronized void start(PacketLogger.Config cfg) {
        if (started) return;
        started = true;
        enabled = cfg == null || cfg.liveLink;
        if (!enabled) return;
        int port = cfg == null || cfg.logyPort <= 0 ? 7878 : cfg.logyPort;
        endpoint = URI.create("http://127.0.0.1:" + port + "/api/minecraft/events");
        staticInfo = collectInfo();
        Thread t = new Thread(LogyLink::loop, "Logy-Link");
        t.setDaemon(true);
        t.start();
        Runtime.getRuntime().addShutdownHook(new Thread(() -> send(true), "Logy-Link-Bye"));
    }

    /** Eine Zeile aus dem Spiel-Log (Log4j). */
    public static void log(long time, String level, String thread, String logger, String msg) {
        if (!enabled) return;
        Map<String, Object> e = new LinkedHashMap<>();
        e.put("t", time);
        e.put("level", level);
        e.put("stream", "game");
        e.put("thread", thread);
        e.put("logger", logger);
        e.put("msg", msg);
        add(e);
    }

    /** Eine Paket- oder Verbindungszeile. */
    public static void packet(String level, String dir, String msg) {
        if (!enabled) return;
        Map<String, Object> e = new LinkedHashMap<>();
        e.put("t", System.currentTimeMillis());
        e.put("level", level);
        e.put("stream", "packets");
        e.put("dir", dir);
        e.put("msg", msg);
        add(e);
    }

    /** Eine lesbare Aktion (was an den Server geschickt wurde). */
    public static void action(String msg) {
        if (!enabled) return;
        Map<String, Object> e = new LinkedHashMap<>();
        e.put("t", System.currentTimeMillis());
        e.put("level", "INFO");
        e.put("stream", "actions");
        e.put("msg", msg);
        add(e);
    }

    public static void connectionOpened(boolean clientSide, String address) {
        if (clientSide) remote = address;
        else CONNECTIONS.incrementAndGet();
    }

    public static void connectionClosed(boolean clientSide) {
        if (clientSide) remote = "";
        else if (CONNECTIONS.get() > 0) CONNECTIONS.decrementAndGet();
    }

    private static void add(Map<String, Object> e) {
        BUFFER.addLast(e);
        if (SIZE.incrementAndGet() > MAX_BUFFER) {
            if (BUFFER.pollFirst() != null) SIZE.decrementAndGet();
        }
    }

    private static Map<String, Object> collectInfo() {
        FabricLoader fl = FabricLoader.getInstance();
        Map<String, Object> m = new LinkedHashMap<>();
        boolean client = fl.getEnvironmentType() == EnvType.CLIENT;
        m.put("id", SESSION);
        m.put("side", client ? "client" : "server");
        m.put("version", fl.getModContainer("minecraft").map(c -> c.getMetadata().getVersion().getFriendlyString()).orElse(""));
        m.put("loader", "Fabric");
        m.put("loaderVersion", fl.getModContainer("fabricloader").map(c -> c.getMetadata().getVersion().getFriendlyString()).orElse(""));
        m.put("mods", fl.getAllMods().size());
        m.put("gameDir", fl.getGameDir().toAbsolutePath().toString());
        m.put("java", System.getProperty("java.version"));
        m.put("os", System.getProperty("os.name"));
        m.put("pid", ProcessHandle.current().pid());
        m.put("started", STARTED);
        try {
            // Spielername aus den Startargumenten (ohne Zugangstoken).
            String[] args = fl.getLaunchArguments(true);
            for (int i = 0; i + 1 < args.length; i++) {
                if ("--username".equals(args[i])) m.put("player", args[i + 1]);
            }
        } catch (Throwable ignored) {
        }
        if (!client) {
            Path props = fl.getGameDir().resolve("server.properties");
            if (Files.exists(props)) {
                Properties p = new Properties();
                try (InputStream in = Files.newInputStream(props)) {
                    p.load(in);
                    m.put("motd", p.getProperty("motd", ""));
                    m.put("port", p.getProperty("server-port", "25565"));
                    m.put("world", p.getProperty("level-name", "world"));
                } catch (Exception ignored) {
                }
            }
        }
        return m;
    }

    private static Map<String, Object> info() {
        Map<String, Object> m = new LinkedHashMap<>(staticInfo);
        m.put("remote", remote);
        m.put("connections", CONNECTIONS.get());
        return m;
    }

    private static HttpClient client;

    private static void loop() {
        client = HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(2)).build();
        long lastSent = 0;
        while (true) {
            try {
                Thread.sleep(connected ? 500 : 5000);
            } catch (InterruptedException e) {
                return;
            }
            long now = System.currentTimeMillis();
            // Mit Ereignissen sofort senden, sonst alle 5 s als Lebenszeichen.
            if (BUFFER.isEmpty() && now - lastSent < 5000) continue;
            if (send(false)) lastSent = now;
        }
    }

    private static synchronized boolean send(boolean bye) {
        if (!enabled || endpoint == null) return false;
        List<Map<String, Object>> batch = new ArrayList<>();
        Map<String, Object> e;
        while (batch.size() < MAX_BATCH && (e = BUFFER.pollFirst()) != null) {
            SIZE.decrementAndGet();
            batch.add(e);
        }
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("session", info());
        body.put("events", batch);
        body.put("bye", bye);
        try {
            HttpClient c = client != null ? client : HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(1)).build();
            HttpRequest req = HttpRequest.newBuilder(endpoint)
                    .timeout(Duration.ofSeconds(bye ? 2 : 10))
                    .header("Content-Type", "application/json")
                    .POST(HttpRequest.BodyPublishers.ofString(GSON.toJson(body)))
                    .build();
            HttpResponse<Void> r = c.send(req, HttpResponse.BodyHandlers.discarding());
            connected = r.statusCode() / 100 == 2;
        } catch (Exception ex) {
            connected = false;
        }
        if (!connected) {
            // Logy nicht erreichbar: Ereignisse zurück an den Anfang des Puffers.
            for (int i = batch.size() - 1; i >= 0; i--) {
                BUFFER.addFirst(batch.get(i));
                if (SIZE.incrementAndGet() > MAX_BUFFER && BUFFER.pollLast() != null) SIZE.decrementAndGet();
            }
        }
        return connected;
    }
}
