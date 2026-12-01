// Command gendocs writes docs-site/integration.html from the API specifications, the examples and
// the guides (internal/docsgen). With -check it only compares and fails when the committed file
// is out of date (CI).
//
//	go run ./tools/gendocs           # write
//	go run ./tools/gendocs -check    # compare
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"media-service/internal/docsgen"
)

func main() {
	root := flag.String("root", ".", "repository root")
	check := flag.Bool("check", false, "fail if the committed page differs from a fresh build")
	flag.Parse()
	page, err := docsgen.Build(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gendocs:", err)
		os.Exit(1)
	}
	out := filepath.Join(*root, docsgen.OutputFile)
	if *check {
		cur, err := os.ReadFile(out) // #nosec G304 -- repository file
		if err != nil || !bytes.Equal(cur, page) {
			fmt.Fprintf(os.Stderr, "gendocs: %s is out of date — run `make docs-html` and commit it\n", docsgen.OutputFile)
			os.Exit(1)
		}
		fmt.Println("gendocs:", docsgen.OutputFile, "is up to date")
		return
	}
	if err := os.WriteFile(out, page, 0o644); err != nil { // #nosec G306 -- a public document
		fmt.Fprintln(os.Stderr, "gendocs:", err)
		os.Exit(1)
	}
	fmt.Printf("gendocs: wrote %s (%d bytes)\n", docsgen.OutputFile, len(page))
}
