// Command anon is the ANON public-source digital identity intelligence CLI.
package main

import (
	"io"
	"log"
	"os"

	"github.com/lunalully/anon-/internal/cli"
)

// version can be overridden at build time with:
//
//	go build -ldflags "-X main.version=1.0.3" ./cmd/anon
var version = cli.Version

func main() {
	// Go's net/http transport writes rare protocol diagnostics (for example
	// "Unclassified response received on idle HTTP channel starting with ...")
	// to the standard logger. Those raw server payloads would corrupt ANON's
	// live terminal UI, so the standard logger is silenced; ANON reports real
	// HTTP/source problems explicitly through its own UI and ModuleRun audit.
	log.SetFlags(0)
	log.SetOutput(io.Discard)

	app := cli.New(version)
	os.Exit(app.Execute(os.Args[1:]))
}
