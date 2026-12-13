package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"stack/internal/mux"
	"stack/internal/session"
	"stack/internal/store"
)

// Run the actual backend against a private multiplexer stub. Never contact
// the real server or use the developer's stack data.
func hookMux(t *testing.T, kind, script string) func(command, payload string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("TERM_PROGRAM", kind)
	t.Setenv("TMUX", "/tmp/test,123,0")
	t.Setenv("TMUX_PANE", "%0")
	t.Setenv("REX_BLOCK", "caller")
	t.Setenv("REX_SERVER", "server")
	t.Setenv("CODEX_THREAD_ID", "inherited")
	stub := "#!/bin/sh\necho \"$*\" >> \"$HOME/log\"\n" + script
	if err := os.WriteFile(filepath.Join(dir, kind), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	return func(command, payload string) string {
		t.Helper()
		log := filepath.Join(dir, "log")
		if err := os.WriteFile(log, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := codexHook(command, strings.NewReader(payload)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

func TestCodexStart(t *testing.T) {
	run := hookMux(t, "tmux", `
case "$1" in
  list-panes) echo "%0 100 30"; if [ -n "$PANEL" ]; then echo "%2 @1 1"; fi ;;
  display-message) echo "100 30" ;;
  split-window) echo "%2" ;;
esac`)
	const payload = `{"hook_event_name":"SessionStart","source":"resume","session_id":"thr_1"}`
	if calls := run("codex-start", payload); calls != "" {
		t.Fatalf("empty stack: %s", calls)
	}
	dir, err := session.Dir("thr_1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Push(dir, "backlog", "topic"); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"startup", "resume", "compact", "clear", "fork"} {
		calls := run("codex-start", strings.Replace(payload, "resume", source, 1))
		want := source == "startup" || source == "resume"
		if strings.Contains(calls, "split-window") != want || strings.Contains(calls, "thr_1") != want {
			t.Errorf("source %q: %s", source, calls)
		}
	}
	t.Setenv("PANEL", "1")
	if calls := run("codex-start", payload); strings.Count(calls, "\n") != 1 || !strings.HasPrefix(calls, "list-panes -t %0 ") {
		t.Fatalf("expected only a scoped panel check: %s", calls)
	}
	t.Setenv("TMUX_PANE", "")
	t.Setenv("PANEL", "")
	if spawned, err := mux.EnsureRunning("thr_1"); spawned || err != nil {
		t.Fatalf("target-less auto-spawn: spawned=%v err=%v", spawned, err)
	}
	if calls := run("codex-start", payload); calls != "" {
		t.Fatalf("missing pane: %s", calls)
	}
}

func TestCodexEnd(t *testing.T) {
	for _, kind := range []string{"tmux", "rex"} {
		t.Run(kind, func(t *testing.T) {
			stub := `if [ "$1" = list-panes ]; then echo "%2 @1 1"; echo "%3 @1 1"; fi`
			panel, closeCmd := "%2", "kill-pane -t %2"
			if kind == "rex" {
				panel, closeCmd = "panel", "block close -s caller panel"
				stub = `echo '{"windows":[{"window_id":"one","layers":[{"blocks":[{"block_id":"caller"},{"block_id":"panel","label":"stack-tui"}]}]},{"window_id":"two","layers":[{"blocks":[{"block_id":"elsewhere","label":"stack-tui"}]}]}]}'`
			}
			run := hookMux(t, kind, stub)
			const end = `{"hook_event_name":"SessionEnd","session_id":"thr_1","reason":"other"}`
			for _, invalid := range []string{"{", end + "{}", strings.Replace(end, "thr_1", "..", 1), strings.Replace(end, "SessionEnd", "SessionStart", 1)} {
				if calls := run("codex-end", invalid); calls != "" {
					t.Fatalf("invalid payload: %s", calls)
				}
			}
			check := func(want bool) {
				t.Helper()
				calls := run("codex-end", end)
				if strings.Contains(calls, closeCmd) != want || strings.Count(calls, "\n") != 1+strings.Count(calls, closeCmd) {
					t.Fatalf("want close=%v, got %s", want, calls)
				}
			}
			check(false) // No registered panel.
			e := mux.NewEntry()
			if e.Start == "" {
				t.Skip("process start time unavailable")
			}
			e.Mux, e.Pane, e.Session = kind, panel, "different-thread"
			save := func() {
				if err := e.Save(); err != nil {
					t.Fatal(err)
				}
			}
			save()
			check(false) // Delayed SessionEnd after another thread took over.
			e.Session, e.Pane = "thr_1", "elsewhere"
			save()
			check(false) // Same thread, another window.
			e.Pane = panel
			save()
			check(true)
			if err := e.RequestSession("new-target"); err != nil {
				t.Fatal(err)
			}
			check(false) // Another retarget is in progress.
		})
	}
}

func TestCloseScope(t *testing.T) {
	hookMux(t, "tmux", `if [ "$1" = list-panes ]; then echo "%2 @1 1"; echo "%3 @1 1"; fi`)
	entry := mux.NewEntry()
	if entry.Start == "" {
		t.Skip("process start time unavailable")
	}
	entry.Mux, entry.Pane, entry.Session = "tmux", "%2", "thread"
	if err := entry.Save(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		codex, claude string
		args          []string
		wantClosed    int
	}{
		{"thread", "", nil, 1},
		{"different", "", nil, 0},
		{"", "", []string{"--session", "thread"}, 1},
		{"thread", "claude", []string{"--session", "thread"}, 1},
		{"thread", "claude", nil, -1},
		{"", "", []string{"--session", ""}, -1},
		{"", "claude", nil, 2},
		{"", "", nil, 2},
	} {
		t.Setenv("CLAUDE_CODE_SESSION_ID", tc.claude)
		t.Setenv("CODEX_THREAD_ID", tc.codex)
		log := filepath.Join(os.Getenv("HOME"), "log")
		if err := os.WriteFile(log, nil, 0600); err != nil {
			t.Fatal(err)
		}
		err := cmdTUI(append([]string{"close"}, tc.args...))
		calls, readErr := os.ReadFile(log)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if tc.wantClosed < 0 {
			if err == nil || len(calls) != 0 {
				t.Errorf("%+v: expected failure without mux calls, got %v %s", tc, err, calls)
			}
			continue
		}
		if err != nil || strings.Count(string(calls), "kill-pane") != tc.wantClosed ||
			strings.Contains(string(calls), "list-panes -s") != (tc.wantClosed == 2) {
			t.Errorf("%+v: unexpected close: %v %s", tc, err, calls)
		}
	}
}
