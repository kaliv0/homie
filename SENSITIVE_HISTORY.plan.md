# Sensitive clipboard history — Homie plan

Clipman-style privacy hygiene for Homie: detect known secret shapes on write, keep them briefly (or skip), auto-delete, mask in the history UI. Encryption and Wayland `CLIPBOARD_STATE` stay future work.

**Threat model (v1):** shrink how long passwords/tokens sit in plaintext `homie.db`. Not a vault. A running daemon can still see the live clipboard. File mode `0600` remains the baseline for local files.

**Detector bias (Clipman):** false positive → data loss (row deleted after short TTL). False negative → secret remains in a local `0600` DB. Match **concrete shapes only**. No entropy / “looks like a password” guessing. Do not flag bare unmarked passwords or public/publishable keys.

---

## Delivery glance

| Step | Status | Slice |
|------|--------|-------|
| S1 | Done | Detector + schema + config + write path + daemon auto-clear + mask in finder |
| S1b | Done | Write retry on busy + idle-gated / slower sensitive sweep |
| S2 | Pending | Wayland `CLIPBOARD_STATE=sensitive` (postponed) |
| S3 | Pending | Field-level AEAD encryption at rest |
| S4 | Pending | Optional SQLCipher whole-DB encryption |
| S5 | Pending | Pins, pause recording, richer UX |

**Next:** S2 (postponed). Optional S1b follow-ups stay under S1b; not a new step.

One Homie pipeline slice per run. User owns git commits. Never push from agents.

---

## S1 — Heuristic sensitive + short auto-clear (done)

### Why

Clipboard history often captures tokens, PEM keys, labelled passwords, and similar. Most managers stay plaintext and invest in skip/filter/TTL first. Homie should do the same before encryption.

### Work

1. **`internal/sensitive`** — pure `IsSensitive(text string) bool`.
   - Scan only the first 64 KiB (`min(len, 64<<10)`). Oversized clips are not sensitive solely due to size.
   - Known shapes: vendor token prefixes, PEM private keys, JWTs (JOSE header check), labelled `password=` / `secret:` style keys (avoid prose false positives), `Authorization` / Bearer headers, credential URLs, card numbers (Luhn + issuer), TOTP / otpauth, a few CLI password forms.
   - Skip public keys and bare unlabelled passwords.
   - Table-driven tests (hits + non-hits). Bounded / linear-time patterns. No `regexp` with catastrophic backtracking on unbounded input.

2. **Schema** — `clipboard_items.sensitive INTEGER NOT NULL DEFAULT 0`.
   - Fresh `CREATE TABLE` includes `sensitive`. Existing DBs: idempotent `ALTER TABLE ... ADD COLUMN` (tolerate already-exists).
   - **Migrate on every DB open path** (`homie run`, `homie history`, `homie write`, clear) — today `AutoMigrate` runs only in `runProcess`; history/write would `SELECT` a missing column after upgrade until the daemon restarts. Prefer migrate inside `openDB` / `NewRepository` once.
   - `ClipboardItem` gains `Sensitive bool` (map from INTEGER).
   - `Read` selects the column. Dedup (`text_hash`) unchanged for v1.
   - Optional index `(sensitive, time_stamp)` for sweeps — nice-to-have, not required for Done-when.

3. **Write path**
   - Classify **before** persist at call sites (`homie run` watch path **and** `homie write`) via `internal/clipboard.Persist` / `ClassifyWriter`. `cmd/` stays Cobra-only. Do not bury config inside `storage`; storage persists a bool/flag only.
   - When `sensitive_detect` is false: never classify; always persist as `sensitive=0` (normal).
   - Config `sensitive_action` (only when detect on and classify true):
     - `store_short` (default): insert/update with `sensitive=1`.
     - `skip`: do **not** insert and do **not** update; return success (`nil`) so `TrackClipboard` does not tear down the daemon.
   - On dedup hit under `store_short`: refresh `time_stamp` **and** set `sensitive` from the latest classify result (re-copy of a secret restarts the short TTL; re-copy of a now-non-sensitive shape can clear the flag).
   - On dedup hit under `skip` + sensitive: leave any existing row unchanged (v1; no delete-on-skip).

4. **Config (`.homierc`)**

   | Key | Default | Notes |
   |-----|---------|--------|
   | `sensitive_detect` | `true` | Off → no classify; new writes always `sensitive=0` |
   | `sensitive_action` | `store_short` | `store_short` \| `skip`; invalid → default + verbose warn |
   | `sensitive_ttl_seconds` | `30` | Always clamp to **10–300** in `normalize()` (invalid/out-of-range → nearest bound or default 30 + verbose warn). No `0` TTL in S1. |

   Wire through `internal/config` defaults + `normalize()`. Document in `docs/homierc.md` and `examples/.homierc`.

