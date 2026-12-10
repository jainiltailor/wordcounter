// wordcounter — parallel file word counting CLI
//
// Usage:
//
//	wordcounter [flags] <path|glob> [<path|glob> ...]
//
// Examples:
//
//	wordcounter *.go
//	wordcounter -r -include="*.go" .
//	wordcounter -w 8 -format=json -sort=words -desc -r ./src
//	wordcounter -bytes file1.txt file2.txt
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/jainiltailor/wordcounter/internal/counter"
	"github.com/jainiltailor/wordcounter/internal/reporter"
	"github.com/jainiltailor/wordcounter/internal/walker"
)

// version is a variable so the Makefile can set it with -ldflags.
var version = "1.1.0"

// Exit codes, documented in the README.
const (
	exitOK          = 0
	exitUsage       = 1
	exitInterrupted = 2
	exitFileErrors  = 3
)

func main() {
	// Cancel the context on Ctrl+C or SIGTERM so partial results still print.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run holds the whole program and returns its exit code. Arguments and
// outputs are passed in so tests can call it directly.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	cfg, paths, err := parseFlags(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		return exitUsage // the flag package has already printed the reason
	}

	if cfg.version {
		fmt.Fprintf(stdout, "wordcounter %s (%s, %s/%s)\n",
			version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return exitOK
	}

	repOpts := reporter.Options{
		Format:     reporter.Format(cfg.format),
		SortBy:     cfg.sortBy,
		Descending: cfg.descending,
		ShowBytes:  cfg.showBytes,
		NoColor:    cfg.noColor || !isTTY(stdout),
		Out:        stdout,
	}
	if err := repOpts.Validate(); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return exitUsage
	}
	if cfg.workers < 1 {
		fmt.Fprintln(stderr, "error: -w must be at least 1")
		return exitUsage
	}
	if len(paths) == 0 {
		fmt.Fprintln(stderr, "error: no paths provided (run with -h for help)")
		return exitUsage
	}

	files, err := walker.Walk(paths, walker.Options{
		Recursive: cfg.recursive,
		Include:   splitGlobs(cfg.include),
		Exclude:   splitGlobs(cfg.exclude),
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return exitUsage
	}
	if len(files) == 0 {
		fmt.Fprintln(stderr, "error: no matching files found")
		return exitUsage
	}

	// Count returns partial results when cancelled, so print them either way.
	stats, countErr := counter.Count(ctx, files, counter.Options{Workers: cfg.workers})

	if err := reporter.Print(stats, repOpts); err != nil {
		fmt.Fprintf(stderr, "error: writing output: %v\n", err)
		return exitUsage
	}
	for _, f := range stats.Errors {
		fmt.Fprintf(stderr, "error: %v\n", f.Error) // includes the path
	}

	switch {
	case countErr != nil:
		return exitInterrupted
	case len(stats.Errors) > 0:
		return exitFileErrors
	default:
		return exitOK
	}
}

// ─── CLI flags ────────────────────────────────────────────────────────────────

type config struct {
	workers    int
	recursive  bool
	include    string // comma-separated globs
	exclude    string // comma-separated globs
	format     string
	sortBy     string
	descending bool
	showBytes  bool
	noColor    bool
	version    bool
}

func parseFlags(args []string, stderr io.Writer) (config, []string, error) {
	var cfg config
	fs := flag.NewFlagSet("wordcounter", flag.ContinueOnError)
	fs.SetOutput(stderr)

	fs.IntVar(&cfg.workers, "w", runtime.NumCPU(), "number of parallel `workers`")
	fs.BoolVar(&cfg.recursive, "r", false, "search directories recursively")
	fs.StringVar(&cfg.include, "include", "", "comma-separated `globs` to include (e.g. '*.go,*.md')")
	fs.StringVar(&cfg.exclude, "exclude", "", "comma-separated `globs` to exclude (e.g. '*_test.go')")
	fs.StringVar(&cfg.format, "format", "table", "output format: table, json or csv")
	fs.StringVar(&cfg.sortBy, "sort", "", "sort by words, lines, chars, bytes or name")
	fs.BoolVar(&cfg.descending, "desc", false, "sort in descending order")
	fs.BoolVar(&cfg.showBytes, "bytes", false, "show byte counts")
	fs.BoolVar(&cfg.noColor, "no-color", false, "disable colour output")
	fs.BoolVar(&cfg.version, "version", false, "print version and exit")

	fs.Usage = func() {
		fmt.Fprint(stderr, "Usage: wordcounter [flags] <path|glob> [<path|glob> ...]\n\nFlags:\n")
		fs.PrintDefaults()
	}

	err := fs.Parse(args)
	return cfg, fs.Args(), err
}

// ─── Helpers ──────────────────────────────────────────────────────────────────

// splitGlobs splits a comma-separated glob string into individual patterns,
// trimming whitespace and discarding empty entries.
func splitGlobs(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := parts[:0]
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// isTTY reports whether w is a terminal, where colour makes sense.
func isTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
