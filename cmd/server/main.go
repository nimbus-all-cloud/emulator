// Command server is the Nimbus entrypoint: a thin signal-handling wrapper
// around internal/app (the programmatic composition root).
package main

import (
	"os"

	"github.com/nimbus-all-cloud/emulator/pkg/app"
)

func main() {
	os.Exit(app.RunMain())
}
