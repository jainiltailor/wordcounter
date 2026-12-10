# wordcounter

[![CI](https://github.com/jainiltailor/wordcounter/actions/workflows/ci.yml/badge.svg)](https://github.com/jainiltailor/wordcounter/actions/workflows/ci.yml)

A command-line tool that counts lines, words and characters across many files in parallel. Written in Go using only the standard library.

```
$ wordcounter -r -include="*.go" -sort=words -desc .
LINES  WORDS  CHARS  FILE
─────  ─────  ─────  ────────────────────────────
  356   1294   9852  internal/counter/counter_test.go
  244   1024   6720  internal/counter/counter.go
  292    890   7149  internal/reporter/reporter.go
  190    644   5231  cmd/wordcounter/main.go
  149    643   3973  internal/walker/walker.go
  188    593   4876  internal/walker/walker_test.go
  158    553   4780  internal/reporter/reporter_test.go
   78    309   2625  cmd/wordcounter/main_test.go
─────  ─────  ─────  ────────────────────────────
 1655   5950  45206  TOTAL (8 files, 2 workers)
```

## Features

- **Parallel:** a pool of workers, one per CPU core by default
- **Low memory:** each worker uses one fixed buffer, whatever the size of the file or its lines
- **Predictable:** results print in input order, even though files finish in any order
- **Clear failures:** unreadable files are reported and change the exit code, without stopping the run
- **Safe to interrupt:** Ctrl+C prints the results so far
- **Scriptable:** table, JSON or CSV output

## Install

Needs Go 1.24 or later.

```bash
go install github.com/jainiltailor/wordcounter/cmd/wordcounter@latest
```

## Usage

```bash
# Every Go file under this folder, most words first
wordcounter -r -include="*.go" -sort=words -desc .

# JSON, piped into jq
wordcounter -format=json *.md | jq '.total.words'

# Skip test files and show byte counts
wordcounter -r -exclude="*_test.go" -bytes ./internal
```

| Flag | Default | Description |
|---|---|---|
| `-w` | CPU cores | Number of parallel workers |
| `-r` | off | Search directories recursively |
| `-include` | all files | Comma-separated globs to include |
| `-exclude` | none | Comma-separated globs to exclude |
| `-format` | `table` | `table`, `json` or `csv` |
| `-sort` | input order | `words`, `lines`, `chars`, `bytes` or `name` |
| `-desc` | off | Sort in descending order |
| `-bytes` | off | Show byte counts |
| `-no-color` | off | Disable colour (automatic when piped) |
| `-version` | | Print the version |

Flags go before paths.

| Exit code | Meaning |
|---|---|
| `0` | All files counted |
| `1` | Bad flags, no matching files, or output failed |
| `2` | Interrupted; partial results printed |
| `3` | Some files could not be read |

## How it works

```mermaid
flowchart LR
    W[walker<br/>finds files] --> D[Dispatcher]
    D -->|job channel| P1[Worker 1]
    D -->|job channel| P2[Worker 2]
    D -->|job channel| PN[Worker N]
    P1 -->|result channel| A[Aggregator<br/>restores order]
    P2 -->|result channel| A
    PN -->|result channel| A
    A --> R[reporter<br/>table, JSON, CSV]
```

| Package | Job |
|---|---|
| `cmd/wordcounter` | Reads flags, handles Ctrl+C, sets the exit code |
| `internal/walker` | Finds files, expands globs, removes duplicates |
| `internal/counter` | Runs the worker pool and counts each file |
| `internal/reporter` | Sorts and prints the results |

### Design decisions

- **Workers instead of one goroutine per file:** limits how many files are open at once.
- **Results carry their position:** the aggregator restores input order without making workers wait for each other.
- **A buffered reader instead of `bufio.Scanner`:** a scanner fails on very long lines and hides whether a file ends in a newline, which made byte counts wrong.
- **`main` is a thin wrapper around `run`:** arguments and output are passed in, so tests can check the whole program.

## Development

```bash
make test        # run the tests
make test-race   # run them with the race detector
make lint        # check formatting and run go vet
make bench       # run the benchmarks
make cover       # write an HTML coverage report
```

CI runs the tests on Linux and macOS with the two latest Go releases, and builds for Linux, macOS and Windows.

## Licence

[MIT](LICENSE)
