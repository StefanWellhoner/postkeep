// Package webhook is the HTTP webhook input for Postkeep. It accepts inbound
// requests, verifies signatures when configured, and persists events through
// store interfaces—never through a concrete driver.
package webhook
