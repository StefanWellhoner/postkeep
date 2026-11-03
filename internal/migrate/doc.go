// Package migrate is Postkeep's small in-house schema migrator. Drivers embed
// versioned SQL under their own trees and apply them at startup; this package
// tracks applied versions without depending on goose or similar tools.
package migrate
