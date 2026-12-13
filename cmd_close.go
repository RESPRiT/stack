package main

import (
	"flag"
	"fmt"
	"os"

	"stack/internal/mux"
	"stack/internal/session"
)

func cmdClose(args []string) error {
	fs := flag.NewFlagSet("close", flag.ContinueOnError)
	var id string
	fs.Func("session", "only close the given session's panel in this window", func(value string) error {
		if value == "" {
			return fmt.Errorf("session id must not be empty")
		}
		id = value
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("close takes no positional args (got %q)", fs.Arg(0))
	}

	var n int
	var err error
	if id == "" && os.Getenv("CODEX_THREAD_ID") != "" {
		id, _, err = session.Resolve("")
		if err != nil {
			return err
		}
	}
	if id != "" {
		n, err = closeSessionPanels(id)
	} else {
		n, err = closePanels(mux.ScopeSession)
	}
	if err != nil {
		return err
	}
	switch n {
	case 0:
		if id != "" {
			fmt.Println("(no matching TUI pane in this window)")
		} else {
			fmt.Println("(no TUI pane open)")
		}
	case 1:
		fmt.Println("closed 1 TUI pane")
	default:
		fmt.Printf("closed %d TUI panes\n", n)
	}
	return nil
}

// closePanels closes every stack panel in scope (the caller's window or
// multiplexer session) and returns how many it closed. No-op outside a
// multiplexer.
func closePanels(scope mux.Scope) (int, error) {
	b := mux.Current()
	if b == nil {
		return 0, nil
	}
	panels, err := b.Panels(scope)
	if err != nil {
		return 0, err
	}
	closed := 0
	for _, p := range panels {
		if b.Close(p) == nil {
			closed++
		}
	}
	return closed, nil
}

// Codex can send SessionEnd long after the user switches threads. Only
// close a live TUI registered for this thread in the caller's window on
// this server. Leave legacy panels and in-flight retargets alone.
func closeSessionPanels(id string) (int, error) {
	b := mux.Current()
	if b == nil || b.Pane() == "" {
		return 0, nil
	}
	panels, err := b.Panels(mux.ScopeWindow)
	if err != nil || len(panels) == 0 {
		return 0, err
	}
	closed := 0
	entries := mux.EntriesFor(b.Kind(), panels)
	for _, panel := range panels {
		e, ok := entries[panel.ID]
		if !ok || e.Session != id || e.Start == "" {
			continue
		}
		if next := mux.PendingSession(e.PID); next != "" && next != id {
			continue
		}
		if err := b.Close(panel); err != nil {
			return closed, err
		}
		closed++
	}
	return closed, nil
}
