package web

import "embed"

// FS embeds the HTML templates and static assets served by the HTTP server.
//
//go:embed templates static
var FS embed.FS
