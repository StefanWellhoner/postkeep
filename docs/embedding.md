# Embedding Postkeep in a Go app

The root `postkeep` package is the embeddable API: build a `Client` over a store driver (SQLite today), register typed workers, add routing rules, and `Start` it. Logging uses [zerolog](https://github.com/rs/zerolog) and metrics use an OTel `MeterProvider` you pass in; the library never starts an HTTP server or exporter. See [`examples/embed`](../examples/embed) (`go run ./examples/embed`) and the package godoc examples.

`postkeep.NewSQLite(ctx, path, opts...)` opens (creating if needed) the SQLite database, applies pending migrations and returns an opaque `*postkeep.SQLite` that you pass to `postkeep.New`. You close it yourself, after `Stop`. The path must be a file path: in-memory databases are rejected, and so is a path containing `?`. Options: `WithSQLiteMaxBodyBytes`, `WithSQLiteMaxHeaderBytes`, `WithSQLiteBusyTimeout` and `WithSQLiteReadConns`; omitted ones keep the driver defaults (1 MiB body cap, 64 KiB header cap, 5 s busy timeout, 4 read connections). `(*SQLite).IncrementalVacuum` returns freed pages to the disk after a retention purge; the Client's retention loop already calls it, capped at 1000 pages. The SQLite driver also purges expired events in batches of 500 so a large cleanup does not hold the writer lock for one huge DELETE. See [ADR-0005](adr/0005-expose-a-top-level-sqlite-store-constructor.md). Importing `store/sqlite` and calling `sqlite.OpenDB` still works, and `postkeepd` keeps using it for its `Ready` hook.

To store everything in Postgres instead, and to enqueue jobs inside your own transactions, use `postkeep.NewPostgres` and `Client.EnqueueTx`. See [Using Postgres from the library](postgres.md).

```go
db, err := postkeep.NewSQLite(ctx, "postkeep.db") // creates the file, applies migrations
if err != nil {
	return err
}
defer db.Close() // you own the handle; Client.Stop does not close it

client, err := postkeep.New(db, postkeep.Options{Logger: log})
```

`Client.Timeline` (and `LoadTimeline`) assembles the history of one retained event: what arrived (time, headers and body), which current rules match it, the jobs it created (including jobs from `Replay`), and every attempt with status, error and output, in chronological order. Attempt output is already capped at 64 KiB when stored; the timeline also bounds how many jobs and attempts it keeps, and how much output it holds in memory.

Events (`store.Event` / `store.NewEvent`, passed to `Client.Ingest`) carry an optional `DedupeKey`, such as a sender's delivery ID. A non-empty key is unique per source and endpoint among live events: a redelivery with the same key stores nothing and enqueues no jobs, and `Ingest` returns the original event (original body and headers) with `DuplicateCount` incremented and no jobs. An empty key is never deduplicated. Once retention purges the original, the same key creates a fresh event. Callers that use `tx.InsertEvent` directly (including inside `EnqueueTx` / `BindTx`) must check `DuplicateCount` themselves; only `Client.Ingest` skips job creation for a redelivery. See [ADR-0007](adr/0007-duplicate-suppression.md).

Inputs implement `source.Source` (package [`source`](../source)). The rule is ack after commit: a Source calls `Client.Ingest` (or the `source.Deliver` helper) and acks its sender only when that returns nil. If the commit fails it does not ack, so the sender retries. Sink (outbound delivery) comes later with outbound targets.

To run an input inside the library, register it before `Start` with `Client.RegisterSource(src)`. `Start` runs each registered Source with the Client as its `source.Ingester`, so every input goes through the same `Ingest` and routing rules; `Stop` cancels and waits for them. A new input needs no core changes, only a `source.Source` implementation.

The built-in HTTP input is [`source/webhook`](../source/webhook). Configure named endpoints and senders POST to `/in/{name}` (other methods return 405); each request is stored as it arrived (method, path, headers, raw body) and answered `202` only after the commit. An endpoint with a `Secret` requires a `Postkeep-Signature` header of the form `t=<unix seconds>,v1=<hex>`, where `v1` is the lowercase hex HMAC-SHA256 of `t + "." + raw body`, keyed with the secret. Multiple `v1` values are allowed (secret rotation); unknown keys are ignored. The request is rejected if `|now - t|` is greater than 5 minutes (`Config.SignatureTolerance` / `webhook.signature_tolerance`, default 5m). Without a secret the endpoint is open. `DedupeHeader` names the request header that supplies the event's dedupe key; a redelivery with the same value is answered with the same `202` and the original `event_id`.

```go
src, err := webhook.New(webhook.Config{
	Addr:      ":8080",
	Endpoints: []webhook.Endpoint{{Name: "orders", Secret: secret, DedupeHeader: "Delivery-Id"}},
})
// handle err
err = client.RegisterSource(src)
```

## Dead letter queue

A job lands in the dead letter queue when it will not run again on its own: it ran out of attempts, its handler returned a `postkeep.Permanent` error, or its lease expired on the last attempt. Dead letter jobs keep their stored state `failed`, their attempt history and their event link, on SQLite and Postgres alike. `ListDeadLetters` and `ListJobs` with `State: store.JobStateFailed` return the same set.

`Client.ListDeadLetters(ctx, store.DeadLetterOpts{Queue, Kind, Before, Limit})` lists them newest first with the same keyset cursor as `ListJobs`. Each item includes `LastError` and a derived `Reason` (`exhausted`, `permanent`, or `lease_expired`) computed from fields already on the job; there is no extra column. A Permanent error on the last remaining attempt is reported as `exhausted`, because Permanent is not stored, only the inner error text.

`Client.RequeueDeadLetters(ctx, ids)` moves a selection (1 to `store.MaxRequeueDeadLetters` ids) back to pending in one transaction, claimable at once and with a fresh attempt budget, as `Client.Retry` gives one job. Ids that are not in the dead letter queue (including ones a previous call already requeued) or are unknown come back in `Skipped` with reason `no_longer_failed` or `not_found`, so a repeated call changes nothing. Any other error rolls the whole selection back. An empty or oversized selection returns `store.ErrInvalidRequeue`.

```go
dead, err := client.ListDeadLetters(ctx, store.DeadLetterOpts{Queue: "mail", Limit: 50})
// handle err; pick ids; dead[i].Reason, dead[i].LastError
res, err := client.RequeueDeadLetters(ctx, ids)
// res.Requeued, res.Skipped (id + reason)
```

Code that drives a `store.Store` without a Client can call `store.ListDeadLetters` and `store.RequeueDeadLetters` directly; they work on any driver, including inside `WithTx`.
