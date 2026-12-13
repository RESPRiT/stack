package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"stack/internal/mux"
)

// hookInput is the SessionStart/SessionEnd payload Claude Code writes
// to stdin. Only the fields stack reads are declared; extras are
// ignored. Source is set on SessionStart, Reason on SessionEnd.
type hookInput struct {
	SessionID string `json:"session_id"`
	Source    string `json:"source"`
	Reason    string `json:"reason"`
}

func cmdHook(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("hook requires a subcommand (e.g. session-start)")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "codex-start", "codex-end":
		if len(rest) != 0 {
			return fmt.Errorf("hook %s expects JSON on stdin and no arguments", sub)
		}
		return codexHook(sub, os.Stdin)
	case "session-start":
		return cmdHookSessionStart(rest)
	case "session-end":
		return cmdHookSessionEnd(rest)
	default:
		return fmt.Errorf("unknown hook subcommand %q", sub)
	}
}

// cmdHookSessionStart reacts to Claude Code's SessionStart event so the
// stack panel stays consistent with the user's session state:
//
//   - source=clear  → dismiss the panel in the firing Claude Code's
//     window. /clear rolls a NEW session_id on each fire (the
//     docs are silent on this; verified empirically as of mid-2026), so
//     matching on session_id against the panel's session breaks.
//     Scoping by window proximity to the firing Claude Code pane gives
//     the right result without disturbing instances in adjacent
//     windows.
//   - source=resume → retarget the panel to the resumed session id so it
//     shows the right stack. Also scoped to the firing pane's window.
//   - source=startup|compact → no-op. Whether a starting session gets a
//     panel is the user's policy, expressed in their own SessionStart
//     hook by composing `stack depth --total` with `stack tui open`;
//     compact preserves the session so the panel is already correct.
//
// All branches are best-effort and silent on stdout — SessionStart hook
// output is injected as context, and the panel side-effects don't need
// to surface in the conversation. Each fire is logged to ~/.stack/hook.log
// (best-effort, append-only) so SessionStart-driven bugs are diagnosable
// after the fact.
func cmdHookSessionStart(args []string) error {
	fs := flag.NewFlagSet("hook session-start", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		return nil
	}
	var input hookInput
	if err := json.Unmarshal(raw, &input); err != nil {
		logHookFire("parse-error", "", err.Error(), raw)
		return nil
	}

	var n int
	var actErr error
	switch input.Source {
	case "clear":
		n, actErr = closePanels(mux.ScopeWindow)
	case "resume":
		if input.SessionID != "" {
			n, actErr = retargetPanels(input.SessionID)
		}
	}
	logHookFire(input.Source, input.SessionID, hookContext(n, actErr), raw)
	return nil
}

// cmdHookSessionEnd reacts to Claude Code's SessionEnd event so the
// stack panel doesn't outlive its parent session:
//
//   - reason=resume → no-op. The session is being saved so another can
//     be resumed in its place; the SessionStart resume branch retargets
//     the panel, and closing here would race it and lose the pane.
//   - any other reason (clear, logout, prompt_input_exit, other, …) →
//     dismiss the panel in the firing Claude Code's window. The
//     clear case is redundant with the SessionStart clear branch but
//     idempotent; defaulting unknown reasons to close keeps the
//     invariant simple: the pane never outlives the session.
//
// Same conventions as session-start: best-effort, silent on stdout
// (SessionEnd output is ignored anyway), every fire logged to
// ~/.stack/hook.log.
func cmdHookSessionEnd(args []string) error {
	fs := flag.NewFlagSet("hook session-end", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		return nil
	}
	var input hookInput
	if err := json.Unmarshal(raw, &input); err != nil {
		logHookFire("end/parse-error", "", err.Error(), raw)
		return nil
	}

	var n int
	var actErr error
	if input.Reason != "resume" {
		n, actErr = closePanels(mux.ScopeWindow)
	}
	logHookFire("end/"+input.Reason, input.SessionID, hookContext(n, actErr), raw)
	return nil
}

// logHookFire appends a one-line trace to ~/.stack/hook.log so we can
// diagnose whether SessionStart events are reaching us and with what
// payload. Best-effort; silent on failure.
func logHookFire(source, sessionID, extra string, raw []byte) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	path := filepath.Join(home, ".stack", "hook.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s source=%q session_id=%q %s raw=%s\n",
		time.Now().Format(time.RFC3339), source, sessionID, extra, string(raw))
}

// hookContext is the hook.log detail for one fire: what was acted on,
// and the firing pane in whichever multiplexer it runs.
func hookContext(n int, err error) string {
	kind, pane := mux.None, ""
	if b := mux.Current(); b != nil {
		kind, pane = b.Kind(), b.Pane()
	}
	return fmt.Sprintf("n=%d err=%v mux=%s pane=%q", n, err, kind, pane)
}

// retargetPanels points the panel in the caller's window at
// newSessionID, so the panel follows a /resume into a different Claude
// Code session. A registered panel is retargeted in place: it gets a
// session override (mux.Entry.RequestSession) and re-execs to pick it
// up (mux.SigReexec), keeping its pane. A panel with no registry entry
// (spawned by an older stack) is closed and respawned. Panels already
// on newSessionID are left alone; with no panel this is a no-op — we
// don't spawn a panel the user didn't already have open.
func retargetPanels(newSessionID string) (int, error) {
	b := mux.Current()
	if b == nil {
		return 0, nil
	}
	panels, err := b.Panels(mux.ScopeWindow)
	if err != nil {
		return 0, err
	}
	entries := mux.EntriesFor(b.Kind(), panels)
	bin, err := os.Executable()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range panels {
		e, ok := entries[p.ID]
		if !ok {
			if b.Close(p) == nil && b.Spawn(bin, newSessionID) == nil {
				n++
			}
			continue
		}
		if e.Session == newSessionID {
			continue
		}
		if e.RequestSession(newSessionID) == nil && e.Signal(mux.SigReexec) == nil {
			n++
		}
	}
	return n, nil
}
