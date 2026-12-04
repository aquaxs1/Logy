package dev.logy.packetlog;

import net.minecraft.core.BlockPos;
import net.minecraft.network.protocol.Packet;
import net.minecraft.network.protocol.game.ServerboundChatCommandPacket;
import net.minecraft.network.protocol.game.ServerboundChatCommandSignedPacket;
import net.minecraft.network.protocol.game.ServerboundChatPacket;
import net.minecraft.network.protocol.game.ServerboundClientCommandPacket;
import net.minecraft.network.protocol.game.ServerboundContainerClosePacket;
import net.minecraft.network.protocol.game.ServerboundEditBookPacket;
import net.minecraft.network.protocol.game.ServerboundMovePlayerPacket;
import net.minecraft.network.protocol.game.ServerboundPlayerActionPacket;
import net.minecraft.network.protocol.game.ServerboundPlayerCommandPacket;
import net.minecraft.network.protocol.game.ServerboundRenameItemPacket;
import net.minecraft.network.protocol.game.ServerboundSetCarriedItemPacket;
import net.minecraft.network.protocol.game.ServerboundSetCreativeModeSlotPacket;
import net.minecraft.network.protocol.game.ServerboundSignUpdatePacket;
import net.minecraft.network.protocol.game.ServerboundSwingPacket;
import net.minecraft.network.protocol.game.ServerboundUseItemOnPacket;
import net.minecraft.network.protocol.game.ServerboundUseItemPacket;

import java.util.Locale;
import java.util.Map;

/**
 * Übersetzt, was der Client an den Server schickt, in lesbare Aktionen
 * ("Befehl: /home", "Block abgebaut bei 12 64 -3" …). Unbekannte Pakete → null.
 * Jede Übersetzung ist abgesichert: Ändert Minecraft eine Methode, bleibt nur
 * die rohe Paketzeile.
 */
final class Actions {
    private Actions() {}

    private static final Map<String, String> PLAYER_ACTION = Map.of(
            "START_DESTROY_BLOCK", "Block abbauen begonnen",
            "ABORT_DESTROY_BLOCK", "Abbauen abgebrochen",
            "STOP_DESTROY_BLOCK", "Block abgebaut",
            "DROP_ALL_ITEMS", "Ganzen Stapel fallen gelassen",
            "DROP_ITEM", "Item fallen gelassen",
            "RELEASE_USE_ITEM", "Item losgelassen (z.B. Bogen gespannt)",
            "SWAP_ITEM_WITH_OFFHAND", "Item mit Zweithand getauscht");

    private static final Map<String, String> PLAYER_COMMAND = Map.of(
            "PRESS_SHIFT_KEY", "Schleichen begonnen",
            "RELEASE_SHIFT_KEY", "Schleichen beendet",
            "STOP_SLEEPING", "Aufgestanden (Bett)",
            "START_SPRINTING", "Sprinten begonnen",
            "STOP_SPRINTING", "Sprinten beendet",
            "START_RIDING_JUMP", "Reittier-Sprung begonnen",
            "STOP_RIDING_JUMP", "Reittier-Sprung beendet",
            "OPEN_INVENTORY", "Reittier-Inventar geöffnet",
            "START_FALL_FLYING", "Elytra-Flug gestartet");

    static String describe(Packet<?> p) {
        try {
            if (p instanceof ServerboundChatPacket c) return "Chat: „" + c.message() + "“";
            if (p instanceof ServerboundChatCommandPacket c) return "Befehl: /" + c.command();
            if (p instanceof ServerboundChatCommandSignedPacket c) return "Befehl: /" + c.command();
            if (p instanceof ServerboundPlayerActionPacket a) {
                String what = PLAYER_ACTION.getOrDefault(a.getAction().name(), a.getAction().name());
                String name = a.getAction().name();
                if (name.contains("DESTROY")) return what + " bei " + pos(a.getPos()) + " (Seite " + dir(a.getDirection().name()) + ")";
                return what;
            }
            if (p instanceof ServerboundUseItemOnPacket u) {
                var hit = u.getHitResult();
                return "Rechtsklick auf Block bei " + pos(hit.getBlockPos()) + " (Seite " + dir(hit.getDirection().name()) + ", " + hand(u.getHand().name()) + ")";
            }
            if (p instanceof ServerboundUseItemPacket u) return "Item benutzt (" + hand(u.getHand().name()) + ")";
            if (p instanceof ServerboundSwingPacket s) return "Arm geschwungen (" + hand(s.getHand().name()) + ")";
            if (p instanceof ServerboundSetCarriedItemPacket s) return "Hotbar-Slot " + (s.getSlot() + 1) + " gewählt";
            if (p instanceof ServerboundContainerClosePacket c) return "Container geschlossen (#" + c.getContainerId() + ")";
            if (p instanceof ServerboundClientCommandPacket c) {
                return switch (c.getAction().name()) {
                    case "PERFORM_RESPAWN" -> "Respawn";
                    case "REQUEST_STATS" -> "Statistiken angefordert";
                    default -> "Client-Befehl " + c.getAction().name();
                };
            }
            if (p instanceof ServerboundPlayerCommandPacket c) return PLAYER_COMMAND.getOrDefault(c.getAction().name(), "Spieler-Befehl " + c.getAction().name());
            if (p instanceof ServerboundSignUpdatePacket s) return "Schild beschrieben bei " + pos(s.getPos()) + ": „" + String.join(" | ", s.getLines()) + "“";
            if (p instanceof ServerboundRenameItemPacket r) return "Item umbenannt: „" + r.getName() + "“";
            if (p instanceof ServerboundEditBookPacket b) return "Buch bearbeitet: " + b.pages().size() + " Seiten" + b.title().map(t -> ", Titel „" + t + "“").orElse("");
            if (p instanceof ServerboundSetCreativeModeSlotPacket c) return "Kreativ-Inventar Slot " + c.slotNum() + ": " + Dump.fmt(c.itemStack(), 0);
            if (p instanceof ServerboundMovePlayerPacket m) return movement(m);
        } catch (Throwable ignored) {
            // Methode in dieser Minecraft-Version anders – unten versuchen, sonst nur rohe Zeile.
        }
        try {
            return Compat.describe(p);
        } catch (Throwable ignored) {
            return null;
        }
    }

    static String movement(ServerboundMovePlayerPacket m) {
        StringBuilder sb = new StringBuilder("Bewegung:");
        if (m.hasPosition()) {
            sb.append(String.format(Locale.ROOT, " Position %.2f %.2f %.2f", m.getX(0), m.getY(0), m.getZ(0)));
        }
        if (m.hasRotation()) {
            sb.append(String.format(Locale.ROOT, " · Blick %.0f° / %.0f°", m.getYRot(0), m.getXRot(0)));
        }
        sb.append(m.isOnGround() ? " · am Boden" : " · in der Luft");
        return sb.toString();
    }

    static String pos(BlockPos p) {
        return p.getX() + " " + p.getY() + " " + p.getZ();
    }

    static String hand(String h) {
        return "OFF_HAND".equals(h) ? "Zweithand" : "Haupthand";
    }

    static String dir(String d) {
        return switch (d) {
            case "DOWN" -> "unten";
            case "UP" -> "oben";
            case "NORTH" -> "Norden";
            case "SOUTH" -> "Süden";
            case "WEST" -> "Westen";
            case "EAST" -> "Osten";
            default -> d.toLowerCase(Locale.ROOT);
        };
    }
}
