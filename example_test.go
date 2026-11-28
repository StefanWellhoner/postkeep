package postkeep_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

type GreetArgs struct {
	Name string `json:"name"`
}

// Open a SQLite-backed store from the root package. The caller owns the
// handle and closes it; options are optional.
func ExampleNewSQLite() {
	ctx := context.Background()
	dir, _ := os.MkdirTemp("", "postkeep-example-")
	defer os.RemoveAll(dir)

	db, err := postkeep.NewSQLite(ctx, filepath.Join(dir, "postkeep.db"),
		postkeep.WithSQLiteMaxBodyBytes(256<<10), // reject event bodies over 256 KiB
	)
	if err != nil {
		panic(err)
	}
	defer db.Close()

	client, err := postkeep.New(db, postkeep.Options{})
	if err != nil {
		panic(err)
	}
	n, _ := client.Store().CountEvents(ctx, time.Time{})
	fmt.Println("events:", n)
	// Output:
	// events: 0
}

// Embed Postkeep with SQLite, register a typed worker, enqueue a job and run it.
func ExampleClient() {
	ctx := context.Background()
	dir, _ := os.MkdirTemp("", "postkeep-example-")
	defer os.RemoveAll(dir)

	db, err := postkeep.NewSQLite(ctx, filepath.Join(dir, "postkeep.db"))
	if err != nil {
		panic(err)
	}
	defer db.Close()

	client, err := postkeep.New(db, postkeep.Options{}) // zero Logger = silent
	if err != nil {
		panic(err)
	}
	done := make(chan struct{})
	_ = postkeep.Register(client, "greet", func(ctx context.Context, a GreetArgs) error {
		fmt.Println("hello,", a.Name)
		close(done)
		return nil
	})

	if err := client.Start(ctx); err != nil {
		panic(err)
	}
	job, _ := client.Enqueue(ctx, "greet", GreetArgs{Name: "Postkeep"}, postkeep.EnqueueOpts{})
	<-done
	_ = client.Stop(ctx)

	job, _ = db.GetJob(ctx, job.ID)
	fmt.Println(job.State)
	// Output:
	// hello, Postkeep
	// completed
}

// Route ingested webhook events to a job kind, then replay one.
func ExampleClient_Ingest() {
	ctx := context.Background()
	dir, _ := os.MkdirTemp("", "postkeep-example-")
	defer os.RemoveAll(dir)
	db, _ := postkeep.NewSQLite(ctx, filepath.Join(dir, "postkeep.db"))
	defer db.Close()

	client, _ := postkeep.New(db, postkeep.Options{})
	_ = client.AddRule(postkeep.Rule{
		Name:     "github pushes",
		Source:   "webhook",
		Endpoint: "github",
		Headers:  map[string]string{"X-GitHub-Event": "push"},
		Kind:     "deploy",
		Queue:    "deploys",
	})

	ev, jobs, _ := client.Ingest(ctx, store.NewEvent{
		Source:      "webhook",
		Endpoint:    "github",
		ContentType: "application/json",
		Headers:     map[string]string{"x-github-event": "push"},
		Body:        []byte(`{"ref":"refs/heads/main"}`),
	})
	fmt.Println(len(jobs), jobs[0].Kind, jobs[0].Queue, string(jobs[0].Args) == fmt.Sprintf(`{"event_id":%d}`, ev.ID))

	again, _ := client.Replay(ctx, ev.ID)
	fmt.Println(len(again), again[0].ID != jobs[0].ID)
	// Output:
	// 1 deploy deploys true
	// 1 true
}

// Assemble the chronological timeline of one ingested event.
func ExampleClient_Timeline() {
	ctx := context.Background()
	dir, _ := os.MkdirTemp("", "postkeep-example-")
	defer os.RemoveAll(dir)
	db, _ := postkeep.NewSQLite(ctx, filepath.Join(dir, "postkeep.db"))
	defer db.Close()

	client, _ := postkeep.New(db, postkeep.Options{})
	_ = client.AddRule(postkeep.Rule{
		Name:     "github pushes",
		Source:   "webhook",
		Endpoint: "github",
		Kind:     "deploy",
	})

	ev, _, _ := client.Ingest(ctx, store.NewEvent{
		Source:   "webhook",
		Endpoint: "github",
		Body:     []byte(`{"ref":"refs/heads/main"}`),
	})
	tl, _ := client.Timeline(ctx, ev.ID, postkeep.TimelineOpts{})
	for _, e := range tl.Entries {
		fmt.Println(e.Kind)
	}
	// Output:
	// arrival
	// match
	// job
}
