## .homierc

Optional YAML configuration for homie.

### Synopsis

Place the file at `~/.homierc`. A missing file is fine — defaults are used.
`homie history --limit`, `--matches`, and `--wrap` override `limit`, `min_search_matches`, and `preview_line_wrap` from this file. `--paste` is CLI-only.

Example: [examples/.homierc](../examples/.homierc)

```
~/.homierc
```

Related paths (not set in `.homierc`):

- Database: `$XDG_CONFIG_HOME/homie/homie.db` or `~/.config/homie/homie.db`
- PID file (default): `$XDG_RUNTIME_DIR/homie.pid` (Linux fallback: `/run/user/$UID/`, macOS fallback: $TMPDIR)
- Log file (default): `$XDG_STATE_HOME/homie/homie.log` or `~/.local/state/homie/homie.log` (override with `log_file`)

### Options

```
  limit                  int     history items loaded per page (default 20)
  keep                   int     rows kept after size-based cleanup (default 20)
  ttl                    int     keep history this many days; 0 or missing uses size-based cleanup (default 0)
  threshold              int     max stored records for size-based cleanup (default 500)
  log_file               string  absolute or ~/ log file path, mode 0600 (default $XDG_STATE_HOME/homie/homie.log)
  min_search_matches     int     keep loading pages until this many matches (default 1)
  prompt_position        string  prompt/header block: top or bottom (default top)
  preview_width_percent  int     preview pane width percent, 1-99 (default 50)
  exact_match_only       bool    contiguous substring match; set false for fuzzy (default true)
  preview_line_wrap      bool    soft-wrap long preview lines (default false)
  cleanup_interval       int     hours between daemon cleanup runs; 0 runs cleanup only at start (default 12)
```

On daemon start and every `cleanup_interval` hours, entries older than `ttl` days are removed if `ttl > 0` - otherwise the oldest entries are trimmed when count exceeds `threshold`, preserving at most `keep` rows.

Logging is always on. Errors, config warnings and daemon events go to the log file. A command's final error is also printed to the terminal.
To disable logging, set `log_file: /dev/null`. An empty `log_file` means the default path, not disabled. A relative path is rejected with a warning and the default is used.
The daemon empties the log on start, and every `cleanup_interval` hours, when it is larger than 1 MiB.

Negative `keep`, `threshold`, `ttl`, `limit`, or `cleanup_interval` are normalized at startup.
`min_search_matches` below 1 becomes 1. `preview_width_percent` outside 1-99 becomes 50.
`prompt_position` is trimmed and lowercased; anything other than `top`/`bottom` becomes `bottom`.

### SEE ALSO

- [homie](homie.md) - Terminal-based clipboard manager
- [homie history](homie_history.md) - List clipboard history
- [homie start](homie_start.md) - Start clipboard manager
