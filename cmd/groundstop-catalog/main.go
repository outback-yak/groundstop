// Command groundstop-catalog writes catalog.json, the model catalog the Mac
// app's Discover screen reads (package catalog).
//
//	go run ./cmd/groundstop-catalog -o catalog.json
//
// It is run from the repository's root, by .github/workflows/catalog.yml to
// publish the catalog and by macos/scripts/build-app.sh to put a copy in the
// app for when it cannot reach GitHub.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/outback-yak/groundstop/internal/catalog"
)

func main() {
	out := flag.String("o", "-", "where to write it (- for standard output)")
	root := flag.String("root", ".", "the repository's root")
	flag.Parse()
	c, err := catalog.Build(*root, time.Now())
	if err != nil {
		fmt.Fprintln(os.Stderr, "groundstop-catalog:", err)
		os.Exit(1)
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "groundstop-catalog:", err)
		os.Exit(1)
	}
	b = append(b, '\n')
	if *out == "-" {
		os.Stdout.Write(b)
		return
	}
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "groundstop-catalog:", err)
		os.Exit(1)
	}
	verified := 0
	for _, m := range c.Models {
		if m.Status == catalog.Verified {
			verified++
		}
	}
	fmt.Fprintf(os.Stderr, "wrote %s: %d models, %d verified\n", *out, len(c.Models), verified)
}
