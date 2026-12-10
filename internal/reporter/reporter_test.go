package reporter_test

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jainiltailor/wordcounter/internal/counter"
	"github.com/jainiltailor/wordcounter/internal/reporter"
)

func sampleStats() *counter.Stats {
	small := &counter.FileResult{Path: "b.txt", Lines: 1, Words: 2, Chars: 10, Bytes: 10}
	large := &counter.FileResult{Path: "a.txt", Lines: 100, Words: 2000, Chars: 12345, Bytes: 12350}
	return &counter.Stats{
		Files:   []*counter.FileResult{small, large},
		Total:   counter.FileResult{Lines: 101, Words: 2002, Chars: 12355, Bytes: 12360},
		Workers: 4,
	}
}

func render(t *testing.T, stats *counter.Stats, opts reporter.Options) string {
	t.Helper()
	var buf bytes.Buffer
	opts.Out = &buf
	if err := reporter.Print(stats, opts); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestPrint_TableIsAligned(t *testing.T) {
	t.Parallel()
	got := render(t, sampleStats(), reporter.Options{NoColor: true, ShowBytes: true})
	want := strings.Join([]string{
		"LINES  WORDS  CHARS  BYTES  FILE",
		"─────  ─────  ─────  ─────  ────────────────────────────",
		"    1      2     10     10  b.txt",
		"  100   2000  12345  12350  a.txt",
		"─────  ─────  ─────  ─────  ────────────────────────────",
		"  101   2002  12355  12360  TOTAL (2 files, 4 workers)",
		"",
	}, "\n")
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Colour must only add escape codes, never move the columns.
func TestPrint_ColourKeepsLayout(t *testing.T) {
	t.Parallel()
	plain := render(t, sampleStats(), reporter.Options{NoColor: true})
	coloured := render(t, sampleStats(), reporter.Options{})
	if !strings.Contains(coloured, "\033[") {
		t.Fatal("expected colour codes")
	}
	stripped := strings.NewReplacer(
		"\033[0m", "", "\033[1m", "", "\033[36m", "", "\033[32m", "", "\033[33m", "", "\033[31m", "",
	).Replace(coloured)
	if stripped != plain {
		t.Errorf("layout differs:\n%s\nwant:\n%s", stripped, plain)
	}
}

func TestPrint_TableMarksFailedFiles(t *testing.T) {
	t.Parallel()
	stats := sampleStats()
	bad := &counter.FileResult{Path: "bad.txt", Error: errors.New("no such file")}
	stats.Files = append(stats.Files, bad)
	stats.Errors = []*counter.FileResult{bad}

	got := render(t, stats, reporter.Options{NoColor: true})
	if !strings.Contains(got, "ERR    ERR    ERR  bad.txt") {
		t.Errorf("failed file not marked:\n%s", got)
	}
	if !strings.Contains(got, "TOTAL (2 files") {
		t.Errorf("total should leave out failed files:\n%s", got)
	}
}

func TestPrint_JSON(t *testing.T) {
	t.Parallel()
	var got struct {
		Files []struct {
			Path  string `json:"path"`
			Words int64  `json:"words"`
		} `json:"files"`
		Total struct {
			Words int64 `json:"words"`
		} `json:"total"`
	}
	out := render(t, sampleStats(), reporter.Options{Format: reporter.FormatJSON})
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if len(got.Files) != 2 || got.Files[0].Path != "b.txt" || got.Total.Words != 2002 {
		t.Errorf("unexpected JSON: %+v", got)
	}
}

// A quote or comma in a file name must survive a round trip through CSV.
func TestPrint_CSVEscapesNames(t *testing.T) {
	t.Parallel()
	name := `odd "name", v2.txt`
	stats := &counter.Stats{Files: []*counter.FileResult{{Path: name, Words: 3}}}

	out := render(t, stats, reporter.Options{Format: reporter.FormatCSV})
	records, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil {
		t.Fatalf("invalid CSV: %v", err)
	}
	if len(records) != 3 || records[1][0] != name || records[2][0] != "TOTAL" {
		t.Errorf("unexpected CSV: %q", records)
	}
}

func TestPrint_Sort(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		by    string
		desc  bool
		first string
	}{
		{"input order", "", false, "b.txt"},
		{"words ascending", "words", false, "b.txt"},
		{"words descending", "words", true, "a.txt"},
		{"lines descending", "lines", true, "a.txt"},
		{"chars descending", "chars", true, "a.txt"},
		{"bytes descending", "bytes", true, "a.txt"},
		{"name ascending", "name", false, "a.txt"},
		{"name descending", "name", true, "b.txt"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := render(t, sampleStats(), reporter.Options{
				Format: reporter.FormatCSV, SortBy: tc.by, Descending: tc.desc,
			})
			if row := strings.Split(out, "\n")[1]; !strings.HasPrefix(row, tc.first) {
				t.Errorf("first row is %q, want %s", row, tc.first)
			}
		})
	}
}

func TestPrint_RejectsUnknownOptions(t *testing.T) {
	t.Parallel()
	for _, opts := range []reporter.Options{{Format: "xml"}, {SortBy: "size"}} {
		opts.Out = &bytes.Buffer{}
		if err := reporter.Print(sampleStats(), opts); err == nil {
			t.Errorf("expected an error for %+v", opts)
		}
	}
}
