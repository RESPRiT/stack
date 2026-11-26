package main

import (
	"flag"
	"fmt"

	"stack/internal/mux"
	"stack/internal/session"
)

// cmdOpen implements `stack tui open [--session <id>]`: spawn the
// @stack-tui pane for the session, idempotently. Callers that want a
// conditional open (e.g. only when there is something to show) compose
// it with `stack depth`.
func cmdOpen(args []string) error {
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	sess := fs.String("session", "", "session id (default: $CLAUDE_CODE_SESSION_ID or newest)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("open takes no positional args (got %q)", fs.Arg(0))
	}

	b := mux.Current()
	if b == nil {
		fmt.Println("(not inside tmux or Rex; nothing to open — run `stack tui` in a terminal instead)")
		return nil
	}

	id, _, err := session.ResolveOrCreate(*sess)
	if err != nil {
		return err
	}

	panels, err := b.Panels(mux.ScopeWindow)
	if err != nil {
		return err
	}
	if len(panels) > 0 {
		fmt.Println("TUI pane already open")
		return nil
	}
	if err := mux.EnsureRunning(id); err != nil {
		return err
	}
	fmt.Printf("opened TUI pane for %s\n", id)
	return nil
}
