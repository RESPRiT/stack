# stack — agent instructions

## Versioning

Pre-1.0 the version format is `0.MINOR.PATCH` (currently `0.2.x`), held in
the `Version` constant in `main.go` and surfaced in both the TUI header and
`stack version`.

**Bump the patch generously.** Any commit that ships user-visible behavior
— a new subcommand, a default change, a UX tweak, a bugfix that changes CLI
output, a new TUI element, a different error message — should bump `Version`
by one patch in the same commit. Mention the bump in the commit body.

Don't bump for:

- Pure refactors that preserve behavior (variable renames, code moves,
  package reshuffles).
- Documentation, wiki, or comment-only changes.
- Test-only additions that don't change shipped behavior.

If you forget a bump on a behavior-changing commit, the next such commit can
include two bumps in its message; record both `Version` deltas in the body
so the changelog stays honest.

Minor bumps (`0.X` → `0.X+1`) are user-driven — typically a release boundary
or a coherent surface change. Don't auto-bump minor.

## Dev loop

Default to HMR. At the start of any session that involves TUI iteration,
turn the watcher daemon on:

```
stack hmr on
```

Each `.go` save triggers a debounced `go install .` and signals each
opted-in TUI panel to re-exec onto the new binary within ~600 ms — no
need for manual `go install` + `stack close && stack open` cycles. Build errors stream to
`~/.stack/hmr.log`; if the TUI stops updating after a save, tail the log.

Only fall back to manual rebuild when:

- The change is non-TUI (CLI subcommand, internal package called by
  another CLI surface) — HMR reloads the TUI but doesn't affect CLI
  invocations that aren't in a watched pane.
- You need the `go install` error directly in your tool output (e.g.,
  to paste into a reply or reason about the failure inline).
- You're intentionally testing the pane lifecycle itself (close/open,
  reflow, auto-spawn) and need a known-good binary to start from.

Toggle from inside the TUI via the `h` keybind; toggle from a shell via
`stack hmr` (no arg = toggle, `on`/`off`/`status` are explicit).

## Multiplexers

The panel works in tmux and Rex; `internal/mux` detects the innermost one
(`TERM_PROGRAM` breaks ties when one runs inside the other) and gives the
rest of stack one `Backend`. Things to know when touching the panel:

- **The TUI places itself.** There are no multiplexer hooks: on a resize
  the panel measures its window (debounced) and, only if the *window*
  changed size, moves its live pane (`move-pane` / `session.move_block`)
  or snaps its size. Pane-only resizes — the user dragging the border,
  the panel's own resizes — are ignored on purpose. `stack tui reflow`
  forces a reflow by signal.
- **Other processes reach a TUI by signal, not through the multiplexer.**
  Each TUI registers in `~/.stack/panels/<pid>.json` (session, HMR
  opt-in, pane and server, plus the process start time so a reused pid
  is never signalled) and is that file's only writer. `SIGUSR1` re-execs
  it (HMR; resume-retarget, which first leaves a `<pid>.session`
  override); `r` takes the same re-exec path in-process. `SIGUSR2`
  forces a reflow.
- **Rex specifics.** Panels are found by the block label `stack-tui`,
  always scoped to a window. Rex reports no window size in cells and sizes
  splits by ratio: window size is fitted from the panel's and main pane's
  cells and fractional rects, modelling the few cells each pane loses to
  chrome (`solveAxis`). The fitted chrome is cached per server in
  `~/.stack/rex-chrome.json`, so a panel spawned beside a lone agent pane
  (one pane, nothing to fit) still lands at its exact size, and reflow
  skips the resize when the pane is already on target. Rex.app's
  "Autobalance splits" setting rebalances new splits to 50/50 after the
  fact (a known Rex bug), so the panel briefly shows at half width while
  it's on. Cell sizes only update once a client renders the
  window, so a hidden window's panel waits for its next resize. Rex blocks
  don't inherit the spawner's environment — pass everything as flags.

## Verifying TUI changes

After any code change that affects what the Bubble Tea TUI renders, capture
the pane and read the output back:

```
tmux capture-pane -t <pane-id> -p | cat -n     # tmux
rex capture -b <block-id> | cat -n             # Rex
```

`cat -n` numbers the lines so layout shifts are obvious — off-by-one gap
rows, missing blank separators between sections, wrong scroll offsets, the
empty-state vs non-empty-state divergence all show up immediately. Counting
the rows in the diff between what `View()` emits and what the multiplexer
actually shows has caught several layout bugs in this codebase. The cost is one bash call;
the alternative is shipping a layout bug and finding out from a user.

Capture both states when the change touches a conditional path (e.g., the
empty-stack branch differs from the non-empty one) — verifying only the
"easy" state lets the broken one ship.
