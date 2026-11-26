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
	// afresh: a new binary (HMR) and, if a session override is pending
	// (resume-retarget), a new session. The pid, and so the pane, stays.
	SigReexec = syscall.SIGUSR1
	// SigReflow asks the TUI to re-place and re-size its pane for the
	// window's current dims even if they haven't changed.
	SigReflow = syscall.SIGUSR2
)

// Entry is a running TUI's self-registration, written to
// ~/.stack/panels/<pid>.json at startup and removed on exit. The TUI is
// its only writer. The pid is the key: it survives a re-exec. Start
// pins the entry to one process instance, so a stale entry whose pid
// has been reused never reaches an unrelated process.
type Entry struct {
	PID     int    `json:"pid"`
	Start   string `json:"start,omitempty"`  // procStart(PID) when registered
	Mux     string `json:"mux"`              // Kind.String() of the TUI's multiplexer
	Pane    string `json:"pane"`             // $TMUX_PANE / $REX_BLOCK; empty outside a multiplexer
	Server  string `json:"server,omitempty"` // serverID(): pane ids are only unique per server
	Session string `json:"session"`
	HMR     bool   `json:"hmr,omitempty"`
}

// NewEntry is the entry for the calling process.
func NewEntry() Entry {
	pid := os.Getpid()
	return Entry{PID: pid, Start: procStart(pid), Server: serverID()}
}

// serverID names the multiplexer server this process's pane belongs to:
// tmux's socket path (the first field of $TMUX) or $REX_SERVER. tmux
// pane ids restart at %0 per server, so two servers can both have a %3.
func serverID() string {
	switch Detect() {
	case Tmux:
		sock, _, _ := strings.Cut(os.Getenv("TMUX"), ",")
		return sock
	case Rex:
		return os.Getenv("REX_SERVER")
	}
	return ""
}

// Alive reports whether the entry's process — the same instance that
// registered — still runs.
func (e Entry) Alive() bool {
	if e.PID <= 0 || syscall.Kill(e.PID, 0) != nil {
		return false
	}
	return e.Start == "" || procStart(e.PID) == e.Start
}

// Signal sends sig to the entry's process, refusing if the pid now
// belongs to another process: SIGUSR1/2 terminate a process that
// doesn't handle them.
func (e Entry) Signal(sig syscall.Signal) error {
	if !e.Alive() {
		return errors.New("panel process is gone")
	}
	return syscall.Kill(e.PID, sig)
}

func registryDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".stack", "panels"), nil
}

func registryPath(pid int, ext string) (string, error) {
	dir, err := registryDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, strconv.Itoa(pid)+ext), nil
}

// writeAtomic writes data to path through a uniquely named temp file, so
// concurrent writers never interleave inside one file.
func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(f.Name(), path)
	}
	if werr != nil {
		_ = os.Remove(f.Name())
	}
	return werr
}

// Save writes the entry.
func (e Entry) Save() error {
	path, err := registryPath(e.PID, ".json")
	if err != nil {
		return err
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return writeAtomic(path, data)
}

// Remove deletes the entry and any pending session override.
func (e Entry) Remove() {
	for _, ext := range []string{".json", ".session"} {
		if path, err := registryPath(e.PID, ext); err == nil {
			_ = os.Remove(path)
		}
	}
}

// RequestSession leaves a session override for the entry's TUI to pick
// up on its next start or re-exec. It lives in its own file so the TUI
// stays the entry's only writer; signal SigReexec afterwards to apply it.
func (e Entry) RequestSession(sessionID string) error {
	path, err := registryPath(e.PID, ".session")
	if err != nil {
		return err
	}
	return writeAtomic(path, []byte(sessionID))
}

// PendingSession returns the session override left for pid, if any.
func PendingSession(pid int) string {
	path, err := registryPath(pid, ".session")
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// LoadEntry reads the entry for pid.
func LoadEntry(pid int) (Entry, error) {
	var e Entry
	path, err := registryPath(pid, ".json")
	if err != nil {
		return e, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return e, err
	}
	return e, json.Unmarshal(data, &e)
}

// Entries returns every live registered TUI. Entries whose process is
// gone are deleted; an entry that can't be read right now is skipped
// but kept, since its TUI may be mid-write.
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
		if err != nil {
			if syscall.Kill(pid, 0) != nil {
				Entry{PID: pid}.Remove()
			}
			continue
		}
		if !e.Alive() {
			e.Remove()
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
	server := serverID()
	byPane := map[string]Entry{}
	for _, e := range all {
		if e.Mux == kind.String() && e.Pane != "" && e.Server == server {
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
