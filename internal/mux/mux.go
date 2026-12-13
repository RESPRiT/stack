// Package mux is stack's terminal-multiplexer layer. It detects whether
// the process runs in tmux or Rex and gives the rest of stack one
// Backend for spawning, finding, moving, resizing and closing the
// `stack tui` panel, whichever multiplexer that is.
//
// Every Backend method is relative to "this process's pane" ($TMUX_PANE
// or $REX_BLOCK): from the agent's shell or a hook that is the Claude
// Code pane, and inside the TUI it is the panel itself.
//
// All operations are best-effort: if no multiplexer is detected, or any
// multiplexer command fails, the caller's primary action (push, hook) is
// never blocked.
package mux

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Kind names a multiplexer.
type Kind int

const (
	None Kind = iota
	Tmux
	Rex
)

func (k Kind) String() string {
	switch k {
	case Tmux:
		return "tmux"
	case Rex:
		return "rex"
	}
	return "none"
}

// Detect returns the innermost multiplexer this process runs in. Both
// multiplexers leak their marker variables into nested environments (a
// tmux server started from a Rex pane passes $REX_BLOCK to every tmux
// pane; a Rex server started from tmux leaks $TMUX into Rex panes), so
// $TERM_PROGRAM, which each sets in its own panes, breaks the tie:
//
//   - Rex when $TERM_PROGRAM is "rex", $REX_BLOCK is set and the rex
//     binary is on PATH or in $REX_BIN_DIR;
//   - otherwise tmux when $TERM_PROGRAM isn't "rex", $TMUX is set and
//     tmux is on PATH;
//   - otherwise none.
func Detect() Kind {
	if os.Getenv("TERM_PROGRAM") == "rex" {
		if os.Getenv("REX_BLOCK") != "" && rexBin() != "" {
			return Rex
		}
		return None
	}
	if os.Getenv("TMUX") != "" {
		if _, err := exec.LookPath("tmux"); err == nil {
			return Tmux
		}
	}
	return None
}

// Current returns the Backend for the detected multiplexer, or nil
// outside one.
func Current() Backend {
	switch Detect() {
	case Tmux:
		return newTmux()
	case Rex:
		return newRex()
	}
	return nil
}

