package mux

import (
	"os"
	"testing"
)

func TestCodexRexSafe(t *testing.T) {
	daemon := []string{"app-server", "--listen", "unix://", "--managed-daemon"}
	for _, tc := range []struct {
		name      string
		ancestors [][]string // nearest first; nil entries represent non-Codex processes
		safe      bool
	}{
		{"shared hook", [][]string{daemon}, false},
		{"options before subcommand", [][]string{{"--profile", "default", "app-server", "--managed-daemon"}}, false},
		{"shared tools", [][]string{nil, nil, daemon, {"--no-daemon"}}, false},
		{"standalone nested", [][]string{nil, {"--no-daemon"}, daemon}, true},
		{"unmanaged app server", [][]string{{"app-server", "--listen", "stdio://"}}, true},
		{"ordinary interactive", [][]string{{}}, true},
		{"mention in prompt", [][]string{{"--no-daemon", "explain", "app-server", "--managed-daemon"}}, true},
		{"manual", [][]string{nil, nil}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pid := len(tc.ancestors) + 1
			got := codexRexSafe(pid, func(p int) (int, []string, error) {
				return p - 1, tc.ancestors[pid-p], nil
			})
			if got != tc.safe {
				t.Errorf("safe = %v, want %v", got, tc.safe)
			}
		})
	}
}

func TestCodexRexUnknownAncestry(t *testing.T) {
	for name, inspect := range map[string]func(int) (int, []string, error){
		"unreadable": func(int) (int, []string, error) { return 0, nil, os.ErrPermission },
		"cycle":      func(p int) (int, []string, error) { return 5 - p, nil, nil },
	} {
		if codexRexSafe(3, inspect) {
			t.Errorf("accepted %s ancestry", name)
		}
	}
}
