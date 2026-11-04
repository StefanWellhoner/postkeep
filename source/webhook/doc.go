// Package webhook is the HTTP webhook input for Postkeep. It accepts inbound
// requests, verifies signatures when configured, and persists events through
// store interfaces—never through a concrete driver.
//
// This package is a stub. The HTTP handler will implement source.Source
// (PK-26) and follow its ack-after-commit contract: respond 2xx only after the
// event is committed. Like any other input it is then added with
// Client.RegisterSource, which needs no core changes; mounting it in postkeepd
// comes with PK-27.
package webhook
