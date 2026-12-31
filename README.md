# prups

> A zero-dependency, statically compiled Go CLI filter for Grandfather-Father-Son (GFS) backup retention.

`prups` (**pr**une back**ups**) reads a list of backup file paths from `stdin`, evaluates their timestamps against tiered `<step>:<limit>` retention rules, and prints the paths of expired backups to `stdout` so you can preview or pipe them straight into `xargs rm`.

(The main source file is `prune-backups.go`.)

## Rationale

This project was directly inspired by [eunikolsky/gfs](https://github.com/eunikolsky/gfs), which implements an elegant Unix-filter approach to GFS retention (`<step>:<limit>` ranges over `stdin`). However, `eunikolsky/gfs` is written in Haskell, lacks pre-compiled releases, and links dynamically against system libraries (`glibc`, `libgmp`).

`prups` ports and extends that design in **pure Go** (standard library only) to achieve:

- **100% static binaries** (`CGO_ENABLED=0`) that run on any Linux distro (Ubuntu, Debian, Alpine, RHEL) without runtime dependencies.
- **Lenient basename timestamp parsing** supporting both `strftime` (`%Y-%m-%d_%H-%M-%S`) and Go reference layouts (`2006-01-02_15-04-05`), with automatic fallback to filesystem `mtime`.
- **Zero-step keep-all tiers** (e.g., `0h:2d`) alongside standard bucketed intervals.
- **Detailed audit tracing** (`--verbose` and `--dry-run`) explaining the exact rule and bucket behind every keep/prune decision.

## How Retention Rules Work

1. **Always-Kept Window:**
   The single newest backup overall and **all** backups created today (on or after `00:00:00` local time) are always preserved.
2. **Tiered Rules (`<step>:<limit>`):**
   Older backups are evaluated against comma-separated `<step>:<limit>` pairs measured backward from **today's midnight (`00:00:00`)**:
   - `<limit>` defines how far back from today's midnight the tier extends.
   - `<step>` defines the bucket interval inside that window; only the newest backup in each `<step>` bucket is kept (use `0h`, `0d`, etc., to keep every backup in that window).
   - Files older than the largest `<limit>` are marked for pruning.

### Unit Abbreviations

| Unit | Meaning         |
| :--- | :-------------- |
| `h`  | Hours (`1h`)    |
| `d`  | Days (`24h`)    |
| `w`  | Weeks (`7d`)    |
| `m`  | Calendar months |
| `y`  | Years (`12m`)   |

### Default Schedule (`8h:1d,1d:7d,1w:4w,1m:120y`)

- **Today (`>= 00:00:00`):** Keep every backup.
- **`8h:1d` (Yesterday):** Keep 1 backup per 8-hour bucket (up to 3 backups).
- **`1d:7d` (Prior 7 days):** Keep 1 backup per day.
- **`1w:4w` (Prior 4 weeks):** Keep 1 backup per week.
- **`1m:120y` (Older than 4 weeks):** Keep 1 backup per calendar month.

## Building the Static Binary

### Using Docker (No Local Go Required)

```bash
DOCKER_BUILDKIT=1 docker build --build-arg VERSION=1.0.0 --target export --output type=local,dest=./out .
sudo install -m 0755 ./out/prups /usr/local/bin/prups
```

### Using Local Go Toolchain

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.Version=1.0.0" -o prups .
```

### Running Tests

```bash
go test -v ./...
```

## Usage

`prups` never deletes files itself. It acts as a Unix filter:

```bash
# 1. Dry run: inspect keep/prune decisions on stderr without printing to stdout
find /var/backups/mariadb -type f -name '*.sql*' \
  | prups -t '%Y-%m-%d_%H-%M-%S' --dry-run

# 2. Preview paths that will be deleted
find /var/backups/mariadb -type f -name '*.sql*' \
  | prups -t '%Y-%m-%d_%H-%M-%S' -r '8h:1d,1d:7d,1w:4w,1m:120y'

# 3. Delete expired backups safely in cron
find /var/backups/mariadb -type f -name '*.sql*' \
  | prups -t '%Y-%m-%d_%H-%M-%S' -r '8h:1d,1d:7d,1w:4w,1m:120y' \
  | xargs -r -d '\n' rm -f
```

NB: You may run it on folders instead of files, if they are the first-level item which contains the timestamp or holds the `mtime` property.

## CLI Options

- `-r`, `--ranges <rules>`: Comma-separated `<step>:<limit>` tiers (default: `"8h:1d,1d:7d,1w:4w,1m:120y"`).
- `-t`, `--time-format <pattern>`: Datetime pattern searched anywhere inside each file's basename. Falls back to filesystem `mtime` if omitted.
- `--verbose`: Print `[KEEP ]` and `[PRUNE]` reasoning to `stderr` while still printing pruned paths to `stdout`.
- `--dry-run`: Print `[KEEP ]` and `[PRUNE]` reasoning to `stderr` and suppress all `stdout` output.
- `-v`, `--version`: Print version number and exit.
- `-h`, `--help`: Print detailed usage and rule documentation.

## Local commands

- Run all tests: `go test -v ./...`
- Check code: `go vet ./...`
- Build binary: `go build -o prups .`

## How to Trigger a Release

1. Commit the workflow file to your repository (main branch).
2. Tag a commit and push the tag

```bash
   git tag v1.0.0
   git push origin v1.0.0
```
