## homie status

Show whether the clipboard manager daemon is running.

```
homie status
```

### Behavior

- `running (pid N)`: daemon is running.
- `running (pid N) but socket missing. Run: 'homie restart'`: the daemon holds the pidfile lock but isn't accepting requests.
- `not running`: no daemon holds the pidfile lock.

Exits 0 in all three cases. When the daemon misbehaves, check its log: `~/.local/state/homie/homie.log` by default (see `log_file` in [.homierc](homierc.md)).

### Pidfile location

Resolved in order:

Not configurable. The first existing directory wins (the daemon socket `homie.sock` lives alongside):

1. `$XDG_RUNTIME_DIR/homie.pid`
2. Linux: `/run/user/$UID/homie.pid`
3. macOS: `$TMPDIR/homie.pid`
4. User cache dir: `~/.cache/homie/homie.pid` (Linux), `~/Library/Caches/homie/homie.pid` (macOS)

### Options

```
  -h, --help   help for status
```

### SEE ALSO

- [homie](homie.md) - Terminal-based clipboard manager
- [homie start](homie_start.md) - Start clipboard manager
- [homie stop](homie_stop.md) - Stop clipboard manager
