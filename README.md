# Postkeep

Postkeep is a self-hostable event inbox and job runner for Go. It takes in events from webhooks, keeps every one in a retained log, turns them into jobs with routing rules, and lets you replay any event later, so you can see what arrived, which jobs it produced, and how each attempt went. It is MIT licensed, runs as one static binary with SQLite and a built-in web UI, and works as an embeddable Go library too.

## How it works

1. **Receive a webhook.** A sender POSTs to `/in/{name}`. Postkeep answers `202` only after the event is committed.
2. **Store it in the inbox.** The raw request (headers and body) is kept in a retained log you can browse and replay in the UI.
3. **The job runner processes and retries.** Routing rules turn the event into jobs; workers run them, and failed attempts are retried with every attempt recorded.

```mermaid
flowchart LR
    S[Sender] -->|POST /in/name| I[(Inbox)]
    I -->|routing rules| J[Jobs]
    J --> W[Workers / HTTP targets]
    W -->|failed attempt| J
    I -.->|replay| J
```

## Quickstart

Takes a few minutes on a clean machine with Go 1.27+, `curl` and `python3`. Run each step in the checkout root.

**1. Build the binary** (the web UI is prebuilt and embedded, so no Node or C compiler is needed):

```sh
git clone https://gitea.wellhoner.com/stefan.wellhoner/postkeep.git && cd postkeep
go build -o bin/postkeepd ./cmd/postkeepd
```

**2. Write a minimal config** (one open webhook endpoint that forwards each event to a local receiver, with up to 5 attempts):

```sh
cat > postkeepd.yaml <<'YAML'
listen: ":8080"
db: "postkeep.db"
auth:
  username: admin
  password: "quickstart-pass"   # replace before exposing postkeepd
webhook:
  endpoints:
    - name: demo                # open endpoint: fine on localhost, add a secret before exposing it
routing:
  rules:
    - name: demo-to-receiver
      source: webhook
      endpoint: demo
      kind: forward.receiver
      max_attempts: 5
targets:
  - name: receiver
    url: "http://127.0.0.1:9000/"
    allow_private_networks: true
YAML
```

**3. Start a throwaway receiver and postkeepd** (the receiver stands in for your real service):

```sh
cat > receiver.py <<'PY'
from http.server import BaseHTTPRequestHandler, HTTPServer
class H(BaseHTTPRequestHandler):
    def do_POST(self):
        self.rfile.read(int(self.headers.get("Content-Length", 0)))
        self.send_response(200); self.end_headers(); self.wfile.write(b"ok")
HTTPServer(("127.0.0.1", 9000), H).serve_forever()
PY
python3 receiver.py &
./bin/postkeepd -config postkeepd.yaml &
sleep 1
```

**4. Send a test webhook:**

```sh
curl -i -H 'Content-Type: application/json' -d '{"hello":"world"}' localhost:8080/in/demo   # 202 {"event_id":1}
```

**5. See it in the UI.** Open <http://localhost:8080> and sign in as `admin` / `quickstart-pass`. The event is under Events; open it to see the timeline with its forwarded job and attempt. From a terminal: `curl -s -u admin:quickstart-pass localhost:8080/api/jobs`.

Stop the demo with `kill %1 %2`. To run it as a container instead, see [Container image](docs/container.md).

## Use it as a library

To embed Postkeep in your own Go program instead, open the store from the root package and pass it to `postkeep.New` (see [Embedding in a Go app](docs/embedding.md) and [`examples/embed`](examples/embed)):

```go
db, err := postkeep.NewSQLite(ctx, "postkeep.db") // creates the file, applies migrations
if err != nil {
	return err
}
defer db.Close() // you own the handle; Client.Stop does not close it

client, err := postkeep.New(db, postkeep.Options{Logger: log})
```

## Documentation

- [Configuration and API reference](docs/configuration.md): config file, environment overrides, webhook signatures, authentication, health and metrics, HTTP API. Start from [`postkeepd.example.yaml`](postkeepd.example.yaml).
- [Container image](docs/container.md): build and run the Docker image.
- [Deploy on k3s with Flux](docs/deploy-k3s.md): Kustomize base, secrets, Flux image automation.
- [Embedding in a Go app](docs/embedding.md): the `postkeep` library, sources and the webhook input. See also [`examples/embed`](examples/embed).
- [Using Postgres from the library](docs/postgres.md): `NewPostgres`, transactional enqueue, poolers, clocks, the DBA schema recipe and a Pi profile.
- [What Postkeep supports](docs/support.md): supported Postgres majors, poolers and platforms, and how CI tests them.
- [Development, build and CI](docs/development.md): build targets, releases, CI and publishing.
- [Architecture decisions](docs/adr): ADRs.
- [Contributing](CONTRIBUTING.md): DCO sign-off and the clean-room rule.

## Clean-room note

Postkeep is inspired by the ideas behind job queues such as [River](https://riverqueue.com), but it is an independent, clean-room implementation: not a fork, and not API-compatible with River or River Pro. See [CONTRIBUTING.md](CONTRIBUTING.md) for the rule contributors follow.

## Licence

[MIT](LICENSE) © 2026 Stefan Wellhoner
