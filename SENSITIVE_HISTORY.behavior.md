# Sensitive history — current behavior (S1 + S1b)

## On copy (daemon or `homie write`)

1. If `sensitive_detect` is **on** (default), text is checked for **known secret shapes** (API tokens, PEM private keys, labelled passwords, JWTs, etc.). Bare unmarked passwords are **not** flagged.
2. If it matches:
   - `sensitive_action: store_short` (default) → store with `sensitive=1`
   - `sensitive_action: skip` → don’t store
3. If detect is **off**, or text is normal → store as usual (`sensitive=0`).

## History UI

- Sensitive rows show as **`[sensitive]`** (list + preview).
- Selecting still **pastes the real text** while the row exists.

## Auto-clear

- Rows with `sensitive=1` older than `sensitive_ttl_seconds` (default **30**, clamp 10–300) are deleted.
- Cleanup: once at daemon start, then about every **10s**.
- A tick is **skipped** if a watch write landed in the last **1s** (avoid fighting a hot write).

## Writes under load

- If SQLite is briefly busy/locked, **Write retries** with short backoff so new copies are less likely to be dropped.

## Still true / not done

- DB stays **plaintext** on disk (`0600` only). No encryption yet.
- No Wayland `CLIPBOARD_STATE` skip yet.
- Homie is not a vault: unmarked secrets can still be stored like normal clips.

See also `SENSITIVE_HISTORY.plan.md` for delivery steps and future work.
