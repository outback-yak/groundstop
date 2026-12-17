// Command groundstop is the one binary of Groundstop: the command line, the
// daemon and the per-sandbox supervisor.
package main

import (
	"os"

	"github.com/outback-yak/groundstop/internal/cli"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

// configure is nil in the real binary. The tests set it, so that no test
// installs a login service or opens a browser.
var configure func(*cli.App)

func run(args []string) int {
	app := &cli.App{
		Stdin:       os.Stdin,
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
		Interactive: isTerminal(os.Stdin) && isTerminal(os.Stderr),
	}
	if configure != nil {
		configure(app)
	}
	return app.Run(args)
}

// isTerminal reports whether f looks like a terminal: a character device.
// It is a guess made without platform-specific calls. A wrong guess is
// harmless: a question that gets no "yes" is answered "no".
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
