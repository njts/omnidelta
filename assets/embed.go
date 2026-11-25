// Package assets embeds the brand files the board serves: the design tokens,
// the mark, the favicons and the fonts. The UI may use only the custom
// properties defined in tokens.css.
package assets

import "embed"

// FS holds the files served under /assets/.
//
//go:embed tokens.css mark-*.svg favicon-*.svg slack-avatar-*.png fonts/*.woff2 fonts/LICENSE.txt
var FS embed.FS
