// Command patronus-pin is the thin development runner for the authoring-time
// pin resolver:
//
//	go run ./cmd/patronus-pin --catalog-root "$catalog_root" "$package" [--deploy]
//
// It is a source-authoring tool with network access, never part of binary
// distribution or CI. The Cobra command `patronus package pin` delegates to
// the same implementation.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/darkquasar/patronus/internal/pinauthoring"
)

const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], pinauthoring.Options{Token: os.Getenv("GITHUB_TOKEN")}, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run parses args onto base (transport, clock and endpoints stay injectable
// for tests) and runs the resolver; it returns the process exit code.
func run(ctx context.Context, args []string, base pinauthoring.Options, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("patronus-pin", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&base.CatalogRoot, "catalog-root", ".", "catalogue checkout holding packages/<name>/patronus.yaml")
	fs.BoolVar(&base.Deploy, "deploy", false, "write the manifest (default: preview the diff and write nothing)")
	fs.StringVar(&base.BuildOut, "build-out", "", "patronus build output tree for first-party kits (default <catalog-root>/registry)")
	fs.StringVar(&base.BaseURL, "base-url", "", "published base URL for first-party kit tarballs (default: the official registry)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: patronus-pin [--catalog-root DIR] [--deploy] [--build-out DIR] [--base-url URL] <package>")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	rest := fs.Args()
	if len(rest) == 0 {
		fs.Usage()
		return exitUsage
	}
	// The documented invocation puts --deploy after the package name, so the
	// remaining arguments are parsed once more as flags.
	if err := fs.Parse(rest[1:]); err != nil || fs.NArg() != 0 {
		fs.Usage()
		return exitUsage
	}
	base.Package = rest[0]
	if err := pinauthoring.Run(ctx, base, stdout); err != nil {
		fmt.Fprintln(stderr, "patronus-pin:", err)
		return exitFailure
	}
	return exitOK
}
