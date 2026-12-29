// Package resources embeds runtime brand assets for the desktop shell.
package resources

import _ "embed"

// LogoMarkPNG is the Guta logo mark trimmed to its rounded-square tile
// (256x256, transparent corners), derived from icon.png.
//
//go:embed logo-mark.png
var LogoMarkPNG []byte
