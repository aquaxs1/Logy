package dev.logy.packetlog;

import net.minecraft.core.BlockPos;
import net.minecraft.network.chat.Component;

import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.Modifier;
import java.time.temporal.TemporalAccessor;
import java.util.ArrayList;
import java.util.Collection;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.UUID;
import java.util.concurrent.ConcurrentHashMap;
import java.util.regex.Pattern;

/**
 * Liest den Inhalt eines Pakets per Reflection aus, wenn toString() nichts
 * Brauchbares liefert (viele Pakete sind normale Klassen, keine Records).
 * In verschleierten Versionen (1.21.x) heißen die Felder "field_12345" –
 * dann werden nur die Werte gezeigt.
 */
final class Dump {
    private static final Pattern OBFUSCATED = Pattern.compile("field_\\d+|f_\\d+_");
    private static final Pattern IDENTITY = Pattern.compile("^[\\w.$]+@[0-9a-f]+$");
    private static final Map<Class<?>, List<Field>> FIELDS = new ConcurrentHashMap<>();

    private Dump() {}

    static String of(Object o) {
        return of(o, 0);
    }

    private static String of(Object o, int depth) {
        List<String> parts = new ArrayList<>();
        for (Field f : fields(o.getClass())) {
            Object v;
            try {
                v = f.get(o);
            } catch (Throwable t) {
                continue;
            }
            String val = fmt(v, depth);
            parts.add(OBFUSCATED.matcher(f.getName()).matches() ? val : f.getName() + "=" + val);
        }
        return parts.isEmpty() ? "" : "[" + String.join(", ", parts) + "]";
    }

    private static List<Field> fields(Class<?> c) {
        return FIELDS.computeIfAbsent(c, k -> {
            List<Field> out = new ArrayList<>();
            for (Class<?> x = k; x != null && x != Object.class && x.getName().startsWith("net.minecraft"); x = x.getSuperclass()) {
                for (Field f : x.getDeclaredFields()) {
                    if (Modifier.isStatic(f.getModifiers())) continue;
                    try {
                        f.setAccessible(true);
                        out.add(f);
                    } catch (Throwable ignored) {
                    }
                }
            }
            return out;
        });
    }

    static String fmt(Object v, int depth) {
        if (v == null) return "null";
        try {
            if (v instanceof String s) return "\"" + (s.length() > 200 ? s.substring(0, 200) + "…" : s) + "\"";
            if (v instanceof Number || v instanceof Boolean || v instanceof Character) return String.valueOf(v);
            if (v instanceof Enum<?> e) return e.name();
            if (v instanceof UUID || v instanceof TemporalAccessor) return v.toString();
            if (v instanceof Component c) return "\"" + c.getString() + "\"";
            if (v instanceof BlockPos p) return p.getX() + " " + p.getY() + " " + p.getZ();
            if (v instanceof Optional<?> o) return o.map(x -> fmt(x, depth)).orElse("–");
            if (v instanceof byte[] b) return "<" + b.length + " Bytes>";
            if (v instanceof Object[] arr && depth == 0 && arr.length <= 8) {
                List<String> items = new ArrayList<>();
                for (Object x : arr) items.add(fmt(x, depth + 1));
                return "[" + String.join(", ", items) + "]";
            }
            if (v.getClass().isArray()) return "[" + Array.getLength(v) + " Einträge]";
            if (v instanceof Collection<?> c) {
                if (depth > 0) return "[" + c.size() + "]";
                List<String> items = new ArrayList<>();
                for (Object x : c) {
                    if (items.size() == 3) {
                        items.add("…");
                        break;
                    }
                    items.add(fmt(x, depth + 1));
                }
                return "[" + c.size() + ": " + String.join(", ", items) + "]";
            }
            if (v instanceof Map<?, ?> m) return "{" + m.size() + "}";
            String s = v.toString();
            if (IDENTITY.matcher(s).matches()) {
                // Minecraft-Objekt ohne toString(): eine Ebene tief hineinschauen.
                if (depth == 0 && v.getClass().getName().startsWith("net.minecraft")) {
                    String inner = of(v, depth + 1);
                    if (!inner.isEmpty()) return v.getClass().getSimpleName() + inner;
                }
                return v.getClass().getSimpleName();
            }
            return s.length() > 200 ? s.substring(0, 200) + "…" : s;
        } catch (Throwable t) {
            return v.getClass().getSimpleName();
        }
    }
}
