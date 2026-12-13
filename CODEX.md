# Stack in Codex

Run `stack push "Investigate test failures"`, `stack ls`, and `stack pop` in a
Codex shell. Stack uses `CODEX_THREAD_ID` to keep each thread's topics under
`~/.stack/sessions/<thread-id>/`. The agent sees the same focus header and
reply reminder as in Claude Code.

An explicit `--session` after the subcommand wins. If a nested agent inherits
both `CLAUDE_CODE_SESSION_ID` and `CODEX_THREAD_ID` and they disagree, Stack
requires an explicit choice. For example, in a Codex shell use
`stack ls --session "${CODEX_THREAD_ID:?}"`. Without either agent variable,
Stack retains its existing manual test and newest-session fallbacks.

## Optional panel hooks

These commands read the corresponding Codex hook event as JSON on stdin.
Configure them once, either directly in Codex or through a hook dispatcher.

| Event | Command | Effect |
| --- | --- | --- |
| SessionStart | `stack hook codex-start` | On startup and resume, open a nonempty stack when the window has no panel. |
| SessionEnd | `stack hook codex-end` | Close a live, registered panel for the ending thread in the caller's window. |

The hooks identify the thread by the event's `session_id`. Both need the
caller's tmux pane or Rex block. SessionEnd can arrive after another thread
has taken over, so the hook leaves unrelated, unregistered and retargeting
panels alone. If a panel remains after a crash or missed event, press `q`
in that panel. Use `stack tui open` to open the current thread's panel. In Codex,
`stack tui close` closes only that thread's registered panel in this window.
Outside Codex, pass `stack tui close --session <id>` for the same scope.
A plain close outside Codex retains the existing behavior of closing all
panels in the current multiplexer session.

Keep `stack hook session-start` and `stack hook session-end` for Claude Code.
They have different lifecycle semantics and can retarget or close other
panels in the same window.

## Rex and the Codex daemon

A shared Codex background server can retain the Rex block of a different
client. Stack 0.2.13 checks the nearest Codex ancestor before using that
block. A managed daemon or an unreadable process tree disables Rex panel
actions for that command. Topic data stays available by thread ID. This
check uses `/bin/ps` and does not record command lines.

For automatic panel placement, launch `codex --no-daemon` in the intended
Rex pane. From an ordinary shell in that window, you can also run
`stack tui open --session <thread-id>` or `stack tui close --session <thread-id>`.
