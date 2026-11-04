// Package webhook is the HTTP webhook input for Postkeep. It implements
// [source.Source]: senders POST (or use any method) to /in/{name}, where name
// is a configured [Endpoint]. Each request is stored as an event as it
// arrived (method, path, headers, raw body) through [source.Deliver], and the
// sender gets a 2xx only after the event is committed.
//
// # Signatures
//
// An Endpoint with a Secret requires a Postkeep-Signature header holding the
// lowercase hex HMAC-SHA256 of the raw request body, keyed with the secret.
// A missing or wrong signature is rejected with 401 and nothing is stored.
// Signatures are compared in constant time. An Endpoint without a Secret is
// open: anyone who can reach it can store events.
//
// # Responses
//
//	202 Accepted            event committed (body: {"event_id":N})
//	401 Unauthorized        signature missing or wrong
//	404 Not Found           unknown endpoint name
//	413 Content Too Large   body over the read limit or the store's body cap
//	500 Internal Error      commit failed; the sender should retry
//
// # Stored fields
//
// Event.Source is the Source name ("webhook" by default) and Event.Endpoint is
// the endpoint name. Request headers are flattened (multiple values joined
// with ", "); the request method and path are kept under the reserved keys
// ":method" and ":path", which cannot collide with real header names. If an
// Endpoint sets DedupeHeader, that header's value becomes Event.DedupeKey.
//
// Register the Source with Client.RegisterSource, or mount [Source.Handler]
// on your own server. Mounting it in postkeepd comes with PK-27.
package webhook
