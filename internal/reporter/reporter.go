// Package reporter formats counter.Stats into human-readable or
// machine-parseable output. Supported formats: table (default), json, csv.
package reporter

import (
	"cmp"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/jainiltailor/wordcounter/internal/counter"
)

// Format is the output format selector.
type Format string

const (
	FormatTable Format = "table"
	FormatJSON  Format = "json"
	FormatCSV   Format = "csv"
)

// Options configures report generation.
type Options struct {
	Format     Format
	SortBy     string // "words", "lines", "chars", "bytes", "name" — default: input order
	Descending bool
	ShowBytes  bool
	NoColor    bool
	Out        io.Writer // defaults to os.Stdout
}

func (o *Options) out() io.Writer {
	if o.Out != nil {
		return o.Out
	}
	return os.Stdout
}

// ─── ANSI colour helpers ─────────────────────────────────────────────────────

const (
	colReset  = "\033[0m"
	colBold   = "\033[1m"
	colCyan   = "\033[36m"
	colGreen  = "\033[32m"
	colYellow = "\033[33m"
	colRed    = "\033[31m"
)

func (o *Options) c(code string) string {
	if o.NoColor {
		return ""
	}
	return code
}

// ─── Public API ──────────────────────────────────────────────────────────────

// Print writes the formatted report to o.Out (defaults to os.Stdout).
func Print(stats *counter.Stats, opts Options) error {
	if err := opts.Validate(); err != nil {
		return err
	}
	files := applySort(stats.Files, opts)

	switch opts.Format {
	case FormatJSON:
		return printJSON(files, stats, opts)
	case FormatCSV:
		return printCSV(files, stats, opts)
	default:
		return printTable(files, stats, opts)
	}
}

// Validate reports an unknown format or sort key. Empty values mean default.
func (o Options) Validate() error {
	switch o.Format {
	case "", FormatTable, FormatJSON, FormatCSV:
	default:
		return fmt.Errorf("unknown format %q (use table, json or csv)", o.Format)
	}
	switch o.SortBy {
	case "", "words", "lines", "chars", "bytes", "name":
	default:
		return fmt.Errorf("unknown sort key %q (use words, lines, chars, bytes or name)", o.SortBy)
	}
	return nil
}

// ─── Table format ────────────────────────────────────────────────────────────

// tableRow is one table line before padding and colour are applied.
type tableRow struct {
	cells []string // numeric columns
	label string   // file column
	color string
}

// printTable pads the plain text first and colours it afterwards, because
// colour codes have no width on screen and would break the alignment.
func printTable(files []*counter.FileResult, stats *counter.Stats, opts Options) error {
	cells := func(f *counter.FileResult) []string {
		row := []string{
			strconv.FormatInt(f.Lines, 10),
			strconv.FormatInt(f.Words, 10),
			strconv.FormatInt(f.Chars, 10),
		}
		if opts.ShowBytes {
			row = append(row, strconv.FormatInt(f.Bytes, 10))
		}
		return row
	}

	header := tableRow{cells: []string{"LINES", "WORDS", "CHARS"}, label: "FILE", color: colBold + colCyan}
	if opts.ShowBytes {
		header.cells = append(header.cells, "BYTES")
	}

	rows := []tableRow{header}
	for _, f := range files {
		row := tableRow{cells: cells(f), label: counter.ShortPath(f.Path), color: colGreen}
		if f.Error != nil {
			for i := range row.cells {
				row.cells[i] = "ERR"
			}
			row.color = colRed
		}
		rows = append(rows, row)
	}

	hasTotal := len(files) > 1
	if hasTotal {
		counted := len(files) - len(stats.Errors)
		plural := "s"
		if counted == 1 {
			plural = ""
		}
		rows = append(rows, tableRow{
			cells: cells(&stats.Total),
			label: fmt.Sprintf("TOTAL (%d file%s, %d workers)", counted, plural, stats.Workers),
			color: colBold + colYellow,
		})
	}

	widths := make([]int, len(header.cells))
	for _, row := range rows {
		for i, c := range row.cells {
			widths[i] = max(widths[i], len(c))
		}
	}
	rule := ""
	for _, w := range widths {
		rule += strings.Repeat("─", w) + "  "
	}
	rule += strings.Repeat("─", 28)

	var b strings.Builder
	for i, row := range rows {
		if hasTotal && i == len(rows)-1 {
			b.WriteString(rule + "\n")
		}
		b.WriteString(opts.c(row.color))
		for j, c := range row.cells {
			fmt.Fprintf(&b, "%*s  ", widths[j], c)
		}
		b.WriteString(row.label + opts.c(colReset) + "\n")
		if i == 0 {
			b.WriteString(rule + "\n")
		}
	}

	_, err := io.WriteString(opts.out(), b.String())
	return err
}

