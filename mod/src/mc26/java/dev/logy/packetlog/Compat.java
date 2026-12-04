package dev.logy.packetlog;

import net.minecraft.network.protocol.Packet;
import net.minecraft.network.protocol.game.ServerboundContainerClickPacket;
import net.minecraft.network.protocol.game.ServerboundInteractPacket;
import net.minecraft.network.protocol.game.ServerboundPickItemFromBlockPacket;
import net.minecraft.network.protocol.game.ServerboundPlayerInputPacket;

import java.util.ArrayList;
import java.util.List;

/** Pakete, deren API sich zwischen 1.21.x und 26.x unterscheidet – Fassung für 26.x. */
final class Compat {
    private Compat() {}

    static String describe(Packet<?> p) {
        if (p instanceof ServerboundContainerClickPacket c) {
            return "Inventar-Klick: Container #" + c.containerId() + ", Slot " + c.slotNum() + ", Taste " + c.buttonNum()
                    + ", " + c.containerInput() + ", " + c.changedSlots().size() + " Slots geändert";
        }
        if (p instanceof ServerboundInteractPacket i) {
            return "Mit Entity #" + i.entityId() + " interagiert (" + Actions.hand(i.hand().name()) + ")"
                    + (i.usingSecondaryAction() ? " (mit Schleichen)" : "");
        }
        if (p instanceof ServerboundPlayerInputPacket in) {
            var k = in.input();
            List<String> keys = new ArrayList<>();
            if (k.forward()) keys.add("vorwärts");
            if (k.backward()) keys.add("rückwärts");
            if (k.left()) keys.add("links");
            if (k.right()) keys.add("rechts");
            if (k.jump()) keys.add("springen");
            if (k.shift()) keys.add("schleichen");
            if (k.sprint()) keys.add("sprinten");
            return "Tasten: " + (keys.isEmpty() ? "keine" : String.join(", ", keys));
        }
        if (p instanceof ServerboundPickItemFromBlockPacket b) {
            return "Block ausgewählt (Mausrad-Klick) bei " + Actions.pos(b.pos());
        }
        return null;
    }
}
