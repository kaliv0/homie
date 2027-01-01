# Homie architecture

How Homie works inside: its processes, main flows, packages, and the rules that changes must respect.
For commands, paths and build steps, see [AGENTS.md](AGENTS.md). For user documentation, see [README.md](README.md) and [docs/](docs/).

## Contents

1. [Overview](#1-overview)
2. [Main flows](#2-main-flows)
3. [Packages](#3-packages)
4. [Daemon](#4-daemon)
5. [IPC](#5-ipc)
6. [Clipboard](#6-clipboard)
7. [Storage](#7-storage)
8. [History window and paste](#8-history-window-and-paste)
9. [Config, logs and paths](#9-config-logs-and-paths)
10. [Design rules](#10-design-rules)
11. [Limits and timeouts](#11-limits-and-timeouts)
12. [Known limitations and caveats](#12-known-limitations-and-caveats)

## 1. Overview

Homie is one binary that runs as two kinds of process:

- **The daemon** (`homie run`, started by `homie start`) lives in the background. It watches the clipboard, saves copied text, and puts picked text back on the clipboard.
- **Commands** (`homie history`, `homie write`, `homie stop`, …) run once and exit.

They share no memory. They meet at a Unix socket, a pidfile and an SQLite database.

```mermaid
flowchart TB
    keys["Shell or tmux<br/>autostart and key bindings"]

    subgraph cli["Short-lived commands"]
        ctl["homie start / stop"]
        hist["homie history"]
        write["homie write"]
    end

    subgraph daemon["Daemon (homie run)"]
        ipc["IPC server"]
        save["Save to history"]
        watch["clipx.Watch"]
        clean["Cleanup"]
    end

    pid[("Pidfile")]
    db[("SQLite")]
    clip[("System clipboard")]

    keys --> cli
    ctl -->|"start, stop, check"| pid
    hist -->|"read entries"| db
    hist -->|"picked text, by socket"| ipc
    write -->|"copied text, by socket"| ipc
    daemon -->|"holds the lock"| pid
    ipc -->|"write"| clip
    clip -->|"changes"| watch
    watch --> save
    save --> db
    clean --> db
```

**Only the daemon writes to the clipboard.** On X11 and Wayland, copied data stays in the process that copied it, and other apps ask that process for it when they paste. A command that wrote to the clipboard and exited would take the text with it. So commands send their text to the daemon, which stays alive to serve it.

## 2. Main flows

### Copying in any app

```mermaid
flowchart LR
    app["App copies text"] --> watch["clipx.Watch"]
    watch --> track["TrackClipboard"]
    track --> check{"Password<br/>or blank?"}
    check -->|yes| skip["Skip"]
    check -->|no| db[("SQLite")]
```

1. `clipx.Watch` reports the new text to `TrackClipboard` (`internal/clipboard`).
2. `TrackClipboard` skips it if it is marked as a password or blank.
3. `Repository.Write` (`internal/storage`) inserts it. Text that is already stored only gets a new timestamp, which moves it to the top.

### Picking from history

```mermaid
sequenceDiagram
    participant H as homie history
    participant DB as SQLite
    participant D as Daemon
    participant C as Clipboard
    H->>D: is the socket ready?
    H->>DB: read pages of entries
    Note over H: the user picks entries
    H->>D: picked text
    D->>C: write
    D-->>H: OK or error text
    C->>D: Watch reports the text
    D->>DB: save
```

1. `homie history` checks its flags and calls `daemon.SocketReady`. Without a daemon it fails here, before the window opens.
2. `finder.ListHistory` shows the entries and returns the picked text. Leaving without a pick ends the command.
3. `clipboard.WriteSelection` sends the text to the daemon.
4. `HandleSelection`, in the daemon, writes it to the clipboard and answers.
5. `clipx.Watch` reports the text, and it is saved like any other copy (see [One save path](#one-save-path)).

`homie write` takes the same path from step 3, with text from stdin. The tmux copy-mode binding uses it.

### Pasting

`homie history --paste` first does everything above. Then `pasteText` puts the text into the terminal, as described in [section 8](#8-history-window-and-paste).

### Starting

```mermaid
sequenceDiagram
    participant S as homie start
    participant D as homie run
    S->>S: a daemon is running? then exit 0
    S->>D: spawn in a new session
    D->>D: lock pidfile, open database, connect to clipboard
    D->>D: listen on the socket
    loop every 100 ms, up to 3 s
        S->>S: locked and socket ready?
    end
    S-->>S: exit 0, or 1 with the daemon's error
```

[Section 4](#4-daemon) has the details.

### Stopping

1. `homie stop` reads the pid from the pidfile and checks by its arguments that this process is `homie run`.
2. It sends `SIGTERM`.
3. The daemon stops its goroutines, closes the database and releases the pidfile lock.
4. `homie stop` returns once the lock is free, or fails after 3 s.

`homie restart` is a stop followed by a start.

## 3. Packages

| Package | Does | Uses from Homie |
|---|---|---|
| `cmd` | Cobra commands and flags. `process.go` puts the daemon together, `scripts/` holds the shell and tmux integration | all of `internal/` |
| `internal/clipboard` | Watches the clipboard, decides what to save, handles picks | `ipc`, `log` |
| `internal/ipc` | Socket protocol between commands and daemon | none |
| `internal/daemon` | Pidfile lock, start, stop, status, `RunEvery` | `config`, `log` |
| `internal/storage` | SQLite schema, reads, writes, cleanup | none |
| `internal/finder` | History window on top of go-fzfx, loading of further pages | `config`, `log`, `storage` |
| `internal/config` | `~/.homierc`, defaults, all paths | none |
| `internal/log` | Log file and fatal errors | none |

Two libraries do much of the work: [go-clipx](https://github.com/kaliv0/go-clipx) talks to the system clipboard, and [go-fzfx](https://github.com/kaliv0/go-fzfx) draws the fuzzy finder.

Where new code goes:

- **A new command or flag:** `cmd`. Keep it thin: read flags, call a package, return the error.
- **What is saved and what is skipped:** `internal/clipboard`.
- **A new query, column or cleanup rule:** `internal/storage`.
- **A new setting:** `internal/config` (key, default, validation), then `docs/homierc.md` and `examples/.homierc`.
- **How a clipboard backend behaves:** go-clipx, not Homie.

`storage`, `ipc`, `config` and `log` do not depend on other Homie packages. Keep it that way.

## 4. Daemon

### Startup order

`runProcess` in `cmd/process.go`:

1. Lock the pidfile. If another daemon holds it, exit.
2. Empty the log file if it is larger than 1 MiB.
3. Open the database, create the schema, set file permissions.
4. Ignore `SIGHUP`, so that closing a terminal or tmux does not stop the daemon. `SIGINT` and `SIGTERM` stop it.
5. `clipx.Init`: choose the clipboard backend and check that it works.
6. Listen on the socket.
7. Start history cleanup in the background. It runs now and then every `cleanup_interval` hours, or only now if that is 0.
8. `clipboard.RunDaemon`: accept picks, watch the clipboard, save what is already on it.

### How `homie start` learns the result

`daemon.Start` spawns `homie run` in a new session and waits up to 3 s for one of these:

- **The pidfile is locked and the socket accepts connections.** Both are needed, because the daemon locks the pidfile before it can accept picks. Another daemon that was started at the same moment also counts.
- **The daemon exited.** `start` then fails at once with the daemon's own error, for example `daemon exited (exit status 1): failed to initialize clipboard: …`.

The error travels through the daemon's stdout. This is a temporary file that `start` creates and deletes right away, while both processes keep it open. When the daemon fails, `runCmd` prints the error there and `start` reads it. The file has no name on disk, so nothing is left behind.

The other ways do not fit:

- **A pipe** breaks when `start` exits, and a later write to it could kill the daemon.
- **The log file** also holds messages from other processes and earlier runs.
- **An exit code** cannot carry the message.

The file stays open and empty for as long as the daemon runs, which costs one open file. Daemon code must therefore **log, and never print to stdout**.

The daemon's stderr goes to the log file, so crash traces end up there.

### Shutdown order

A signal cancels the daemon's context. Then:

1. The IPC server closes the listener and removes the socket file. It does not wait for a pick that is still being handled.
2. `TrackClipboard` and the cleanup goroutine return.
3. The database is closed.
4. The pidfile lock is released last, so that a new daemon cannot start while the old one still uses the database.

The daemon also stops by itself, with an error in the log, when the clipboard watch ends unexpectedly or when 5 saves in a row fail. It does not restart by itself: the next `homie start` does that, for example from a new shell.

### Pidfile lock

A daemon is running when **the pidfile is locked** (`flock`). The pid inside only tells `stop` where to send the signal. If a daemon crashes, the system frees the lock, so an old pid does no harm.

- `Acquire` takes the exclusive lock and writes the pid. It retries for 50 ms, because `Status` can hold its lock for a moment.
- `Status` tries a shared lock, so several checks do not block each other. If the lock is taken, a daemon is running.
- `Release` empties the file and unlocks it, but **does not delete it**. Otherwise a new daemon could lock the file just before the old one deletes it. Its lock would then be on a file that nobody can find, and a second daemon could start.
- `Stop` checks the arguments of the process before it sends the signal, because the pid could belong to another program by now.

## 5. IPC

The socket `homie.sock` is next to the pidfile. Each connection carries one request and one response.

| Part | Format |
|---|---|
| Frame | 4 bytes of length (big-endian), then the content, 16 MiB at most |
| Request | The text to put on the clipboard |
| Response | Empty for success, otherwise the error text |

- Each connection has its own goroutine and a limit of 5 s, on both sides. The limit does not stop a pick that is already being handled.
- `Listen` replaces a leftover socket file. This is safe because the daemon already holds the pidfile lock, so no other daemon uses that socket.
- The socket has mode 0600, so only the user can connect.
- If the command cannot connect, it returns `ErrDaemonUnavailable`, which suggests `homie restart`.

There is one request type and no version number. After an update, `homie restart` makes the daemon run the same version as the commands.

## 6. Clipboard

### Backends

go-clipx picks one when the daemon starts and keeps it:

| Session | Backend | Changes are |
|---|---|---|
| Wayland with a data-control protocol (KDE, Sway, Hyprland) | Wayland | reported as they happen |
| Wayland without it (some GNOME versions) | X11, through XWayland | reported as they happen |
| X11 | X11 | reported as they happen |
| macOS | NSPasteboard | checked every 250 ms |

`Clipboard` is the interface that the daemon uses, and `OsClipboard` is the real clipboard. Tests use a fake one.

### Watching

`RunDaemon` starts things in this order:

1. **The IPC server**, so that picks work even if the next steps are slow.
2. **`Watch`**, so that no copy is missed during step 3.
3. **`saveCurrent`**, which saves the text that was on the clipboard before the daemon started, because `Watch` does not report it. It has 1 s in total and skips the text on any failure.
4. **`TrackClipboard`**, which handles every reported change until the daemon stops.

### One save path

`HandleSelection` does not save. `Watch` also reports Homie's own picks, so `TrackClipboard` saves them like any other copy. Each pick is saved once, and in the order in which the clipboard changed.

The save follows shortly after the command has returned. A pick that is replaced before `Watch` has read it is not saved.

On Linux, picking the text that is already on the clipboard saves nothing. It is normally at the top already (see [section 12](#12-known-limitations-and-caveats)).

### Passwords

Password managers can mark a copy as secret: `x-kde-passwordManagerHint` on Linux, `org.nspasteboard.ConcealedType` or `TransientType` on macOS. Homie does not save marked text. If this check fails, go-clipx reports the copy as marked. An app that does not list its formats counts as not marked.

`saveCurrent` makes this check itself: it reads the text, asks for the mark, and reads the text again. If the text changed in between, the answer may belong to the other text, so nothing is saved.

Text that Homie puts on the clipboard carries no mark, so a pick is saved like normal text.

### Failed saves

A failed save is logged and does not stop the daemon. After 5 failures in a row `TrackClipboard` returns an error and the daemon stops, because a daemon that cannot save is of no use. A successful save resets the count. A failed save in `saveCurrent` is only logged and does not count.

Picks do not wait for the database, so they reach the clipboard even if it is busy.

## 7. Storage

One table, `clipboard_items`:

| Column | Content |
|---|---|
| `id` | Primary key |
| `clip_text` | The text |
| `text_hash` | SHA-256 of the text, unique |
| `time_stamp` | Time of the last copy or pick, Unix nanoseconds, indexed |

- **Writing** is one statement: insert, or update `time_stamp` if the hash exists. It cannot create duplicates, even with several writers.
- **Reading** goes page by page, newest first. The next page starts after the last row of the previous one (`(time_stamp, id) < (?, ?)`), not at an offset, so entries saved in the meantime do not shift the pages.
- **WAL mode** lets `homie history` read while the daemon writes. A writer waits up to 3 s for another writer.
- **Connection settings are in the DSN**, so that every connection of the pool gets them. The database path must not contain `?`, because the driver would cut it there.
- **The files have mode 0600.** The history is not encrypted.

Cleanup uses one of two rules:

- `ttl` above 0: delete entries older than that many days.
- Otherwise: when there are more than `threshold` entries, keep the newest `keep`.

The daemon creates the schema, and so does `homie clear`, the only command that changes the database directly. `homie history` only reads.

## 8. History window and paste

`finder.ListHistory` loads the first page (`limit` entries) and opens the go-fzfx window. It loads more when:

- a search finds fewer than `min_search_matches` entries, or
- the user keeps scrolling at the end of the list while the search field is empty.

One goroutine loads the pages and adds them to the list while the window is open. A read/write lock protects the list, because go-fzfx reads it at the same time. While a search is still loading pages, the preview stays empty, so that weak first matches do not flash by. `ListHistory` waits for the goroutine before it returns, so the caller can close the database safely. To stop it, `ListHistory` closes the channel on which the go-fzfx callbacks ask for more pages. A callback after that would crash Homie, so this relies on go-fzfx calling none after the window has closed.

Several picked entries are joined with spaces.

`--paste` then delivers the text in one of two ways:

- **In a shell**, it is printed to stdout. The key bindings from `homie shell` put it into the command line at the cursor.
- **In a tmux popup**, stdout would go to the popup. The key binding sets `HOMIE_TARGET_PANE`, and `pasteText` pastes into that pane through a tmux buffer.

Nothing else may be printed to stdout by `homie history`, because it would end up in the user's command line.

## 9. Config, logs and paths

**Config** is read from `~/.homierc` at the start of every command. The daemon reads it once, so changes to its settings need `homie restart`. Values out of range are replaced by defaults, and the daemon logs a warning. All keys are in [docs/homierc.md](docs/homierc.md).

**Logs** go to one file, shared by the daemon and the commands. The daemon empties it at startup and at every cleanup if it is larger than 1 MiB. Every process opens it in append mode, so the others keep writing correctly after that. An error that ends a command goes to both stderr and the log.

**Paths** are listed in [AGENTS.md](AGENTS.md#paths-and-config). The pidfile and socket cannot be configured, because every command must find the same ones.

## 10. Design rules

Check these before changing the code they concern.

**Daemon**

- Only the daemon writes to the clipboard.
- Daemon code logs. It never prints to stdout, except for the final error in `runCmd`.
- The pidfile is never deleted, only emptied.
- The pidfile lock is taken first and released last.
- The socket is opened only while holding the pidfile lock.
- `SIGTERM` is sent only after checking that the process is `homie run`.

**Clipboard and history**

- Only what `Watch` reports is saved, plus the text present at startup. The pick handler never saves.
- Text marked as a password, or possibly marked, is not saved.
- A slow or failed save does not delay a pick or make it fail.
- The daemon accepts picks before it starts to watch or read the clipboard, because both can be slow.

**Privacy**

- Clipboard text never appears in logs or errors, nor does anything derived from it, such as hashes or the first characters. Lengths, ids and counts are fine.
- Files get mode 0600 and new directories 0700.

**Storage and history window**

- Pages follow the last row that was read, never an offset.
- Settings that belong to a connection go in the DSN.
- The page loader has stopped before the database is closed.
- `homie history` prints nothing but the pasted text to stdout.

## 11. Limits and timeouts

| What | Value | Where |
|---|---|---|
| `start` or `stop` waits for the daemon | 3 s, checked every 100 ms | `internal/daemon` |
| Retry for the pidfile lock or pid | 50 ms, every 5 ms | `internal/daemon` |
| Check whether the socket is ready | 100 ms | `internal/daemon` |
| Connect to the daemon | 1 s | `internal/ipc` |
| One request, on each side | 5 s | `internal/ipc` |
| Largest text sent to the daemon | 16 MiB | `internal/ipc` |
| Wait after a failed accept | 100 ms | `internal/ipc` |
| Saving the text present at startup | 1 s | `internal/clipboard` |
| Failed saves in a row before the daemon stops | 5 | `internal/clipboard` |
| Wait for a locked database | 3 s | `internal/storage` |
| Database connections per process | 2, renewed after 5 min | `internal/storage` |
| Log size before it is emptied | 1 MiB | `cmd` |
| Check for changes on macOS, and on X servers without the XFIXES extension | 250 ms | go-clipx |
| Reading a copy on X11 and Wayland | 2 s without data, 10 s in total | go-clipx |
| Password check on X11 | 3 tries of 1 s | go-clipx |
| Reconnecting to the X server or Wayland | about 1 s | go-clipx |
| Paste that makes no progress, on Wayland only after the text was replaced | 5 s | go-clipx |

## 12. Known limitations and caveats

- **Only text is saved**, not images or files. The primary selection (select and middle-click) is not watched.
- **Very quick copies can be missed.** On macOS, a copy that is replaced within 250 ms may not be seen. On Linux, this happens if it is replaced before Homie has read it.
- **A search may not show older matches.** It looks only through the pages loaded so far, and loads more only while it finds fewer than `min_search_matches` entries (default 1).
- **Passwords without a mark are saved** like any other text. On X11 and GNOME, a marked password can lose its mark when its app quits, because another program may take over the text without it.
- **On Linux, text picked from Homie can no longer be pasted after the daemon stops**, unless another clipboard manager has kept a copy. (This is normal on Linux, where copied text stays in the program that copied it.) The text is still in the history.
- **Text that is on the clipboard before the daemon starts is not saved** if its app needs more than 1 s to hand it over.
- **A pick or `homie write` text that is replaced almost at once may not be saved.** It is saved only when `Watch` has read it. See [One save path](#one-save-path).
- **On Linux, text that is the same as the last one `Watch` saw is not saved again.** After `homie clear` or a failed save, it is missing from the history until something else has been copied and the text is then copied again.
- **A pick can be reported as failed although it worked**, if the clipboard is slow for more than 5 s.
- **`homie start` does nothing if the daemon runs but its socket is gone.** `homie status` shows this, and `homie restart` fixes it.
- **The daemon stays with the display it started on.** If it outlives the desktop session, run `homie restart` in the new one.
