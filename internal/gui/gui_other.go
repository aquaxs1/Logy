//go:build !windows && !(linux && cgo)

// Package gui opens Logy's native application window.
package gui

import (
	"errors"
	"fmt"
	"os"
)

// Available reports whether a native window can be shown on this build.
const Available = false

// Run is not supported on this build; the caller falls back to the browser.
func Run(url, title, dataDir string) error {
	return errors.New("dieser Build enthält kein App-Fenster")
}

// ShowError prints the error to stderr.
func ShowError(title, msg string) { fmt.Fprintln(os.Stderr, title+": "+msg) }

// AttachConsole is only needed on Windows.
func AttachConsole() {}
