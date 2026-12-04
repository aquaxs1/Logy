package dev.logy.packetlog;

import net.minecraft.network.protocol.Packet;
import net.minecraft.network.protocol.game.ServerboundContainerClickPacket;
import net.minecraft.network.protocol.game.ServerboundInteractPacket;
import net.minecraft.network.protocol.game.ServerboundPlayerInputPacket;
import net.minecraft.world.InteractionHand;
import net.minecraft.world.phys.Vec3;

import java.lang.reflect.Field;
import java.util.ArrayList;
import java.util.List;

/** Pakete, deren API sich zwischen 1.21.x und 26.x unterscheidet – Fassung für 1.20.5–1.21.x. */
final class Compat {
    private Compat() {}

    static String describe(Packet<?> p) {
        if (p instanceof ServerboundContainerClickPacket c) {
            return "Inventar-Klick: Container #" + c.getContainerId() + ", Slot " + c.getSlotNum() + ", Taste " + c.getButtonNum()
                    + ", " + c.getClickType().name() + ", Cursor " + Dump.fmt(c.getCarriedItem(), 0);
        }
        if (p instanceof ServerboundInteractPacket i) {
            String[] what = {"Interaktion"};
            i.dispatch(new ServerboundInteractPacket.Handler() {
                @Override public void onInteraction(InteractionHand hand) { what[0] = "Mit Entity interagiert (" + Actions.hand(hand.name()) + ")"; }
                @Override public void onInteraction(InteractionHand hand, Vec3 pos) { what[0] = "Mit Entity interagiert (" + Actions.hand(hand.name()) + ")"; }
                @Override public void onAttack() { what[0] = "Entity angegriffen"; }
            });
            return what[0] + " #" + firstInt(i) + (i.isUsingSecondaryAction() ? " (mit Schleichen)" : "");
        }
        if (p instanceof ServerboundPlayerInputPacket in) {
            List<String> keys = new ArrayList<>();
            if (in.getZza() > 0) keys.add("vorwärts");
            if (in.getZza() < 0) keys.add("rückwärts");
            if (in.getXxa() > 0) keys.add("links");
            if (in.getXxa() < 0) keys.add("rechts");
            if (in.isJumping()) keys.add("springen");
            if (in.isShiftKeyDown()) keys.add("schleichen");
            return "Eingabe (Fahrzeug): " + (keys.isEmpty() ? "keine Taste" : String.join(", ", keys));
        }
        return null;
    }

    private static String firstInt(Object o) {
        for (Field f : o.getClass().getDeclaredFields()) {
            if (f.getType() == int.class && !java.lang.reflect.Modifier.isStatic(f.getModifiers())) {
                try {
                    f.setAccessible(true);
                    return String.valueOf(f.getInt(o));
                } catch (Throwable ignored) {
                }
            }
        }
        return "?";
    }
}
