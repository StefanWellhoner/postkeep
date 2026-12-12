// Package postkeep is the embeddable library core for the Postkeep event inbox
// and job runner.
//
// A Client wraps any store.Store driver; NewSQLite opens the SQLite one. It lets
// you register typed workers, add routing rules that turn ingested events
// into jobs, enqueue jobs directly, replay stored events (one at a time, or
// in bulk by filter with ReplayMatching, which has a dry run and a cap), load
// an event's timeline (arrival, matching rules, jobs, and every attempt), and run an
// in-process claim loop plus the 7-day retention purge:
//
//	db, _ := postkeep.NewSQLite(ctx, "postkeep.db")
//	defer db.Close()
//	c, _ := postkeep.New(db, postkeep.Options{Logger: zerolog.New(os.Stderr)})
//	_ = postkeep.Register(c, "email.send", func(ctx context.Context, a EmailArgs) error { ... })
//	_ = c.Start(ctx)
//	_, _ = c.Enqueue(ctx, "email.send", EmailArgs{To: "a@example.com"}, postkeep.EnqueueOpts{})
//	defer c.Stop(ctx)
//
// The library never starts an HTTP server or a metrics exporter: pass a
// zerolog.Logger and an OTel MeterProvider in Options and wire exporters in
// your own process. postkeepd does that for you (JSON logs, GET /metrics,
// GET /healthz, GET /readyz). The standalone postkeepd server is built on
// this API.
package postkeep
