# AGENTS.md

## Project Overview

`prups` is a single-file, zero-dependency Go CLI Unix filter inspired by `eunikolsky/gfs`. It reads newline-delimited backup file paths from `stdin`, evaluates their timestamps against Grandfather-Father-Son (GFS) `<step>:<limit>` retention rules, and writes the paths of files to delete to `stdout`.

## Core Design Invariants (Do Not Break)

1. **Pure Unix Filter — Never Delete Files Directly:** This binary must never call `os.Remove` or modify the filesystem. Deletion is delegated to downstream tools like `xargs -r -d '\n' rm -f`.
2. **Zero External Dependencies:** Stick strictly to the Go standard library (`stdlib`). Keep `go.mod` free of external require dependencies so `CGO_ENABLED=0` static builds remain effortless.
3. **Stream Separation:**
   - `stdout`: Only file paths marked for pruning (or `Version` when `-v`/`--version` is passed). Suppressed completely under `--dry-run`.
   - `stderr`: Help text, `[SKIP-INPUT]` warnings, errors, and `--verbose` / `--dry-run` trace logs.
4. **Interactive Stdin Guard:** When invoked without piped input or file redirection (`(stat.Mode() & os.ModeCharDevice) != 0`), print help and exit `0` rather than blocking on `stdin`.
5. **Midnight Anchor:** All `<step>:<limit>` boundaries are calculated backward from **today's local midnight (`00:00:00`)**, not `time.Now()`, ensuring deterministic retention across intraday runs.
6. **Build-Time Version Injection:** `var Version = "1.0.0"` must remain a package-level `var` (not `const`) so Docker/CI can override it via `-ldflags="-s -w -X main.Version=..."`.

## Architecture (`prune-backups.go`)

- **CLI Parsing (`main`, `printHelp`):** Uses standard `flag` with paired short/long aliases (`-r`/`--ranges`, `-t`/`--time-format`, `-v`/`--version`) plus `--verbose` and `--dry-run`.
- **Rule Engine (`parseDurationSpec`, `parseRanges`, `subtractSpec`, `addMonthsClipped`):** Parses `<step>:<limit>` strings, sorts rules from newest (closest to midnight) to oldest, and chains `[Start, End)` windows without gaps. Month/year subtraction clips end-of-month days (e.g., March 31 minus 1 month -> Feb 28/29).
- **Timestamp Extraction (`buildLayoutAndRegex`, `extractTimestamp`):** Translates `strftime` tokens (`%Y`, `%m`, `%d`, `%H`, `%M`, `%S`, `%y`, `%z`, `%Z`) and Go reference tokens into a compiled regex and Go time layout, scanning `filepath.Base(fullPath)` leniently. Falls back to `os.Stat(line).ModTime()` when `-t` is omitted.
- **Bucketing (`bucketKey`):** Sorts candidate files newest-to-oldest, always preserves `idx == 0` and files `>= midnight`, and claims the first (newest) file per `<step>` bucket in each rule window.

## Build & Verification Commands

```bash
# Build static linux/amd64 binary via Docker
DOCKER_BUILDKIT=1 docker build --build-arg VERSION=1.0.0 --target export --output type=local,dest=./out .

# Local vet, test & compile
go vet ./...
go test -v -race ./...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.Version=1.0.0" -o prune-backups .

# Smoke test with synthetic filenames
printf "/tmp/db_2026-12-31_10-00-00.sql.gz\n/tmp/db_2026-12-30_22-00-00.sql.gz\n/tmp/db_2026-12-30_18-00-00.sql.gz\n" \
  | ./prune-backups -t '%Y-%m-%d_%H-%M-%S' --verbose
```

## Coding Conventions

- Keep all implementation in `prune-backups.go` unless complexity justifies splitting into internal packages.
- Ensure any new CLI flag provides both a clear `--long-name` and updates `printHelp()`.
- When modifying retention logic, verify edge cases around DST transitions, leap years, end-of-month clipping, and `0`-step keep-all rules (`0h:2d`).
