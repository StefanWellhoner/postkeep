---
trigger: glob
globs: "client.go, routing.go, sources.go, worker.go, attempt.go, timeline.go, metrics.go, sqlite.go, postgres.go, doc.go, **/cmd/**/*.go, **/internal/**/*.go, **/examples/**/*.go"
description: Root SDK and postkeepd daemon conventions
---

Read `.cursor/rules/backend/sdk-daemon.mdc` and follow its rules when working on root SDK files, `cmd/`, `internal/`, or `examples/`.
