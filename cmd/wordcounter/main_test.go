package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// runCLI runs the program in-process and returns its exit code and output.
func runCLI(ctx context.Context, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(ctx, args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRun(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	good := filepath.Join(dir, "good.txt")
	if err := os.WriteFile(good, []byte("one two three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing.txt")

	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"counts a file", []string{"-format=csv", good}, exitOK, ",1,3,14\n", ""},
		{"missing file is reported", []string{"-format=csv", good, missing}, exitFileErrors, "TOTAL,1,3,14", "missing.txt"},
		{"only a missing file", []string{missing}, exitFileErrors, "", "missing.txt"},
		{"no paths", nil, exitUsage, "", "no paths provided"},
		{"no matches", []string{"-include=*.go", dir}, exitUsage, "", "no matching files"},
		{"unknown flag", []string{"-nope"}, exitUsage, "", "not defined"},
		{"unknown format", []string{"-format=xml", good}, exitUsage, "", "unknown format"},
		{"unknown sort key", []string{"-sort=size", good}, exitUsage, "", "unknown sort key"},
		{"bad pattern", []string{"-include=[a", dir}, exitUsage, "", "invalid pattern"},
		{"zero workers", []string{"-w=0", good}, exitUsage, "", "-w must be at least 1"},
		{"version", []string{"-version"}, exitOK, "(" + runtime.Version() + ",", ""},
		{"help", []string{"-h"}, exitOK, "", "Usage: wordcounter"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code, stdout, stderr := runCLI(context.Background(), tc.args...)
			if code != tc.wantCode {
				t.Errorf("exit code %d, want %d (stderr: %s)", code, tc.wantCode, stderr)
			}
			if !strings.Contains(stdout, tc.wantStdout) {
				t.Errorf("stdout %q does not contain %q", stdout, tc.wantStdout)
			}
			if !strings.Contains(stderr, tc.wantStderr) {
				t.Errorf("stderr %q does not contain %q", stderr, tc.wantStderr)
			}
		})
	}
}

func TestRun_Interrupted(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(path, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if code, _, _ := runCLI(ctx, path); code != exitInterrupted {
		t.Errorf("exit code %d, want %d", code, exitInterrupted)
	}
}