5. **Daemon auto-clear**
   - Periodic sweep while `homie run` is alive (**~2s** ticker): `DELETE` rows with `sensitive=1` and `time_stamp` older than `sensitive_ttl_seconds`.
   - Run once at startup (alongside existing day/`threshold` cleanup), then on the ticker until ctx cancel.
   - Sweep in a **separate goroutine**; never call it from inside the clipboard `Write` hot path. Log sweep errors when verbose.
   - When `sensitive_detect` is false: still sweep rows already marked `sensitive=1` (hygiene for upgrades / prior daemon). New rows will not be marked.
   - Existing `ttl` (days) / `threshold`+`keep` cleanup unchanged. Day/size cleanup may also remove sensitive rows by age/count; that is fine.

6. **Finder / history UX**
   - Mask sensitive rows in **list itemFunc and preview** with the fixed label **`[sensitive]`** (one constant; searchable).
   - Fuzzy search matches the mask label only (itemFunc must not return plaintext). Selecting a masked row still pastes real `ClipText` from the in-memory `ClipboardItem` while the row exists.
   - Preview path must mask too (today preview reads `ClipText` under `RLock`).
   - No pin feature yet → all sensitive rows expire.

7. **Docs** — short note in README or `docs/homierc.md`: Homie is not a vault; known shapes expire quickly; bare passwords may still be stored.

### Done when

- [x] `IsSensitive` package with table tests for hits and safe non-hits (bounded scan)
- [x] DB column `sensitive` migrated on all open paths; Read/Write round-trip including `Sensitive`
- [x] `store_short` + daemon sweep deletes expired sensitive rows; normal rows untouched
- [x] `skip` never persists sensitive clips and returns `nil` (daemon stays up)
- [x] Both watch path and `homie write` honor detect/action
- [x] Config keys defaulted and normalized (TTL 10–300); example + docs updated
- [x] History UI masks list+preview as `[sensitive]`; paste still uses real text until expiry
- [x] `gofmt` + `go test ./...` + `-race` (sweep goroutine + concurrent Write)

### Out of scope (S1)

- `CLIPBOARD_STATE` / `wl-paste --watch`
- Encryption at rest
- Entropy guessing
- App/process blacklist
- Pinning sensitive items past TTL
- Delete-on-skip for an existing same-hash row
- Instant TTL (`0`) or per-item custom TTL

### Critic notes (S1)

Clarifications above are locked for Implementer (ambiguity only). No product-default changes beyond the plan’s stated defaults (`detect=true`, `action=store_short`, `ttl=30`).

---

## S1b — Write retry + idle-gated sensitive sweep (done)

### Why

Missed clipboard writes are worse UX than a sensitive row living a few extra seconds. Sweep every ~2s can contend with `Write` on the shared SQLite pool. Priority: **writes always try hard to land**; cleanup is best-effort and idle-friendly.

### Work

1. **Write retry with backoff**
   - **Where:** retry the **whole** `Repository.Write` (SELECT + INSERT/UPDATE as one attempt). Put the helper in `internal/storage` and call it from `Write` so watch (`Persist` → `Write`) and `homie write` both get retries. Do **not** bury retry only in `ClassifyWriter`. `Persist` stays classify/skip only.
   - **Busy detect:** unwrap with `errors.As` on `mattn/go-sqlite3` busy/locked codes. Avoid string-only matching as the primary check.
   - **Knobs (internal constants, not config):** ~**3–5** attempts; initial backoff **~10ms**; exponential; cap **~100ms**. Non-busy errors return immediately. Exhausted retries → return error (daemon may still exit via `TrackClipboard` — same as today).
   - **`busy_timeout` interaction:** pool already sets `PRAGMA busy_timeout = 3s` per statement. App retries are for remaining transient busy after that wait (or multi-statement races). Keep attempt count low so worst-case Write latency stays bounded (do not multiply into an unbounded loop). Do **not** raise `busy_timeout` in S1b.
   - Table-test the retry helper (success after N busy, fail-fast on non-busy, give-up after max attempts). Injected busy via fake/retry seam preferred over live lock contention.

2. **Slower + idle-gated sweep**
   - Bump sweep interval from ~2s to **`10 * time.Second`** (named const in `cmd`).
   - **Idle window = `1 * time.Second`** (named const). Purpose: **anti-collision** — skip this tick if a daemon watch write succeeded within the last 1s so DELETE does not pile onto a hot Write. Not paste-storm suppression (a 1s window with a 10s tick still sweeps during typical multi-second copy gaps).
   - **`lastWriteAt` ownership:** `cmd/process` (daemon session) owns an `atomic` timestamp. Stamp **only on successful** watch-path Write via a thin `Writer` wrapper around `ClassifyWriter` (or equivalent callback). Pass a read func / pointer into the sweep goroutine. Do **not** store `lastWriteAt` in `Persist` / `storage` / package globals.
   - **`homie write` is a separate process** → cannot share in-memory `lastWriteAt`. No cross-process idle signal in S1b. Mitigations: Write retries + 10s interval. Out-of-process writes may still meet a sweep; accepted.
   - On each tick: if `now - lastWriteAt < idleWindow`, **skip**; else `DeleteExpiredSensitive`.
   - Keep **one cleanup on daemon start** (already present; before sweep goroutine).
   - Sweep still never runs on the Write hot path; busy on DELETE → log if verbose, try next eligible tick.
   - Extract a tiny pure helper for the idle check so table tests do not need a live daemon.

