package dev.logy.packetlog.mixin;

import dev.logy.packetlog.PacketLogger;
import io.netty.channel.ChannelHandlerContext;
import net.minecraft.network.Connection;
import org.spongepowered.asm.mixin.Mixin;
import org.spongepowered.asm.mixin.injection.At;
import org.spongepowered.asm.mixin.injection.Inject;
import org.spongepowered.asm.mixin.injection.callback.CallbackInfo;

/**
 * Hängt sich in jede Netzwerkverbindung (Client und Server), sobald sie aktiv
 * wird, und fügt den Logy-Handler in die Netty-Pipeline ein. Er sitzt direkt
 * vor Minecrafts eigenem Paket-Handler und sieht daher die fertig
 * entschlüsselten und dekodierten Pakete.
 */
@Mixin(Connection.class)
public abstract class ConnectionMixin {
    @Inject(method = "channelActive", at = @At("TAIL"))
    private void logy$channelActive(ChannelHandlerContext ctx, CallbackInfo ci) {
        PacketLogger.attach((Connection) (Object) this, ctx);
    }
}
