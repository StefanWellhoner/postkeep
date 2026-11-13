---
status: accepted
date: 2026-11-13
decision-makers: Stefan
---

# Webhook HMAC signature scheme

## Context and Problem Statement

An endpoint that has a secret already required a `Postkeep-Signature` header holding the hex HMAC-SHA256 of the raw body. That scheme has no replay window: a captured request stays valid for as long as the secret does.

How should Postkeep sign and verify inbound webhooks so a captured request cannot be replayed for the lifetime of the secret?

The project is pre-1.0, so a clean break is acceptable. Duplicate-event detection (PK-53) is a separate concern and was left out of this change.

## Decision Drivers

* A captured request must not remain valid for as long as the secret does.
* The project is pre-1.0, so existing senders need not be kept working alongside a new format.
* Operators should be able to widen or tighten the skew window without a code change.
* Debug logs should distinguish a malformed header from clock skew or a wrong secret, and must never include the secret, the MAC, or the body.
* A sender should be able to present more than one signature during secret rotation, even though the server still verifies a single configured secret.

## Considered Options

* Keep the body-only hex HMAC-SHA256 of the raw body
* Switch to `t=<unix seconds>,v1=<hex>` and drop legacy verification
* Accept both the new format and body-only signatures

## Decision Outcome

Chosen option: "Switch to `t=<unix seconds>,v1=<hex>` and drop legacy verification", because the existing body-only scheme has no replay window, the project is pre-1.0 so a clean break is acceptable, and a timestamp bound into the MAC limits replay to the skew window.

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

Stefan accepted this decision in Postkeep HQ on 2026-11-11. It is implemented in PK-78.

### Consequences

* Good, because senders must include a current timestamp in both the header and the signed string. A captured request can only be replayed inside the skew window; changing `t` without recomputing `v1` fails verification.
* Good, because operators can widen or tighten the window without a code change, and can tell a malformed header from clock skew or a wrong secret in debug logs.
* Bad, because existing senders are not preserved alongside the new format and must switch to the new header.
* Neutral, because deduplication of in-window retries remains PK-53.

### Confirmation

PK-78 implements this decision. The webhook package tests cover the parser rules, the inclusive second-resolution window, and the 401 reject paths described above.

## Pros and Cons of the Options

### Keep the body-only hex HMAC-SHA256 of the raw body

The scheme already in use: `Postkeep-Signature` holds the hex HMAC-SHA256 of the raw body.

* Good, because existing senders would keep working without a format change.
* Bad, because there is no replay window: a captured request stays valid for as long as the secret does.

### Switch to `t=<unix seconds>,v1=<hex>` and drop legacy verification

The chosen scheme, specified under Decision Outcome.

* Good, because a captured request can only be replayed inside the skew window; changing `t` without recomputing `v1` fails verification.
* Good, because the project is pre-1.0, so a clean break is acceptable and the implementation does not have to carry a second verifier.
* Good, because operators can configure the window, and debug logs can distinguish a malformed header from clock skew or a wrong secret without leaking the secret, the MAC, or the body.
* Good, because a sender can present more than one `v1` during rotation.
* Bad, because existing senders are not preserved alongside the new format.

### Accept both the new format and body-only signatures

A compatibility mode that would still verify body-only signatures.

* Good, because existing senders could keep working during a transition.
* Bad, because body-only signatures have no replay window, so a captured request would remain valid for as long as the secret does.
* Bad, because the project is pre-1.0 and a clean break is acceptable, so a legacy verification mode is unnecessary.

## More Information

Duplicate-event detection for in-window retries is tracked as PK-53 and was left out of this change. Rotating the configured secret, as opposed to a sender presenting more than one `v1`, is a later change.

This ADR follows [MADR](https://github.com/adr/madr). Future ADRs should start from [adr-template.md](adr-template.md).
