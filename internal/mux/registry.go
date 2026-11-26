package mux

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Signals a running TUI answers. Other processes reach a TUI through its
// registry entry's pid rather than through the multiplexer, so HMR,
// resume-retarget and manual reflow work the same in tmux and Rex.
const (
	// SigReexec asks the TUI to restore the terminal and exec itself
	// afresh: a new binary (HMR, `r`) and the session id now in its
	// registry entry (resume-retarget). The pid, and so the pane, stays.
	SigReexec = syscall.SIGUSR1
	// SigReflow asks the TUI to re-place and re-size its pane for the
	// window's current dims even if they haven't changed.
	SigReflow = syscall.SIGUSR2
)

// Entry is a running TUI's self-registration, written to
// ~/.stack/panels/<pid>.json at startup and removed on exit. The pid is
// the key: it survives a re-exec, and a dead pid marks a stale entry.
type Entry struct {
	PID       int    `json:"pid"`
	Mux       string `json:"mux"`  // Kind.String() of the TUI's multiplexer
	Pane      string `json:"pane"` // $TMUX_PANE / $REX_BLOCK; empty outside a multiplexer
	Session   string `json:"session"`
	Placement string `json:"placement,omitempty"`
	HMR       bool   `json:"hmr,omitempty"`
}

// Alive reports whether the entry's process still runs.
func (e Entry) Alive() bool {
	return e.PID > 0 && syscall.Kill(e.PID, 0) == nil
}

// Signal sends sig to the entry's process.
func (e Entry) Signal(sig syscall.Signal) error {
	return syscall.Kill(e.PID, sig)
}

func registryDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".stack", "panels"), nil
}

func entryPath(pid int) (string, error) {
	dir, err := registryDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, strconv.Itoa(pid)+".json"), nil
}

// Save writes the entry atomically.
func (e Entry) Save() error {
	path, err := entryPath(e.PID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Remove deletes the entry's file.
func (e Entry) Remove() {
	if path, err := entryPath(e.PID); err == nil {
		_ = os.Remove(path)
	}
}

// LoadEntry reads the entry for pid.
func LoadEntry(pid int) (Entry, error) {
	var e Entry
	path, err := entryPath(pid)
	if err != nil {
		return e, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return e, err
	}
	return e, json.Unmarshal(data, &e)
}

// Entries returns every live registered TUI, deleting entries whose
// process is gone.
func Entries() ([]Entry, error) {
	dir, err := registryDir()
	if err != nil {
		return nil, err
	}
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, f := range files {
		name := f.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSuffix(name, ".json"))
		if err != nil {
			continue
		}
		e, err := LoadEntry(pid)
		if err != nil || !e.Alive() {
			_ = os.Remove(filepath.Join(dir, name))
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// EntriesFor returns the live entries whose pane is one of panels, keyed
// by pane id. Panels without a registered TUI (e.g. one an older stack
// version spawned) are absent from the map.
func EntriesFor(kind Kind, panels []Panel) map[string]Entry {
	all, _ := Entries()
	byPane := map[string]Entry{}
	for _, e := range all {
		if e.Mux == kind.String() && e.Pane != "" {
			byPane[e.Pane] = e
		}
	}
	out := map[string]Entry{}
	for _, p := range panels {
		if e, ok := byPane[p.ID]; ok {
			out[p.ID] = e
		}
	}
	return out
}
