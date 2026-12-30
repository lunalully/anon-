// Command anon is the ANON public-source digital identity intelligence CLI.
package main

import (
	"os"

	"github.com/lunalully/anon-/internal/cli"
)

// version can be overridden at build time with:
//
//	go build -ldflags "-X main.version=1.0.1" ./cmd/anon
var version = cli.Version

func main() {
	app := cli.New(version)
	os.Exit(app.Execute(os.Args[1:]))
}
