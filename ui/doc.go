// Package ui embeds the built web UI (from ui/web/dist) for serving from
// postkeepd. The React/TypeScript sources live under ui/web; the committed
// build output is what go:embed loads so go install needs no Node.
//
// Handler serves the embedded files with an SPA fallback, gzip when the
// client accepts it, long-cache immutable headers for hashed Vite assets,
// and Cache-Control: no-cache for index.html.
package ui
