# Copilot Instructions

Refer to [AGENTS.md](../AGENTS.md) for full architecture, invariants, and build commands.

- `prune-backups.go` is a zero-dependency Go standard-library CLI filter that reads file paths on `stdin` and outputs paths to prune on `stdout`.
- `prune-backups.go` compiles to the `prups` CLI binary.
- Do not introduce external Go dependencies or perform `os.Remove` calls.
- Preserve `stdout` vs `stderr` stream separation (`--verbose` and `--dry-run` log exclusively to `stderr`).
