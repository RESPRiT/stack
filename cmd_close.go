package main

import (
	"flag"
	"fmt"

	"stack/internal/mux"
)

func cmdClose(args []string) error {
	fs := flag.NewFlagSet("close", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("close takes no positional args (got %q)", fs.Arg(0))
	}

	n, err := closePanels(mux.ScopeSession)
	if err != nil {
		return err
	}
	switch n {
	case 0:
		fmt.Println("(no TUI pane open)")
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
