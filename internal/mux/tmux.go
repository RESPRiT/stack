package mux

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// tmuxBackend implements Backend with the tmux CLI. Panels are marked
// with the @stack-tui pane option.
type tmuxBackend struct {
	pane string // $TMUX_PANE; empty in a run-shell job or scrubbed env
}

func newTmux() *tmuxBackend { return &tmuxBackend{pane: os.Getenv("TMUX_PANE")} }

func (t *tmuxBackend) Kind() Kind   { return Tmux }
func (t *tmuxBackend) Pane() string { return t.pane }

// target returns the tmux -t arguments that scope a query to this
// process's own pane. Without $TMUX_PANE there is no way to name it and
// the query runs target-less.
//
// The scoping matters because of how tmux resolves a target-less
// command from an unattached client: it uses the pane the command runs
// in only to pick the session, then answers for that session's
// *current* window and active pane. A target-less query from a pane in
// a background window therefore describes the foreground window.
func (t *tmuxBackend) target() []string {
	if t.pane != "" {
		return []string{"-t", t.pane}
	}
	return nil
}

func tmuxOut(args ...string) (string, error) {
	out, err := exec.Command("tmux", args...).Output()
	if err != nil {
		return "", fmt.Errorf("tmux %s: %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (t *tmuxBackend) display(format string) (string, error) {
	args := append([]string{"display-message", "-p"}, t.target()...)
	return tmuxOut(append(args, format)...)
}

func (t *tmuxBackend) IsPanel() bool {
	if t.pane == "" {
		return false
	}
	v, err := tmuxOut("show-option", "-t", t.pane, "-p", "-v", "@stack-tui")
	return err == nil && v == "1"
}

func (t *tmuxBackend) Panels(scope Scope) ([]Panel, error) {
	args := []string{"list-panes"}
	if scope == ScopeSession {
		args = append(args, "-s")
	}
	args = append(args, t.target()...)
	out, err := tmuxOut(append(args, "-F", "#{pane_id} #{window_id} #{@stack-tui}")...)
	if err != nil {
		return nil, err
	}
	var panels []Panel
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && f[2] == "1" {
			panels = append(panels, Panel{ID: f[0], WindowID: f[1]})
		}
	}
	return panels, nil
}

type tmuxPane struct {
	id         string
	cols, rows int
	panel      bool
}

// windowPanes lists the panes in this process's window.
func (t *tmuxBackend) windowPanes() ([]tmuxPane, error) {
	args := append([]string{"list-panes"}, t.target()...)
	out, err := tmuxOut(append(args, "-F", "#{pane_id} #{pane_width} #{pane_height} #{@stack-tui}")...)
	if err != nil {
		return nil, err
	}
	var panes []tmuxPane
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		cols, _ := strconv.Atoi(f[1])
		rows, _ := strconv.Atoi(f[2])
		panes = append(panes, tmuxPane{id: f[0], cols: cols, rows: rows, panel: len(f) > 3 && f[3] == "1"})
	}
	return panes, nil
}

// mainPane is the largest non-panel pane in this process's window, other
// than this process's own. Splitting from it (rather than the active
// pane) keeps a small active pane from clamping the new panel's size.
func (t *tmuxBackend) mainPane() (string, error) {
	panes, err := t.windowPanes()
	if err != nil {
		return "", err
	}
	best := tmuxPane{}
	for _, p := range panes {
		if p.panel || p.id == t.pane {
			continue
		}
		if best.id == "" || p.cols*p.rows > best.cols*best.rows {
			best = p
		}
	}
	if best.id == "" {
		// The only candidate is our own pane (the agent's pane, when
		// spawning from it).
		if t.pane == "" {
			return "", errors.New("no pane to split")
		}
		return t.pane, nil
	}
	return best.id, nil
}

func (t *tmuxBackend) WindowDims() (int, int, bool) {
	out, err := t.display("#{window_width} #{window_height}")
	if err != nil {
		return 0, 0, false
	}
	f := strings.Fields(out)
	if len(f) != 2 {
		return 0, 0, false
	}
	cols, err1 := strconv.Atoi(f[0])
	rows, err2 := strconv.Atoi(f[1])
	return cols, rows, err1 == nil && err2 == nil
}

func (t *tmuxBackend) PaneWidth() (int, bool) {
	out, err := t.display("#{pane_width}")
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(out)
	return n, err == nil && n > 0
}

// splitFlags are the split-window / move-pane flags for a placement:
// top splits the target vertically with the new pane before (above) it;
// right splits horizontally with the new pane after it.
func splitFlags(p Placement, size int) []string {
	if p == Right {
		return []string{"-h", "-l", strconv.Itoa(size)}
	}
	return []string{"-v", "-b", "-l", strconv.Itoa(size)}
}

