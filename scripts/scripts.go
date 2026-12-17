// Package scripts carries the shell scripts the groundstop binary runs
// itself, so that an installed binary needs no checkout of Groundstop.
package scripts

import _ "embed"

// Runtime is runtime.sh, which installs Gondolin's engine, the libkrun
// runner and the guest's kernel into the data directory. "make runtime" runs
// the same file.
//
//go:embed runtime.sh
var Runtime string
