# ADR 0001: Webhook HMAC signature scheme

Date: 2026-11-13

## Status

Accepted (Stefan, Postkeep HQ, 2026-11-11; implemented in PK-78).

## Context

An endpoint with a secret already required a `Postkeep-Signature` header holding the hex HMAC-SHA256 of the raw body. That scheme has no replay window: a captured request stays valid for as long as the secret does. Duplicate-event detection (PK-53) is a separate concern and was left out of this change.

The project is pre-1.0, so a clean break is acceptable. Existing senders are not preserved alongside the new format.

## Decision

The signature header is:

```
Postkeep-Signature: t=<unix seconds>,v1=<hex>
```

`v1` is the lowercase hex HMAC-SHA256 of the string `t + "." + raw body`, keyed with the endpoint secret. The signed prefix is the raw trimmed `t` string from the header, not a canonicalized integer.

- `t` is a base-10 int64 of digits only: no leading `+` or `-`, no float, and overflow is rejected.
- A token without `=` is malformed.
- More than one `v1` is allowed, so a sender can present signatures from more than one secret during rotation. The server accepts the request if any `v1` matches the configured secret, compared with `hmac.Equal`. Invalid `v1` hex is skipped; the header is invalid only when no valid `v1` remains. Uppercase hex is accepted. More than eight `v1` values (valid or not) makes the header malformed.
- The parser is otherwise lenient: unknown keys are ignored so later versions can add fields. Multiple `t` values, a missing or unparsable `t`, or no valid `v1` make the header invalid.
- A request is rejected when `|now.Unix() - t|` is greater than the configured tolerance in whole seconds (`abs(now.Unix() - t) <= int64(tolerance / time.Second)`). Comparing at second resolution keeps the inclusive 5-minute edge stable when `now` has a fractional second. The default is 5 minutes (`webhook.DefaultSignatureTolerance`). The clock is injectable (`Config.Now`) so tests can control it, and the tolerance is configurable (`Config.SignatureTolerance` / `webhook.signature_tolerance`). A zero or negative library tolerance uses the 5-minute default; postkeepd rejects a negative `webhook.signature_tolerance`.
- A single configured secret is verified. Presenting more than one `v1` supports rotation on the sender side; rotating the configured secret is a later change.
- A missing or malformed header, or one outside the window, is rejected with 401 before the body is read. A well-formed but wrong signature is rejected with 401 after the body is read, and nothing is stored. The 401 body is always `invalid signature`. The rejection reason (`malformed`, `out of window`, or `MAC mismatch`) is logged at debug on `Config.Logger` and never includes the secret, the MAC, or the body.
- Body-only signatures are not accepted. There is no legacy verification mode.

## Consequences

Senders must include a current timestamp in both the header and the signed string. A captured request can only be replayed inside the skew window; changing `t` without recomputing `v1` fails verification. Operators can widen or tighten the window without a code change, and can tell a malformed header from clock skew or a wrong secret in debug logs. Deduplication of in-window retries remains PK-53.
