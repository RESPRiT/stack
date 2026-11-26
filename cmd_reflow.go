package main

import (
	"flag"
	"fmt"

	"stack/internal/mux"
)

// cmdReflow is `stack tui reflow [--all]`, the manual fallback for the
// TUI's own reflow: it signals each panel (mux.SigReflow) to re-place
// and re-size itself for its window's current dims. With no flag it
// targets the panel in the caller's window; with --all, every running
// panel.
//
// A positional argument is accepted and ignored: tmux window-resized
// hooks installed by older versions run `stack tui reflow <window>`,
// and they should stay silent until the next TUI start removes them.
func cmdReflow(args []string) error {
	fs := flag.NewFlagSet("reflow", flag.ContinueOnError)
	all := fs.Bool("all", false, "reflow every running TUI panel")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return nil // legacy hook invocation
	}

	var targets []mux.Entry
	if *all {
		entries, err := mux.Entries()
		if err != nil {
			return err
		}
		targets = entries
	} else {
		b := mux.Current()
		if b == nil {
			fmt.Println("(not inside tmux or Rex; use --all to reflow every panel)")
			return nil
		}
		panels, err := b.Panels(mux.ScopeWindow)
		if err != nil {
			return err
		}
		for _, e := range mux.EntriesFor(b.Kind(), panels) {
			targets = append(targets, e)
		}
	}
	n := 0
	for _, e := range targets {
		if e.Signal(mux.SigReflow) == nil {
			n++
		}
	}
	fmt.Printf("reflowed %d panel(s)\n", n)
	return nil
}
