// Command postkeepd is the standalone Postkeep server (ingest, retention,
// replay, UI, and the minimal HTTP forwarding worker).
package main

import (
	"fmt"
	"os"
)

func main() {
	os.Exit(run())
}

func run() int {
	fmt.Fprintln(os.Stderr, "postkeepd: scaffold only — not yet implemented")
	return 0
}
