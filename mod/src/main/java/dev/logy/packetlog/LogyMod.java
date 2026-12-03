package dev.logy.packetlog;

import net.fabricmc.api.ModInitializer;
import org.apache.logging.log4j.LogManager;
import org.apache.logging.log4j.core.LogEvent;
import org.apache.logging.log4j.core.LoggerContext;
import org.apache.logging.log4j.core.appender.AbstractAppender;
import org.apache.logging.log4j.core.config.Configuration;
import org.apache.logging.log4j.core.config.Property;

import java.io.PrintWriter;
import java.io.StringWriter;

/**
 * Einstiegspunkt (Client und Server): startet Paket-Logger und Logy-Link und
 * hängt einen Log4j-Appender an, der jede Zeile des Spiel-Logs an Logy schickt.
 */
public final class LogyMod implements ModInitializer {
    @Override
    public void onInitialize() {
        PacketLogger.start();
        LogyLink.start(PacketLogger.config);
        if (PacketLogger.config == null || PacketLogger.config.liveLink) {
            installAppender();
        }
    }

    private static void installAppender() {
        try {
            LoggerContext ctx = (LoggerContext) LogManager.getContext(false);
            Configuration cfg = ctx.getConfiguration();
            if (cfg.getAppender("LogyLink") != null) return;
            AbstractAppender appender = new AbstractAppender("LogyLink", null, null, true, Property.EMPTY_ARRAY) {
                @Override
                public void append(LogEvent e) {
                    String msg = e.getMessage() == null ? "" : e.getMessage().getFormattedMessage();
                    Throwable th = e.getThrown();
                    if (th != null) {
                        StringWriter sw = new StringWriter();
                        th.printStackTrace(new PrintWriter(sw));
                        msg = msg + "\n" + sw.toString().stripTrailing();
                    }
                    LogyLink.log(e.getTimeMillis(), e.getLevel().name(), e.getThreadName(), e.getLoggerName(), msg);
                }
            };
            appender.start();
            cfg.addAppender(appender);
            cfg.getRootLogger().addAppender(appender, null, null);
            ctx.updateLoggers();
        } catch (Throwable t) {
            PacketLogger.line("WARN", "Logy", "Spiel-Log kann nicht an Logy gesendet werden: " + t);
        }
    }
}