// ─── JSON format ─────────────────────────────────────────────────────────────

type jsonFile struct {
	Path  string `json:"path"`
	Lines int64  `json:"lines"`
	Words int64  `json:"words"`
	Chars int64  `json:"chars"`
	Bytes int64  `json:"bytes,omitempty"`
	Error string `json:"error,omitempty"`
}

type jsonOutput struct {
	Files   []jsonFile `json:"files"`
	Total   jsonFile   `json:"total"`
	Workers int        `json:"workers"`
	Errors  int        `json:"errors"`
}

func printJSON(files []*counter.FileResult, stats *counter.Stats, opts Options) error {
	out := jsonOutput{Files: []jsonFile{}, Workers: stats.Workers, Errors: len(stats.Errors)}
	for _, f := range files {
		jf := jsonFile{
			Path:  counter.ShortPath(f.Path),
			Lines: f.Lines, Words: f.Words, Chars: f.Chars,
		}
		if opts.ShowBytes {
			jf.Bytes = f.Bytes
		}
		if f.Error != nil {
			jf.Error = f.Error.Error()
		}
		out.Files = append(out.Files, jf)
	}
	out.Total = jsonFile{
		Path:  "TOTAL",
		Lines: stats.Total.Lines,
		Words: stats.Total.Words,
		Chars: stats.Total.Chars,
	}
	if opts.ShowBytes {
		out.Total.Bytes = stats.Total.Bytes
	}
	enc := json.NewEncoder(opts.out())
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

// ─── CSV format ──────────────────────────────────────────────────────────────

func printCSV(files []*counter.FileResult, stats *counter.Stats, opts Options) error {
	w := csv.NewWriter(opts.out())

	header := []string{"path", "lines", "words", "chars"}
	if opts.ShowBytes {
		header = append(header, "bytes")
	}
	rows := [][]string{header}

	addRow := func(name string, f *counter.FileResult) {
		row := []string{
			name,
			strconv.FormatInt(f.Lines, 10),
			strconv.FormatInt(f.Words, 10),
			strconv.FormatInt(f.Chars, 10),
		}
		if opts.ShowBytes {
			row = append(row, strconv.FormatInt(f.Bytes, 10))
		}
		rows = append(rows, row)
	}

	for _, f := range files {
		if f.Error == nil {
			addRow(counter.ShortPath(f.Path), f)
		}
	}
	addRow("TOTAL", &stats.Total)

	return w.WriteAll(rows) // WriteAll also flushes
}

// ─── Sort helpers ─────────────────────────────────────────────────────────────

func applySort(files []*counter.FileResult, opts Options) []*counter.FileResult {
	if opts.SortBy == "" {
		return files // input order
	}

	sorted := slices.Clone(files)
	slices.SortStableFunc(sorted, func(a, b *counter.FileResult) int {
		var order int
		switch opts.SortBy {
		case "words":
			order = cmp.Compare(a.Words, b.Words)
		case "lines":
			order = cmp.Compare(a.Lines, b.Lines)
		case "chars":
			order = cmp.Compare(a.Chars, b.Chars)
		case "bytes":
			order = cmp.Compare(a.Bytes, b.Bytes)
		case "name":
			order = cmp.Compare(counter.ShortPath(a.Path), counter.ShortPath(b.Path))
		}
		if opts.Descending {
			return -order
		}
		return order
	})
	return sorted
}
