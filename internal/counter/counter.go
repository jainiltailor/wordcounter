// Package counter implements the parallel file word-counting engine.
//
// Architecture:
//
//	Dispatcher ──▶ [job channel] ──▶ Worker 1 ──▶ [result channel] ──┐
//	                              ──▶ Worker 2 ──▶ [result channel] ──┼──▶ Aggregator ──▶ Stats
//	                              ──▶ Worker N ──▶ [result channel] ──┘
//
// Each worker is a goroutine that reads a file path from the job channel,
// counts words/lines/chars in a single pass through a fixed-size buffer
// (no full-file load into memory), and sends a Result to the result channel.
// The aggregator collects results and builds the final Stats.
package counter

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// ─── Data types ────────────────────────────────────────────────────────────

// FileResult holds all counts for a single file. Errors are embedded rather
// than surfaced as fatal so that one bad file does not abort the whole run.
type FileResult struct {
	Path  string
	Words int64
	Lines int64
	Chars int64 // Unicode code points (runes), not bytes
	Bytes int64
	Error error // non-nil means this file was unreadable
}

// Stats is the aggregated output across all files.
type Stats struct {
	Files   []*FileResult // per-file results, order matches input order
	Total   FileResult    // sum across all successful files
	Errors  []*FileResult // files that could not be processed
	Workers int           // how many workers ran
}

// ─── Options ────────────────────────────────────────────────────────────────

// Options configures the parallel counter.
type Options struct {
	// Workers is the number of parallel goroutines.
	// Defaults to 4 if zero or negative.
	Workers int
}

func (o Options) workers() int {
	if o.Workers <= 0 {
		return 4
	}
	return o.Workers
}

// ─── Public API ─────────────────────────────────────────────────────────────

// Count processes all files in parallel and returns aggregated Stats.
// It respects context cancellation: if ctx is cancelled, in-flight workers
// finish their current file and then exit; no new files are dispatched.
//
// Count never returns a non-nil error for individual file failures; those are
// recorded in Stats.Errors. It only returns an error if ctx was cancelled.
func Count(ctx context.Context, files []string, opts Options) (*Stats, error) {
	numWorkers := opts.workers()

	// A job remembers its position so results can be put back in input order,
	// whichever worker finishes first.
	type job struct {
		index int
		path  string
	}
	type indexedResult struct {
		index int
		res   *FileResult
	}

	// Buffered channels keep workers busy without stalling the dispatcher.
	jobCh := make(chan job, numWorkers*2)
	resultCh := make(chan indexedResult, numWorkers*2)

	// ── Dispatcher: feeds jobs into jobCh ────────────────────────────────
	go func() {
		defer close(jobCh) // signals workers to exit after draining
		for i, path := range files {
			select {
			case <-ctx.Done():
				return // context cancelled — stop dispatching
			case jobCh <- job{index: i, path: path}:
			}
		}
	}()

	// ── Workers: each reads from jobCh, processes a file, sends result ───
	var wg sync.WaitGroup
	for i := 0; i < numWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// One read buffer per worker, reused for every file.
			reader := bufio.NewReaderSize(nil, readBufferSize)
			for j := range jobCh { // exits when jobCh is closed
				if ctx.Err() != nil {
					return
				}
				resultCh <- indexedResult{index: j.index, res: processFile(j.path, reader)}
			}
		}()
	}

	// ── Closer: waits for all workers then closes result channel ─────────
	go func() {
		wg.Wait()
		close(resultCh) // signals aggregator to stop
	}()

	// ── Aggregator: collects results, then builds Stats in input order ───
	ordered := make([]*FileResult, len(files))
	for r := range resultCh {
		ordered[r.index] = r.res
	}

	stats := &Stats{Workers: numWorkers}
	for _, res := range ordered {
		if res == nil {
			continue // never processed because the run was cancelled
		}
		stats.Files = append(stats.Files, res)
		if res.Error != nil {
			stats.Errors = append(stats.Errors, res)
			continue
		}
		stats.Total.Words += res.Words
		stats.Total.Lines += res.Lines
		stats.Total.Chars += res.Chars
		stats.Total.Bytes += res.Bytes
	}

	return stats, ctx.Err()
}

// ─── File processing ────────────────────────────────────────────────────────

// readBufferSize is the size of each worker's read buffer.
const readBufferSize = 64 * 1024

// processFile opens and counts a single file in one streaming pass.
// Memory use is fixed by the buffer, however large the file or its lines are.
func processFile(path string, reader *bufio.Reader) *FileResult {
	res := &FileResult{Path: path}

	f, err := os.Open(path)
	if err != nil {
		res.Error = err
		return res
	}
	defer f.Close()

	reader.Reset(f)
	countInto(res, reader)
	return res
}

// countInto reads r to the end and adds its totals to res.
//
// Every byte and rune is counted exactly as stored, so "\r\n" is two
// characters and no newline is invented for a file that lacks a final one.
// A last line without a newline still counts as a line. Words are runs of
// characters separated by Unicode whitespace.
func countInto(res *FileResult, r *bufio.Reader) {
	inWord := false
	last := '\n'

	for {
		// Make sure a whole rune is buffered, then take all that is there.
		_, err := r.Peek(utf8.UTFMax)
		if err != nil && err != io.EOF {
			res.Error = err
			return
		}
		buf, _ := r.Peek(r.Buffered())
		if len(buf) == 0 {
			break // end of file
		}

		n := 0
		for n < len(buf) {
			ch, size := rune(buf[n]), 1
			if ch >= utf8.RuneSelf {
				if err == nil && !utf8.FullRune(buf[n:]) {
					break // rune is split across two reads
				}
				ch, size = utf8.DecodeRune(buf[n:])
			}
			n += size

			res.Chars++
			if ch == '\n' {
				res.Lines++
			}
			if unicode.IsSpace(ch) {
				inWord = false
			} else if !inWord {
				inWord = true
				res.Words++
			}
			last = ch
		}
		res.Bytes += int64(n)
		r.Discard(n) // cannot fail: n bytes are already buffered
	}

	if last != '\n' {
		res.Lines++ // unterminated final line
	}
}

// ─── Utility helpers used by reporter ───────────────────────────────────────

// ShortPath returns a display-friendly path: relative to cwd if possible,
// otherwise the absolute path. Never returns an error.
func ShortPath(abs string) string {
	cwd, err := os.Getwd()
	if err != nil {
		return abs
	}
	rel, err := filepath.Rel(cwd, abs)
	if err != nil {
		return abs
	}
	// Avoid "../../../deep/path" — use abs if relative is longer.
	if len(rel) > len(abs) || strings.HasPrefix(rel, "../../..") {
		return abs
	}
	return rel
}
