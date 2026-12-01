// Package assets embeds static files shared by the app (icon).
package assets

import _ "embed"

// Icon is the 256×256 PNG application icon.
//
//go:embed logy.png
var Icon []byte
