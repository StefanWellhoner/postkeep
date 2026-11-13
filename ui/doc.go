// Package ui embeds the built web UI (from ui/web/dist) for serving from
// postkeepd. The React/TypeScript sources live under ui/web; the committed
// build output is what go:embed loads so go install needs no Node.
//
// Handler serves the embedded files with an SPA fallback, precomputed gzip
// when the client accepts it, private long-cache immutable headers for
// hashed Vite assets, Cache-Control: private, no-cache for index.html,
// /theme.js, favicons and the SPA fallback, and X-Content-Type-Options
// plus a Content-Security-Policy on every response.
package ui
