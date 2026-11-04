// Package webhook is the HTTP webhook input for Postkeep. It accepts inbound
// requests, verifies signatures when configured, and persists events through
// store interfaces—never through a concrete driver.
//
// It will implement source.Source (PK-25) and follow its ack-after-commit
// contract: respond 2xx only after the event is committed.
package webhook
