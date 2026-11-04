// Command postkeepd is the standalone Postkeep server (ingest, retention,
// replay, UI, and the minimal HTTP forwarding worker).
//
// postkeepd is meant to be built only on the public postkeep.Client API, the
// same surface embedders use; it is still a scaffold.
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
