// Command embed shows Postkeep embedded in a Go program: it opens a SQLite
// store, ingests one event carrying a dedupe key, registers one typed worker,
// enqueues a job, runs it, and exits.
//
//	go run ./examples/embed
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

// GreetArgs is the job payload; it is stored as JSON.
type GreetArgs struct {
	Name string `json:"name"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "embed:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	dir, err := os.MkdirTemp("", "postkeep-embed-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	db, err := sqlite.OpenDB(ctx, filepath.Join(dir, "postkeep.db"), sqlite.Options{})
	if err != nil {
		return err
	}
	defer db.Close()

	log := zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).With().Timestamp().Logger()
	client, err := postkeep.New(db, postkeep.Options{Logger: log})
	if err != nil {
		return err
	}

	// DedupeKey is optional: it is stored and indexed with the event (for
	// example a sender's delivery ID), but duplicates are not suppressed yet.
	ev, _, err := client.Ingest(ctx, store.NewEvent{
		Source:      "manual",
		ContentType: "application/json",
		Body:        []byte(`{"hello":"postkeep"}`),
		DedupeKey:   "embed-delivery-1",
	})
	if err != nil {
		return err
	}
	fmt.Printf("event %d stored with dedupe key %q\n", ev.ID, ev.DedupeKey)

	done := make(chan struct{})
	err = postkeep.Register(client, "greet", func(ctx context.Context, a GreetArgs) error {
		fmt.Printf("hello, %s\n", a.Name)
		close(done)
		return nil
	})
	if err != nil {
		return err
	}

	if err := client.Start(ctx); err != nil {
		return err
	}
	job, err := client.Enqueue(ctx, "greet", GreetArgs{Name: "Postkeep"}, postkeep.EnqueueOpts{})
	if err != nil {
		return err
	}

	select {
	case <-done:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := client.Stop(ctx); err != nil {
		return err
	}

	job, err = db.GetJob(ctx, job.ID)
	if err != nil {
		return err
	}
	fmt.Printf("job %d is %s\n", job.ID, job.State)
	return nil
}
