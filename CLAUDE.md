# CLAUDE.md

Read and follow all project rules, architecture notes, and build commands in [AGENTS.md](./AGENTS.md).

## Quick Reminders

- Never add filesystem deletion (`os.Remove`) to `prune-backups.go`.
- Keep `var Version` as a `var` for `-ldflags="-X main.Version=..."` injection.
- Keep `stdout` strictly clean for file paths (and completely empty on `--dry-run`).
- Note that the output binary name is `prups`.
