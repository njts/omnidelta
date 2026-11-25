// Package assets embeds the brand files and the design tokens. The UI may
// use only the custom properties defined in tokens.css.
package assets

import "embed"

// FS holds the design tokens.
//
//go:embed tokens.css
var FS embed.FS