func rexBin() string {
	if p, err := exec.LookPath("rex"); err == nil {
		return p
	}
	if dir := os.Getenv("REX_BIN_DIR"); dir != "" {
		p := filepath.Join(dir, "rex")
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// Panel is a `stack tui` pane found in the multiplexer.
type Panel struct {
	ID       string // tmux pane id ("%12") or Rex block id ("block:…")
	WindowID string
}

// Scope selects which panels Panels returns.
type Scope int

const (
	// ScopeWindow is the window holding this process's pane.
	ScopeWindow Scope = iota
	// ScopeSession is the multiplexer session holding this process's pane.
	ScopeSession
)

// Backend is one multiplexer's implementation of the panel lifecycle.
type Backend interface {
	Kind() Kind
	// Pane is this process's own pane id ($TMUX_PANE / $REX_BLOCK).
	Pane() string
	// IsPanel reports whether this process's pane is a stack panel.
	IsPanel() bool
	// Panels lists stack panels in the given scope.
	Panels(scope Scope) ([]Panel, error)
	// Spawn opens a panel running `bin tui` for sessionID beside the
	// largest pane in this process's window, placed and sized for the
	// window's dimensions.
	Spawn(bin, sessionID string) error
	// Close closes a panel.
	Close(p Panel) error
	// WindowDims reports the window's size in cells. ok is false when
	// the size can't be trusted yet (e.g. no Rex client has shown the
	// window), in which case callers should wait for the next resize.
	WindowDims() (cols, rows int, ok bool)
	// PaneWidth reports this process's pane width in columns.
	PaneWidth() (int, bool)
	// Move relocates this process's pane to placement p beside the
	// window's largest other pane, size cells wide (right) or tall (top).
	// The process keeps running.
	Move(p Placement, size int) error
	// Resize sets this process's pane width (right) or height (top) to
	// size cells.
	Resize(p Placement, size int) error
}

// PaneWidth is the width of this process's pane in the detected
// multiplexer, or false when it can't be measured.
func PaneWidth() (int, bool) {
	b := Current()
	if b == nil {
		return 0, false
	}
	return b.PaneWidth()
}

// EnsureRunning spawns a panel for sessionID if this process is in a
// multiplexer and no panel exists yet in its window, and reports whether
// it spawned one. "Its window" is the one holding this process's pane,
// so a push from a pane in a background window spawns the panel there,
// not in whichever window is in front.
func EnsureRunning(sessionID string) (bool, error) {
	b := Current()
	if b == nil {
		return false, nil
	}
	// A Codex tool may inherit TMUX without the pane that launched the
	// agent. A target-less split could land in another window.
	if b.Pane() == "" && os.Getenv("CODEX_THREAD_ID") != "" {
		return false, nil
	}
	panels, err := b.Panels(ScopeWindow)
	if err != nil || len(panels) > 0 {
		return false, err
	}
	bin, err := os.Executable()
	if err != nil {
		return false, err
	}
	return true, b.Spawn(bin, sessionID)
}

// PanelArgv is the command a panel runs: `<bin> tui --placement <p>`,
// plus --panel for a multiplexer panel and --session when known. The
// session id travels as a flag rather than an environment variable
// because Rex blocks don't inherit the spawner's environment.
func PanelArgv(bin, sessionID string, p Placement, panel bool) []string {
	argv := []string{bin, "tui", "--placement", p.String()}
	if panel {
		argv = append(argv, "--panel")
	}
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

// Pane sizing — chosen to fit a typical stack (~5 visible topics + chrome)
// without crowding the agent's main pane.
const (
	topRows   = 12
	rightCols = 64
	// minRightWidth is the floor below which a right-placed pane is
	// unreadable (title row collides with the ID, topics render as a
	// single ellipsis). Sets the lower bound RightWidthFor can return.
	minRightWidth = 16
	// minWindowColsForRight is the smallest window width that admits a
	// right-placed pane. Picked so RightWidthFor returns exactly
	// minRightWidth at this size (winCols/4 == minRightWidth). Below
	// this, Decide forces top placement so the right pane never spawns
	// at an unreadable width.
	minWindowColsForRight = minRightWidth * 4
)

// Placement is where the panel sits relative to the agent's pane.
type Placement int

const (
	Top Placement = iota
	Right
)

func (p Placement) String() string {
	if p == Right {
		return "right"
	}
	return "top"
}

// ParsePlacement reads a Placement written by String.
func ParsePlacement(s string) (Placement, bool) {
	switch s {
	case "top":
		return Top, true
	case "right":
		return Right, true
	}
	return Top, false
}

// RightWidthFor returns the column count for a right-placed pane given
// the current window width. Capped at rightCols so the panel doesn't
// grow indefinitely on wide displays, but stepped down to at most 25%
// of the window so it never dominates a narrow window.
func RightWidthFor(winCols int) int {
	if winCols <= 0 {
		return rightCols
	}
	if cap := winCols / 4; cap > 0 && cap < rightCols {
		return cap
	}
	return rightCols
}

// cellAspect normalizes character-cell shape to pixels. Terminal cells
// are roughly twice as tall as they are wide, so a "visually square"
// terminal has cols ≈ 2 × rows. Dividing by this turns the raw cols/rows
// ratio into a visual aspect ratio where 1.0 means visually square.
const cellAspect = 2.0

// Decide returns the placement for a window with the given dimensions.
// Pure function of (cols, rows) — the right placement at a given size
// is always the same, no hysteresis, no path dependence. Uses window
// dims (not the main pane's) because the main pane's aspect depends
// on where the TUI sits — using it would flap on every resize.
// Normalizes by cellAspect so the threshold reflects visual perception
// rather than the raw character grid: visually wide → right,
// visually tall-or-square → top. Windows narrower than
// minWindowColsForRight are forced top so the right pane never spawns
// at an unreadable width.
func Decide(cols, rows int) Placement {
	if rows == 0 || cols < minWindowColsForRight {
		return Top
	}
	if float64(cols) >= float64(rows)*cellAspect {
		return Right
	}
	return Top
}

// initialLayout is a new panel's placement and size (rows for top,
// columns for right) in a window of the given dims. The trailing bool
// matches WindowDims; an unmeasured window spawns top at the default
// height.
func initialLayout(cols, rows int, _ bool) (Placement, int) {
	p := Decide(cols, rows)
	if p == Right {
		return p, RightWidthFor(cols)
	}
	return p, topRows
}

// clampRatio keeps a split fraction strictly inside (0, 1) with room for
// both sides to stay visible.
func clampRatio(r float64) float64 {
	return math.Max(0.05, math.Min(0.95, r))
}