3. **Docs** — brief note in plan/docs if useful: cleanup is best-effort; writes prefer durability. No user-facing config keys for interval/idle/retry in S1b.

### Done when

- [x] `Repository.Write` retries on busy with backoff; tests cover retry success, non-busy fail-fast, and max-attempt give-up
- [x] Sweep interval `10s`; skips when daemon watch write was within idle window `1s`
- [x] Startup sensitive cleanup still runs once
- [x] `go test ./...` + `-race` (shared `lastWriteAt` + sweep)
- [x] No missed-write regression: first busy after `busy_timeout` does not tear down `TrackClipboard` without retries

### Out of scope (S1b)

- Per-item `time.AfterFunc` expiry
- Single DB worker goroutine serialization
- Lazy expire on `history` open
- Changing `sensitive_ttl_seconds` defaults/clamps
- Raising/lowering `PRAGMA busy_timeout`
- Cross-process idle gate for `homie write`
- Config keys for sweep interval / idle window / retry knobs
- Encryption / CLIPBOARD_STATE

### Optional improvements (next)

Follow-ups after S1b MVP. Not this run.

- **Dirty flag:** set when a `sensitive=1` write lands; sweep only if dirty (or always on start); clear after cleanup → fewer no-op DELETEs.
- **Lazy expire on `homie history`:** delete expired sensitive rows when opening history (covers stopped daemon / missed ticks).
- **Verbose busy metrics:** count/log write retries when `verbose` for contention visibility.
- **Opportunistic post-write sweep:** after a successful Write, occasionally delete expired sensitive rows on the same path; ticker becomes backup only.
- **Single DB worker goroutine:** serialize all SQL if BUSY becomes common under load.
- **Per-item expiry timers:** near-exact TTL when product requires it.
- **Wider idle window / config:** only if field evidence wants paste-storm suppression or tunables (product contract → user OK).

### Critic notes (S1b)

Clarifications above are locked for Implementer (ambiguity only). No product-default changes beyond the plan’s stated constants (`interval=10s`, `idle=1s`, retry attempts/backoff as above). Idle gate is anti-collision, not storm suppression.

---

## S2 — Future: Wayland `CLIPBOARD_STATE=sensitive`

**Why:** Prefer not storing marked password-manager copies at all when the compositor/tooling exposes the hint.

**Context:** Homie uses `golang.design/x/clipboard` in-process watch. `CLIPBOARD_STATE` is set by `wl-paste --watch` for its child (cliphist model). Current Homie watcher never sees that env var.

**Possible work**

- Optional Wayland watch backend via `wl-paste --watch` (or native mime `x-kde-passwordManagerHint`).
- On `sensitive`: skip store (or treat as sensitive with immediate policy).
- On `clear` / `nil`: optional delete-last / ignore empty.
- Keep heuristics for X11 and unmarked copies.
- Docs: requires recent wl-clipboard; many native clients still omit the hint.

**Done when (later)**

- [ ] Wayland path honors sensitive hint without regressing X11/`gclip` default
- [ ] Tests or integration notes for `wl-copy --sensitive` when available

---

## S3 — Future: Field-level AEAD encryption

**Why:** Protect stolen/backed-up `homie.db` when secrets were never flagged or TTL already passed.

**Sketch**

- AES-256-GCM or XChaCha20-Poly1305 per `clip_text` blob.
- Master key in OS keyring (Secret Service / KWallet / GNOME Keyring).
- Dedup via keyed HMAC (avoid plain SHA-256 of secrets).
- Decrypt into memory for finder pages; search on decrypted text or keep metadata-only index.
- Migration: encrypt existing rows once; refuse to mint a silent replacement key if keyring fails.
- Config opt-in e.g. `encrypt_history: true`.

**Done when (later)**

- [ ] Ciphertext on disk; key not beside DB
- [ ] History + paste work when unlocked
- [ ] Tests for round-trip, missing key, migration

---

## S4 — Future: SQLCipher (optional alternative)

**Why:** Whole-file opacity including schema/metadata if field-level is not enough.

**Trade-offs vs S3:** packaging/`libsqlcipher` cost; already on cgo via `mattn/go-sqlite3`. Prefer S3 for Homie unless whole-file is a hard requirement.

**Done when (later)**

- [ ] Decision recorded (S3 vs S4 or both)
- [ ] If S4: open path + key/passphrase or keyring; CI/docs for native deps

---

## S5 — Future: Pins, pause, richer UX

- Pause recording (tray/CLI) for sensitive sessions on Linux where app markers are weak.
- Pin items that skip sensitive auto-clear (Clipman keeps pinned).
- Optional `sensitive_action` presets; regex allow/deny lists.
- App blacklist when owner is available.

---

## Pipeline notes

Implement each slice with `.cursor/skills/implement-homie-step`: Critic → Implementer → Reviewer A → Reviewer B → Closer. Parent does not write feature code. Never commit/push from agents.
