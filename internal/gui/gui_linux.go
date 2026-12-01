//go:build linux && cgo

// Package gui opens Logy's native application window.
package gui

/*
#cgo pkg-config: gtk+-3.0 webkit2gtk-4.1
#include <stdlib.h>
#include <string.h>
#include <gtk/gtk.h>
#include <webkit2/webkit2.h>

// Save downloads (txt/csv/json export) into the user's download folder.
static gboolean logy_decide_destination(WebKitDownload *d, gchar *suggested, gpointer u) {
	const gchar *dir = g_get_user_special_dir(G_USER_DIRECTORY_DOWNLOAD);
	if (!dir) dir = g_get_home_dir();
	g_mkdir_with_parents(dir, 0755);
	gchar *path = g_build_filename(dir, suggested, NULL);
	gchar *uri = g_filename_to_uri(path, NULL, NULL);
	webkit_download_set_destination(d, uri);
	g_free(uri);
	g_free(path);
	return TRUE;
}

static void logy_download_finished(WebKitDownload *d, gpointer win) {
	const gchar *dest = webkit_download_get_destination(d);
	if (!dest) return;
	gchar *path = g_filename_from_uri(dest, NULL, NULL);
	GtkWidget *dlg = gtk_message_dialog_new(GTK_WINDOW(win), GTK_DIALOG_DESTROY_WITH_PARENT,
		GTK_MESSAGE_INFO, GTK_BUTTONS_OK, "Gespeichert unter:\n%s", path ? path : dest);
	gtk_window_set_title(GTK_WINDOW(dlg), "Download");
	g_signal_connect_swapped(dlg, "response", G_CALLBACK(gtk_widget_destroy), dlg);
	gtk_widget_show(dlg);
	g_free(path);
}

static void logy_download_started(WebKitWebContext *ctx, WebKitDownload *d, gpointer win) {
	g_signal_connect(d, "decide-destination", G_CALLBACK(logy_decide_destination), NULL);
	g_signal_connect(d, "finished", G_CALLBACK(logy_download_finished), win);
}

// Export responses are attachments: download them instead of displaying them.
static gboolean logy_decide_policy(WebKitWebView *wv, WebKitPolicyDecision *dec, WebKitPolicyDecisionType type, gpointer u) {
	if (type != WEBKIT_POLICY_DECISION_TYPE_RESPONSE) return FALSE;
	WebKitURIResponse *resp = webkit_response_policy_decision_get_response(WEBKIT_RESPONSE_POLICY_DECISION(dec));
	const gchar *uri = webkit_uri_response_get_uri(resp);
	if (uri && strstr(uri, "/api/export")) {
		webkit_policy_decision_download(dec);
		return TRUE;
	}
	return FALSE;
}

// External links open in the system browser instead of inside the app.
static gboolean logy_external(WebKitWebView *wv, WebKitPolicyDecision *dec, WebKitPolicyDecisionType type, gpointer base) {
	if (type != WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION && type != WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION) return FALSE;
	WebKitNavigationAction *a = webkit_navigation_policy_decision_get_navigation_action(WEBKIT_NAVIGATION_POLICY_DECISION(dec));
	const gchar *uri = webkit_uri_request_get_uri(webkit_navigation_action_get_request(a));
	if (uri && g_str_has_prefix(uri, "http") && !g_str_has_prefix(uri, (const gchar *)base)) {
		gtk_show_uri_on_window(NULL, uri, GDK_CURRENT_TIME, NULL);
		webkit_policy_decision_ignore(dec);
		return TRUE;
	}
	return FALSE;
}

static gboolean logy_policy(WebKitWebView *wv, WebKitPolicyDecision *dec, WebKitPolicyDecisionType type, gpointer base) {
	if (logy_external(wv, dec, type, base)) return TRUE;
	return logy_decide_policy(wv, dec, type, NULL);
}

static int logy_run(const char *url, const char *base, const char *title, const unsigned char *icon, int icon_len, int debug) {
	if (!gtk_init_check(NULL, NULL)) return 1;
	GtkWidget *win = gtk_window_new(GTK_WINDOW_TOPLEVEL);
	gtk_window_set_title(GTK_WINDOW(win), title);
	gtk_window_set_default_size(GTK_WINDOW(win), 1400, 860);
	gtk_window_set_position(GTK_WINDOW(win), GTK_WIN_POS_CENTER);
	g_set_prgname("logy");
	g_set_application_name("Logy");
	if (icon && icon_len > 0) {
		GdkPixbufLoader *l = gdk_pixbuf_loader_new();
		if (gdk_pixbuf_loader_write(l, icon, icon_len, NULL) && gdk_pixbuf_loader_close(l, NULL)) {
			GdkPixbuf *pb = gdk_pixbuf_loader_get_pixbuf(l);
			if (pb) gtk_window_set_icon(GTK_WINDOW(win), pb);
		}
		g_object_unref(l);
	}
	WebKitWebContext *ctx = webkit_web_context_get_default();
	g_signal_connect(ctx, "download-started", G_CALLBACK(logy_download_started), win);
	GtkWidget *wv = webkit_web_view_new_with_context(ctx);
	WebKitSettings *s = webkit_web_view_get_settings(WEBKIT_WEB_VIEW(wv));
	webkit_settings_set_enable_developer_extras(s, debug);
	webkit_settings_set_javascript_can_access_clipboard(s, TRUE);
	g_signal_connect(wv, "decide-policy", G_CALLBACK(logy_policy), g_strdup(base));
	gtk_container_add(GTK_CONTAINER(win), wv);
	g_signal_connect(win, "destroy", G_CALLBACK(gtk_main_quit), NULL);
	webkit_web_view_load_uri(WEBKIT_WEB_VIEW(wv), url);
	gtk_widget_show_all(win);
	gtk_main();
	return 0;
}

static void logy_error(const char *title, const char *msg) {
	if (!gtk_init_check(NULL, NULL)) return;
	GtkWidget *dlg = gtk_message_dialog_new(NULL, 0, GTK_MESSAGE_ERROR, GTK_BUTTONS_OK, "%s", msg);
	gtk_window_set_title(GTK_WINDOW(dlg), title);
	gtk_dialog_run(GTK_DIALOG(dlg));
	gtk_widget_destroy(dlg);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"unsafe"

	"github.com/aquaxs1/logy/assets"
)

// Available reports whether a native window can be shown on this build.
const Available = true

// Run opens a native window showing pageURL and blocks until it is closed.
// It must be called from the main OS thread.
func Run(pageURL, title, dataDir string) error {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("keine grafische Oberfläche gefunden (DISPLAY/WAYLAND_DISPLAY fehlt)")
	}
	u, err := url.Parse(pageURL)
	if err != nil {
		return err
	}
	base := fmt.Sprintf("%s://%s/", u.Scheme, u.Host)
	cURL, cBase, cTitle := C.CString(pageURL), C.CString(base), C.CString(title)
	defer C.free(unsafe.Pointer(cURL))
	defer C.free(unsafe.Pointer(cBase))
	defer C.free(unsafe.Pointer(cTitle))
	icon := assets.Icon
	debug := C.int(0)
	if os.Getenv("LOGY_DEBUG") != "" {
		debug = 1
	}
	if C.logy_run(cURL, cBase, cTitle, (*C.uchar)(unsafe.Pointer(&icon[0])), C.int(len(icon)), debug) != 0 {
		return errors.New("GTK konnte nicht initialisiert werden")
	}
	return nil
}

// ShowError displays an error dialog (and prints it to stderr).
func ShowError(title, msg string) {
	fmt.Fprintln(os.Stderr, title+": "+msg)
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return
	}
	t, m := C.CString(title), C.CString(msg)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(m))
	C.logy_error(t, m)
}

// AttachConsole is only needed on Windows.
func AttachConsole() {}
