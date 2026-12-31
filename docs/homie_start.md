## homie start

Start the clipboard manager daemon in the background (spawns `homie run` in a new session).<br>
If a daemon is already running, homie exits without starting another one.

```
homie start
```

### Behavior

- `No daemon running`: starts the background daemon.
- `Daemon already running`: exits successfully without output.
- `Daemon exits right away`: exits 1 with `daemon exited (<status>): <error> (see <log path>)`, for example when no display is available.
- `Daemon not ready within 3s`: exits 1 with `timed out waiting for daemon to start after 3s (see <log path>)`.

The daemon coordinates via a pidfile (default `$XDG_RUNTIME_DIR/homie.pid`, with fallbacks — see `homie status`).

The daemon logs to `~/.local/state/homie/homie.log` by default (`$XDG_STATE_HOME/homie/homie.log` when set, `log_file` in [.homierc](homierc.md) overrides). Its errors and crash traces land there.

### Options

```
  -h, --help   help for start
```

### SEE ALSO

- [homie](homie.md) - Terminal-based clipboard manager
- [homie stop](homie_stop.md) - Stop clipboard manager
- [homie restart](homie_restart.md) - Restart clipboard manager
- [homie status](homie_status.md) - Show daemon status
