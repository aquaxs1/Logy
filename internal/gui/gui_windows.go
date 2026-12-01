//go:build windows

// Package gui opens Logy's native application window.
package gui

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
)

// Available reports whether a native window can be shown on this build.
const Available = true

// Run opens a native window showing url and blocks until it is closed.
func Run(url, title, dataDir string) error {
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     os.Getenv("LOGY_DEBUG") != "",
		AutoFocus: true,
		DataPath:  filepath.Join(dataDir, "webview"),
		WindowOptions: webview2.WindowOptions{
			Title:  title,
			Width:  1400,
			Height: 860,
			IconId: 1, // icon resource from winres/winres.json
			Center: true,
		},
	})
	if w == nil {
		return errors.New("WebView2 konnte nicht gestartet werden. Bitte die \"Microsoft Edge WebView2 Runtime\" installieren: https://go.microsoft.com/fwlink/p/?LinkId=2124703")
	}
	defer w.Destroy()
	w.Navigate(url)
	w.Run()
	return nil
}

// ShowError displays an error dialog.
func ShowError(title, msg string) {
	user32 := syscall.NewLazyDLL("user32.dll")
	box := user32.NewProc("MessageBoxW")
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(msg)
	const mbIconError = 0x10
	_, _, _ = box.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), mbIconError)
}

// AttachConsole connects stdout/stderr to the console of the parent process
// (e.g. cmd.exe), so command line output is visible although logy.exe is a
// GUI application. It does nothing when output is already redirected.
func AttachConsole() {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	attach := kernel32.NewProc("AttachConsole")
	const attachParentProcess = ^uintptr(0) // (DWORD)-1
	if r, _, _ := attach.Call(attachParentProcess); r == 0 {
		return
	}
	if fi, err := os.Stdout.Stat(); err != nil || fi == nil {
		if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			os.Stdout = f
		}
	}
	if fi, err := os.Stderr.Stat(); err != nil || fi == nil {
		if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			os.Stderr = f
		}
	}
}
