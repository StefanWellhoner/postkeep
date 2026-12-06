// Package webhook is the HTTP webhook input for Postkeep. It implements
// [source.Source]: senders POST to /in/{name}, where name is a configured
// [Endpoint]. Other methods are rejected with 405. Each request is stored as
// an event as it arrived (method, path, headers, raw body) through
// [source.Deliver], and the sender gets a 2xx only after the event is
// committed.
//
// # Signatures
//
// An Endpoint with a Secret requires a Postkeep-Signature header of the
// form t=<unix seconds>,v1=<hex>. t is digits only (no leading '+' or
// '-'). v1 is the lowercase hex HMAC-SHA256 of t + "." + the raw
// request body, keyed with the secret. Multiple v1 values are allowed
// (secret rotation, capped at 8); unknown keys are ignored. A missing
// or malformed header, or a timestamp outside Config.SignatureTolerance
// of now (default 5 minutes, compared in whole seconds), is rejected
// with 401 before the body is read. A well-formed but wrong signature
// is rejected with 401 after the body is read, and nothing is stored.
// The 401 body is always "invalid signature"; the reason (malformed,
// out of window, or MAC mismatch) is logged at debug on Config.Logger
// and never includes the secret, the MAC or the body. Signatures are
// compared in constant time with hmac.Equal. An Endpoint without a
// Secret is open: anyone who can reach it can store events.
//
// # Limits
//
// The body is wrapped in http.MaxBytesReader before it is read; a body over
// the limit returns 413. Concurrent /in/ requests are capped by a small
// semaphore (no per-IP state); extras get 503 with Retry-After. The body
// read is also bounded by a per-request deadline set with
// http.ResponseController.SetReadDeadline. [HTTPServer] (and postkeepd's
// listener) set ReadTimeout, WriteTimeout, IdleTimeout, and MaxHeaderBytes.
//
// # Responses
//
//	202 Accepted            event committed (body: {"event_id":N})
//	401 Unauthorized        signature missing or wrong
//	404 Not Found           unknown endpoint name
//	405 Method Not Allowed  not POST
//	413 Content Too Large   body over the read limit, or the store's body or header cap
//	500 Internal Error      commit failed; the sender should retry
//	503 Service Unavailable ingest semaphore full (Retry-After)
//
// # Stored fields
//
// Event.Source is the Source name ("webhook" by default) and Event.Endpoint is
// the endpoint name. Request headers are flattened (multiple values joined
// with ", "); the request method and path are kept under the reserved keys
// ":method" and ":path", which cannot collide with real header names. If an
// Endpoint sets DedupeHeader, that header's value becomes Event.DedupeKey,
// and a redelivery with the same value gets the same 202 and the original
// event_id without storing a new event or enqueuing jobs (ADR-0007).
//
// Register the Source with Client.RegisterSource, or mount [Source.Handler]
// on your own server. Mounting it in postkeepd comes with PK-27.
package webhook