func (t *tmuxBackend) Spawn(bin, sessionID string) error {
	main, err := t.mainPane()
	if err != nil {
		return err
	}
	cols, rows, _ := t.WindowDims()
	p := Decide(cols, rows)
	size := TopRows
	if p == Right {
		size = RightWidthFor(cols)
	}
	args := append([]string{"split-window", "-d"}, splitFlags(p, size)...)
	args = append(args, "-t", main, "-P", "-F", "#{pane_id}", PanelCommand(bin, sessionID, p))
	paneID, err := tmuxOut(args...)
	if err != nil {
		return err
	}
	if paneID == "" {
		return errors.New("split-window returned no pane id")
	}
	_ = exec.Command("tmux", "set-option", "-t", paneID, "-p", "@stack-tui", "1").Run()
	// remain-on-exit keeps the pane around after the TUI process dies
	// so a crash log stays visible. Useful during development, noisy
	// in normal use (every `q` leaves a "Pane is dead" stub). Gate on
	// STACK_DEBUG so the default UX is the clean one.
	if os.Getenv("STACK_DEBUG") != "" {
		_ = exec.Command("tmux", "set-option", "-t", paneID, "-p", "remain-on-exit", "on").Run()
	}
	return nil
}

func (t *tmuxBackend) Close(p Panel) error {
	return exec.Command("tmux", "kill-pane", "-t", p.ID).Run()
}

func (t *tmuxBackend) Move(p Placement, size int) error {
	if t.pane == "" {
		return errors.New("$TMUX_PANE is not set")
	}
	main, err := t.mainPane()
	if err != nil {
		return err
	}
	if main == t.pane {
		return nil // alone in the window; nothing to move beside
	}
	args := append([]string{"move-pane", "-d"}, splitFlags(p, size)...)
	return exec.Command("tmux", append(args, "-s", t.pane, "-t", main)...).Run()
}

func (t *tmuxBackend) Resize(p Placement, size int) error {
	if t.pane == "" {
		return errors.New("$TMUX_PANE is not set")
	}
	flag := "-y"
	if p == Right {
		flag = "-x"
	}
	return exec.Command("tmux", "resize-pane", "-t", t.pane, flag, strconv.Itoa(size)).Run()
}

// PanelCommand is the shell command line a multiplexer runs in a new
// panel. The session id travels as a flag rather than an environment
// variable because Rex blocks don't inherit the spawner's environment.
func PanelCommand(bin, sessionID string, p Placement) string {
	return strings.Join(shellQuoteAll(PanelArgv(bin, sessionID, p)), " ")
}

// PanelArgv is PanelCommand as an argument vector.
func PanelArgv(bin, sessionID string, p Placement) []string {
	argv := []string{bin, "tui", "--panel", "--placement", p.String()}
	if sessionID != "" {
		argv = append(argv, "--session", sessionID)
	}
	return argv
}

func shellQuoteAll(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return out
}

// RemoveLegacyResizeHooks unsets the tmux hooks older versions of stack
// installed to drive reflow from outside the TUI: window-resized hooks
// (window scope) and client-resized hooks (session scope) that run
// "<bin> tui reflow" or "<bin> reflow". The TUI now reflows itself, so
// left in place they'd only add a second, redundant reflow. No-op
// outside tmux.
func RemoveLegacyResizeHooks(bin string) {
	if Detect() != Tmux {
		return
	}
	session, _ := tmuxOut("show-hooks", "-g")
	window, _ := tmuxOut("show-hooks", "-gw")
	// Unset highest index first so earlier indices stay valid.
	hooks := legacyHooks(session+"\n"+window, bin)
	for i := len(hooks) - 1; i >= 0; i-- {
		h := hooks[i]
		flag := "-gu"
		if strings.HasPrefix(h, "window-resized") {
			flag = "-gwu"
		}
		_ = exec.Command("tmux", "set-hook", flag, h).Run()
	}
}

// legacyHooks returns the hook slots (e.g. "window-resized[1]") in
// show-hooks output whose command references "<bin> tui reflow" or
// "<bin> reflow", in the order they appear.
func legacyHooks(showHooks, bin string) []string {
	markers := []string{bin + " tui reflow", bin + " reflow"}
	var out []string
	for _, line := range strings.Split(showHooks, "\n") {
		if !strings.HasPrefix(line, "window-resized") && !strings.HasPrefix(line, "client-resized") {
			continue
		}
		for _, m := range markers {
			if strings.Contains(line, m) {
				if slot := hookSlot(line); slot != "" {
					out = append(out, slot)
				}
				break
			}
		}
	}
	return out
}

// hookSlot extracts "name[N]" from a show-hooks line
// ("window-resized[0] run-shell …").
func hookSlot(line string) string {
	f := strings.Fields(line)
	if len(f) == 0 || !strings.Contains(f[0], "[") {
		return ""
	}
	return f[0]
}
