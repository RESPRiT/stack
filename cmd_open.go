package main

import (
	"flag"
	"fmt"

	"stack/internal/mux"
	"stack/internal/session"
)

// cmdOpen implements `stack tui open [--session <id>]`: spawn the TUI
// pane in the caller's window (tmux or Rex), idempotently. Callers that want a
// conditional open (e.g. only when there is something to show) compose
// it with `stack depth`.
func cmdOpen(args []string) error {
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	sess := fs.String("session", "", "session id (default: $CLAUDE_CODE_SESSION_ID or newest)")
	// `stack tui` falls through here outside a pane with its own flags;
	// --placement only means something to a spawned pane.
	_ = fs.String("placement", "", "ignored (set by the spawner for the pane itself)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("open takes no positional args (got %q)", fs.Arg(0))
	}

	if mux.Detect() == mux.None {
		fmt.Println("(not inside tmux or Rex; nothing to open — run `stack tui` in a terminal instead)")
		return nil
	}

	id, _, err := session.ResolveOrCreate(*sess)
	if err != nil {
		return err
	}

	spawned, err := mux.EnsureRunning(id)
	if err != nil {
		return err
	}
	if !spawned {
		fmt.Println("TUI pane already open")
		return nil
	}
	fmt.Printf("opened TUI pane for %s\n", id)
	return nil
}
