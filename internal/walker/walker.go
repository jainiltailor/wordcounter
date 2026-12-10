// Package walker discovers files to process from paths/globs provided by the
// caller. It supports recursive directory traversal, include-pattern filtering,
// and exclude-pattern filtering. All filtering is done with filepath.Match so
// patterns follow standard shell glob syntax (*, ?, [abc]).
package walker

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Options configures file discovery behaviour.
type Options struct {
	// Recursive enables traversal into sub-directories. Default: false.
	Recursive bool

	// Include is a list of glob patterns a filename must match.
	// An empty list means "match all". Matching is done against the
	// base filename only (not the full path), so "*.go" works as expected.
	Include []string

	// Exclude is a list of glob patterns that disqualify a file.
	// Checked after Include. Matching is against base filename.
	Exclude []string
}

// Walk expands each entry in paths into a deduplicated list of files that
// satisfy the options. An entry may be a file, a directory or a glob.
//
// Globs are expanded here because some shells, such as PowerShell and cmd,
// pass them through unexpanded.
//
// A path that does not exist or cannot be read stays in the list, so the
// caller gets an error for it rather than a silently incomplete result.
// Walk returns an error only for a malformed filter pattern.
func Walk(paths []string, opts Options) ([]string, error) {
	for _, patterns := range [][]string{opts.Include, opts.Exclude} {
		for _, pat := range patterns {
			if _, err := filepath.Match(pat, ""); err != nil {
				return nil, fmt.Errorf("invalid pattern %q: %w", pat, err)
			}
		}
	}

	c := &collector{opts: opts, seen: make(map[string]struct{})}
	for _, p := range paths {
		c.addPath(p)
	}
	return c.files, nil
}

// collector accumulates unique absolute paths in discovery order.
type collector struct {
	opts  Options
	seen  map[string]struct{}
	files []string
}

func (c *collector) add(path string) {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	if _, dup := c.seen[abs]; dup {
		return
	}
	c.seen[abs] = struct{}{}
	c.files = append(c.files, abs)
}

func (c *collector) addPath(p string) {
	info, err := os.Stat(p)
	if err != nil {
		// Glob fails only on a bad pattern, in which case p is kept as it is.
		if matches, globErr := filepath.Glob(p); globErr == nil && len(matches) > 0 && matches[0] != p {
			for _, m := range matches {
				c.addPath(m)
			}
			return
		}
		c.add(p) // keep it, so opening it reports the error
		return
	}

	if info.IsDir() {
		c.addDir(p)
		return
	}
	if matchFile(info.Name(), c.opts) {
		c.add(p)
	}
}

// addDir collects matching files in a directory. Hidden directories and
// symbolic links found inside it are skipped.
func (c *collector) addDir(root string) {
	// The callback never returns a fatal error, so there is none to handle.
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			c.add(path) // unreadable: keep it so the error is reported
			return nil
		}

		if d.IsDir() {
			if path == root {
				return nil // always descend into root itself
			}
			if !c.opts.Recursive || strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}

		if d.Type().IsRegular() && matchFile(d.Name(), c.opts) {
			c.add(path)
		}
		return nil
	})
}

// matchFile returns true if name satisfies Include patterns (or Include is
// empty) and does NOT match any Exclude pattern.
func matchFile(name string, opts Options) bool {
	// Must match at least one include pattern (if any are defined).
	if len(opts.Include) > 0 {
		matched := false
		for _, pat := range opts.Include {
			if ok, _ := filepath.Match(pat, name); ok {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	// Must not match any exclude pattern.
	for _, pat := range opts.Exclude {
		if ok, _ := filepath.Match(pat, name); ok {
			return false
		}
	}

	return true
}
