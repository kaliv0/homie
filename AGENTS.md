# AGENTS.md — understanding Homie

This file is for external agents working with Homie as a product or codebase.
For maintainer-local repo workflow, see `AGENTS.dev.md` when present.

## Identity

| | |
|--|--|
| Module | `github.com/kaliv0/homie` |
| Install | `go install github.com/kaliv0/homie@latest` |
| Architecture | [ARCHITECTURE.md](ARCHITECTURE.md): main flows, packages, design rules, limits |
| Docs | [README.md](README.md), [docs/](docs/), [pkg.go.dev](https://pkg.go.dev/github.com/kaliv0/homie) |
| Config example | [examples/.homierc](examples/.homierc) |
| Fuzzy UI | [go-fzfx](https://github.com/kaliv0/go-fzfx) |
| Clipboard library | [go-clipx](https://github.com/kaliv0/go-clipx) |

Homie is a terminal clipboard manager. A daemon watches the system clipboard and stores text in SQLite. `homie history` opens an in-process fuzzy finder over that history.

## Platform

- Supported: Linux (X11/Wayland), macOS.
- Elsewhere the CLI fails with `daemon.ErrUnsupportedPlatform`.
- Needs a real interactive terminal for `history` (go-fzfx TUI).
- CGO required (`mattn/go-sqlite3`). Clipboard access needs a working desktop session on Linux.

## CLI surface

| Command | Role |
|---------|------|
| `homie start` | Start daemon if not already running |
| `homie stop` | Stop daemon |
| `homie restart` | Stop then start |
| `homie status` | Print `running (pid N)` or `not running` |
| `homie history` | Fuzzy-select history -> write selection to clipboard |
| `homie history --paste` | Same, then paste into the calling terminal |
| `homie history --limit N` | Override page size for this run |
| `homie clear` | Wipe the SQLite store |
| `homie shell [bash\|zsh]` | Emit shell integration (autostart + key bindings) |
| `homie tmux` | Emit tmux `display-popup` integration (tmux 3.2+) |
| `homie completion [bash\|zsh]` | Shell completions |
| `homie run` | Hidden: daemon worker process |

Typical flow:

```shell
homie start
homie history          # select -> clipboard
homie history --paste  # select -> clipboard + terminal paste
homie stop
```

Multi-select in the history UI: Tab pins items; confirmed selection is joined with spaces.

## Paths and config

| Thing | Location |
|-------|----------|
| Config | `~/.homierc` (YAML; optional — defaults apply if missing) |
| Database | `$XDG_CONFIG_HOME/homie/homie.db` or `~/.config/homie/homie.db` |
| Log file | `$XDG_STATE_HOME/homie/homie.log` or `~/.local/state/homie/homie.log` (`log_file` overrides) |
| PID file + socket | `$XDG_RUNTIME_DIR/` -> Linux `/run/user/$UID/` -> macOS `$TMPDIR` -> user cache dir `homie/` (not configurable) |

`.homierc` keys (see [docs/homierc.md](docs/homierc.md)):

| Key | Meaning |
|-----|---------|
| `limit` | History items per page (default 20) |
| `ttl` | Retention days; `0` disables TTL cleanup |
| `threshold` / `keep` | Size-based cleanup when TTL is off |
| `min_search_matches` | Keep loading pages until this many search hits |
| `exact_match_only` | Contiguous substring vs fuzzy (`true` by default) |
| `prompt_position` | `top` or `bottom` |
| `preview_width_percent` | Preview pane width 1–99 |
| `preview_line_wrap` | Soft-wrap preview lines |
| `log_file` | Log path (default under XDG state dir); `/dev/null` disables |
| `cleanup_interval` | Hours between daemon housekeeping runs (default 12); `0` runs it only at start |

CLI overrides: `history --limit`, `--matches`, `--wrap` override config for that run. `--paste` is CLI-only.

Cleanup on daemon start and every `cleanup_interval` hours: if `ttl > 0`, drop rows older than `ttl` days; else when count exceeds `threshold`, keep at most `keep` newest rows. The same periodic run also empties the log file when it exceeds 1 MiB.

## Package map

| Path | Responsibility |
|------|----------------|
| `main.go` | Entrypoint -> `cmd.Execute()` |
| `cmd/` | Cobra commands; wires config to packages |
| `internal/clipboard` | Watch clipboard changes; write selection |
| `internal/ipc` | Unix socket protocol between commands and daemon |
| `internal/config` | Load `.homierc`, resolve DB/PID/log paths |
| `internal/daemon` | Pidfile flock, spawn/stop/status, OS helpers |
| `internal/finder` | Paginated history + go-fzfx session |
| `internal/storage` | SQLite repository and cleanup |
| `internal/log` | Logging |

Logic belongs in `internal/`. `cmd/` should stay thin: flags, lifecycle, and package calls.

## History / finder behavior

1. Load a page of size `limit` from SQLite (newest first).
2. Open go-fzfx over that slice with preview.
3. If search under-matches `min_search_matches`, or the user overscrolls near the end, fetch the next page and hot-reload the list.
4. On confirm, join selected item texts and return to the CLI.

Selection always goes to the system clipboard. `--paste` additionally injects into the terminal.

## Build and verify

```shell
make build       # go build -v ./...
make test        # go test -cover ./...
make test-race   # go test -race -cover ./...
make lint        # golangci-lint (govet, staticcheck)
make all         # tidy + lint + build + test-race
```

Package-scoped iteration: `go test ./internal/storage/`.

## Common mistakes

- Expecting Windows support.
- Treating Homie as an `fzf` wrapper — history UI is in-process via go-fzfx, not an external binary.
- Assuming history loads the entire DB at once — it pages from SQLite.
- Confusing TTL cleanup (`ttl > 0`) with size-based cleanup (`threshold` / `keep`).
- Looking for config under the DB directory — config is `~/.homierc`, DB is under XDG config `homie/`.
- Forgetting CGO / a real display when running clipboard or history paths.
- Putting clipboard text, or anything derived from it (hashes, prefixes), into log lines or errors. Lengths, ids and counts are fine.
- Expecting a `verbose` key. It was removed: logging always goes to the log file, and a command's final error also goes to stderr.

## Suggested agent workflow

1. Confirm the task is Linux/macOS clipboard or CLI integration.
2. Map the change to a package above (`daemon`, `storage`, `finder`, `cmd`, …).
3. Read the matching section of [ARCHITECTURE.md](ARCHITECTURE.md), and always its [Design rules](ARCHITECTURE.md#10-design-rules).
4. Check [docs/](docs/) and [examples/.homierc](examples/.homierc) before inventing flags or config keys.
5. Prefer existing patterns in the target package over new abstractions.
6. Run `go test` for touched packages; use `make all` before a broad handoff.

When unsure, prefer [README.md](README.md) and `docs/` over guessing command or config behavior.
