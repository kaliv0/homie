## .homierc

Optional YAML configuration for homie.

### Synopsis

Place the file at `~/.homierc`. A missing file is fine — defaults are used.
`homie history --limit` overrides `limit` from this file. `--paste` is CLI-only.

Example: [examples/.homierc](../examples/.homierc)

```
~/.homierc
```

Related paths (not set in `.homierc`):

- Database: `$XDG_CONFIG_HOME/homie/homie.db` or `~/.config/homie/homie.db`
- PID file (default): `$XDG_RUNTIME_DIR/homie.pid` (Linux fallback: `/run/user/$UID/`, macOS fallback: $TMPDIR)

### Options

```
  limit                  int     history items loaded per page (default 20)
  keep                   int     rows kept after size-based cleanup (default 20)
  ttl                    int     keep history this many days; 0 disables ttl cleanup (default 0)
  threshold              int     max stored records for size-based cleanup (default 500)
  pid_file               string  daemon pidfile path; supports ~ (default: XDG runtime dir)
  log_file               string  append logs here, mode 0600 (default "")
  verbose                bool    diagnostic messages (default false)
  min_search_matches     int     keep loading pages until this many matches (default 1)
  prompt_position        string  prompt/header block: top or bottom (default bottom)
  preview_width_percent  int     preview pane width percent, 1-99 (default 50)
  exact_match_only       bool    contiguous substring match; set false for fuzzy (default true)
  preview_max_lines      int     preview line cap; 0 = unlimited (default 0)
  sensitive_detect       bool    classify known secret shapes on write (default true)
  sensitive_action       string  store_short or skip when detect hits (default store_short)
  sensitive_ttl_seconds  int     auto-clear delay for sensitive rows, 10-300 (default 30)
```

On daemon start, entries older than `ttl` days are removed if `ttl > 0` - otherwise the oldest entries are trimmed when count exceeds `threshold`, preserving at most `keep` rows.

When `sensitive_detect` is on, Homie flags known secret shapes (tokens, PEM private keys, labelled passwords, credential URLs, and similar). With `store_short` those rows are masked as `[sensitive]` in history and deleted after `sensitive_ttl_seconds`. With `skip` they are not stored. Sensitive cleanup is best-effort and idle-gated so clipboard writes prefer durability. Homie is not a vault: bare unmarked passwords may still be kept, and the live clipboard is unchanged.

Negative `keep`, `threshold`, `ttl`, or `limit` are normalized at startup.
`min_search_matches` below 1 becomes 1. `preview_width_percent` outside 1-99 becomes 50.
`prompt_position` is trimmed and lowercased; anything other than `top`/`bottom` becomes `bottom`.
Negative `preview_max_lines` becomes 0.
Invalid `sensitive_action` becomes `store_short`. `sensitive_ttl_seconds` is clamped to 10-300 (0 or negative becomes 30).

### SEE ALSO

- [homie](homie.md) - Terminal-based clipboard manager
- [homie history](homie_history.md) - List clipboard history
- [homie start](homie_start.md) - Start clipboard manager
