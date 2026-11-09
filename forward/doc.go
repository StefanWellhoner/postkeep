// Package forward is Postkeep's built-in HTTP forwarding worker (PK-34).
//
// A Target is an operator-configured destination: an absolute http(s) URL,
// a method, and a fixed set of headers. Targets are never derived from event
// data. A Forwarder sends an event's original body bytes to its Target and
// classifies the outcome for the job engine:
//
//   - 2xx: success.
//   - 3xx: redirects are never followed; the attempt fails (retryable).
//   - any other status, timeout or network error: retryable failure.
//   - a destination that resolves to a private, loopback, link-local or
//     otherwise non-public address: permanent failure, unless the Target
//     sets AllowPrivateNetworks. The check runs on the resolved IP at dial
//     time, so DNS rebinding cannot bypass it.
//
// Only the configured headers are sent; inbound headers (Authorization,
// Cookie, Proxy-Authorization, hop-by-hop headers, ...) never reach the
// target. Responses are read up to Target.MaxResponseBytes.
//
// Handler records each attempt's HTTP status and raw output through
// postkeep.RecordAttempt so the engine can persist them in its finalization
// transaction (at most store.MaxAttemptOutputBytes, 64 KiB). A ResultFunc
// passed to Handler or Register is an optional extra observer; it must not
// insert attempts or call CompleteJob/FailJob. Missing HTTP metadata is
// stored as a NULL status, not 0. The truncation flag is set if capture or
// persistence removed bytes; truncation does not prove the response was
// otherwise complete.
package forward
