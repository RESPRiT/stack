package mux

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// panelLabel is the Rex block label that marks a stack panel. Rex has no
// per-block user options, so discovery goes by label, always scoped to a
// window (every window's panel carries the same label).
const panelLabel = "stack-tui"

// rexBackend implements Backend with the rex CLI. Session-scoped
// subcommands get `-s $REX_BLOCK`: Rex resolves a block id to the
// session containing it, so commands act on this process's session
// rather than whichever one the app is showing.
//
// Rex sizes splits by ratio, not cells, and reports no window size in
// cells; window dims are inferred from this block's size and its
// fractional rect in the layout.
type rexBackend struct {
	bin   string
	block string // $REX_BLOCK
}

func newRex() *rexBackend { return &rexBackend{bin: rexBin(), block: os.Getenv("REX_BLOCK")} }

func (r *rexBackend) Kind() Kind   { return Rex }
func (r *rexBackend) Pane() string { return r.block }

// run executes `rex <args…>`. --autostart=false keeps a stale
// $REX_BLOCK (server since stopped) from launching a fresh server.
func (r *rexBackend) run(args ...string) ([]byte, error) {
	out, err := exec.Command(r.bin, append([]string{"--autostart=false"}, args...)...).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return nil, fmt.Errorf("rex %s: %s", args[0], strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("rex %s: %w", args[0], err)
	}
	return out, nil
}

func (r *rexBackend) api(method string, params any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	_, err = r.run("api", "call", "-s", r.block, method, string(body))
	return err
}

// rexBlock is one block in a window, as session.view reports it.
type rexBlock struct {
	id    string
	label string
	rect  [4]float64 // x, y, w, h as fractions of the window
	tiled bool       // in the tiled layer (not a floating one)
}

// rexWindow is the window holding a given block.
type rexWindow struct {
	id     string
	blocks []rexBlock
}

func (w rexWindow) find(id string) (rexBlock, bool) {
	for _, b := range w.blocks {
		if b.id == id {
			return b, true
		}
	}
	return rexBlock{}, false
}

type rexView struct {
	Windows []struct {
		WindowID string `json:"window_id"`
		Layers   []struct {
			Kind   string `json:"kind"`
			Layout any    `json:"layout"`
			Blocks []struct {
				BlockID string `json:"block_id"`
				Label   string `json:"label"`
			} `json:"blocks"`
		} `json:"layers"`
	} `json:"windows"`
}

func (r *rexBackend) view() (rexView, error) {
	var v rexView
	out, err := r.run("api", "call", "-s", r.block, "session.view")
	if err != nil {
		return v, err
	}
	return v, json.Unmarshal(out, &v)
}

// windows flattens a session view into per-window block lists.
func (v rexView) windows() []rexWindow {
	var out []rexWindow
	for _, w := range v.Windows {
		win := rexWindow{id: w.WindowID}
		for _, l := range w.Layers {
			rects := map[string][4]float64{}
			collectRects(l.Layout, rects)
			for _, b := range l.Blocks {
				win.blocks = append(win.blocks, rexBlock{
					id: b.BlockID, label: b.Label, rect: rects[b.BlockID], tiled: l.Kind == "tiled",
				})
			}
		}
		out = append(out, win)
	}
	return out
}

// collectRects walks a layout tree and records the rect of every node
// that names a block.
func collectRects(node any, out map[string][4]float64) {
	switch n := node.(type) {
	case map[string]any:
		if id, ok := n["block_id"].(string); ok {
			if rect, ok := parseRect(n["rect"]); ok {
				out[id] = rect
			}
		}
		for _, child := range n {
			collectRects(child, out)
		}
	case []any:
		for _, child := range n {
			collectRects(child, out)
		}
	}
}

func parseRect(v any) ([4]float64, bool) {
	var rect [4]float64
	a, ok := v.([]any)
	if !ok || len(a) != 4 {
		return rect, false
	}
	for i, x := range a {
		f, ok := x.(float64)
		if !ok {
			return rect, false
		}
		rect[i] = f
	}
	return rect, true
}

// myWindow returns the window holding this process's block.
func (r *rexBackend) myWindow() (rexWindow, error) {
	v, err := r.view()
	if err != nil {
		return rexWindow{}, err
	}
	for _, w := range v.windows() {
		if _, ok := w.find(r.block); ok {
			return w, nil
		}
	}
	return rexWindow{}, fmt.Errorf("block %s is not in any window", r.block)
}

// rexSize is a terminal block's `size` reply. Sizes are set by clients:
// a block no client has displayed keeps a default 80x24 with no owner,
// whatever its share of the layout.
type rexSize struct {
	Columns int               `json:"columns"`
	Rows    int               `json:"rows"`
	Owner   *string           `json:"owner"`
	Desired []json.RawMessage `json:"desired"` // each client's last requested size
}

// trusted reports whether a client has sized the block, i.e. its size
// reflects its share of a window someone is looking at.
func (s rexSize) trusted() bool {
	return s.Owner != nil && len(s.Desired) > 0
}

func (r *rexBackend) size(block string) (rexSize, error) {
	var s rexSize
	out, err := r.run("block", "call", "-s", r.block, "-b", block, "size")
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(out, &s)
}

func (r *rexBackend) IsPanel() bool {
	out, err := r.run("block", "inspect", "-s", r.block, r.block, "--json")
	if err != nil {
		return false
	}
	var info struct {
		Block struct {
			Label string `json:"label"`
		} `json:"block"`
	}
	return json.Unmarshal(out, &info) == nil && info.Block.Label == panelLabel
}

func (r *rexBackend) Panels(scope Scope) ([]Panel, error) {
	v, err := r.view()
	if err != nil {
		return nil, err
	}
	var panels []Panel
	for _, w := range v.windows() {
		if _, mine := w.find(r.block); scope == ScopeWindow && !mine {
			continue
		}
		for _, b := range w.blocks {
			if b.label == panelLabel {
				panels = append(panels, Panel{ID: b.id, WindowID: w.id})
			}
		}
	}
	return panels, nil
}

// mainBlock is the largest tiled non-panel block in w — the agent's
// block, typically, including when the agent is the caller; this
// process's own block if there is no other.
func (r *rexBackend) mainBlock(w rexWindow) rexBlock {
	var best rexBlock
	for _, b := range w.blocks {
		if !b.tiled || b.label == panelLabel {
			continue
		}
		if best.id == "" || b.rect[2]*b.rect[3] > best.rect[2]*best.rect[3] {
			best = b
		}
	}
	if best.id == "" {
		best, _ = w.find(r.block)
	}
	return best
}

// axis is the cell geometry of one window axis. Rex lays panes out by
// fraction of the window, and every pane loses a few cells to its own
// chrome (padding, divider), so a pane spanning fraction f of an axis
// shows f*cells - chrome cells. Inferring the window from one pane
// alone (cells/f) undercounts, badly for a narrow pane like the panel.
type axis struct {
	cells, chrome float64
}

// maxChrome bounds a plausible per-pane chrome estimate. A larger fit
// means the sizes are stale against the layout (Rex applies a layout
// change at once, but cell sizes only when a client next renders the
// window), so the fit is discarded.
const maxChrome = 8

// solveAxis fits the axis model to two panes' (cells, fraction) pairs
// along the same axis, reporting whether the two-point fit succeeded.
// When the fractions are too close to tell apart (equal shares, or the
// same pane twice — e.g. spawning from a lone agent pane), or the fit is
// implausible, it falls back to the larger pane alone with knownChrome,
// the per-pane chrome measured by an earlier fit (0 if none yet).
func solveAxis(c1 int, f1 float64, c2 int, f2 float64, knownChrome float64) (axis, bool) {
	if math.Abs(f1-f2) >= 0.1 {
		cells := float64(c1-c2) / (f1 - f2)
		chrome := f1*cells - float64(c1)
		if cells > 0 && chrome >= 0 && chrome <= maxChrome {
			return axis{cells, chrome}, true
		}
	}
	if f2 > f1 {
		c1, f1 = c2, f2
	}
	if f1 <= 0 {
		return axis{}, false
	}
	return axis{(float64(c1) + knownChrome) / f1, knownChrome}, false
}

// chromeCachePath holds the last fitted per-pane chrome for each Rex
// server, so a panel spawned beside a lone agent pane — where there's
// only one pane to fit from — is placed at its exact size the first
// time instead of landing a few cells short and snapping.
func chromeCachePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".stack", "rex-chrome.json"), nil
}

type chromeCache map[string][2]float64 // server → {cols chrome, rows chrome}

func loadChromeCache() chromeCache {
	c := chromeCache{}
	if path, err := chromeCachePath(); err == nil {
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, &c)
		}
	}
	return c
}

// rememberChrome stores freshly fitted chrome values for server; a value
// that didn't come from a two-point fit keeps the cached one. Skips the
// write when nothing moved by a meaningful amount.
func rememberChrome(server string, cols, rows float64, colsFit, rowsFit bool) {
	if server == "" || (!colsFit && !rowsFit) {
		return
	}
	c := loadChromeCache()
	old, had := c[server]
	next := old
	if colsFit {
		next[0] = cols
	}
	if rowsFit {
		next[1] = rows
	}
	if had && math.Abs(next[0]-old[0]) < 0.25 && math.Abs(next[1]-old[1]) < 0.25 {
		return
	}
	c[server] = next
	data, err := json.Marshal(c)
	if err != nil {
		return
	}
	if path, err := chromeCachePath(); err == nil {
		_ = writeAtomic(path, data)
	}
}

// fraction is the share of the window a pane needs to show n cells.
func (a axis) fraction(n int) float64 {
	if a.cells <= 0 {
		return 0
	}
	return (float64(n) + a.chrome) / a.cells
}

// rexGeometry is this process's block and the window's main block, with
// their sizes and the window's axes fitted from both.
type rexGeometry struct {
	me, main         rexBlock
	meSize, mainSize rexSize
	cols, rows       axis
}

func (r *rexBackend) geometry() (rexGeometry, error) {
	var g rexGeometry
	w, err := r.myWindow()
	if err != nil {
		return g, err
	}
	g.me, _ = w.find(r.block)
	g.main = r.mainBlock(w)
	if g.meSize, err = r.size(g.me.id); err != nil {
		return g, err
	}
	g.mainSize = g.meSize
	if g.main.id != g.me.id {
		if g.mainSize, err = r.size(g.main.id); err != nil {
			return g, err
		}
	}
	server := os.Getenv("REX_SERVER")
	known := loadChromeCache()[server]
	var colsFit, rowsFit bool
	g.cols, colsFit = solveAxis(g.meSize.Columns, g.me.rect[2], g.mainSize.Columns, g.main.rect[2], known[0])
	g.rows, rowsFit = solveAxis(g.meSize.Rows, g.me.rect[3], g.mainSize.Rows, g.main.rect[3], known[1])
	// Only sizes a client has actually rendered say anything about chrome.
	if g.meSize.trusted() && g.mainSize.trusted() {
		rememberChrome(server, g.cols.chrome, g.rows.chrome, colsFit, rowsFit)
	}
	return g, nil
}

func (r *rexBackend) WindowDims() (int, int, bool) {
	g, err := r.geometry()
	if err != nil || !g.meSize.trusted() || !g.mainSize.trusted() {
		return 0, 0, false
	}
	cols, rows := int(math.Round(g.cols.cells)), int(math.Round(g.rows.cells))
	return cols, rows, cols > 0 && rows > 0
}

func (r *rexBackend) PaneWidth() (int, bool) {
	s, err := r.size(r.block)
	if err != nil || s.Columns <= 0 {
		return 0, false
	}
	return s.Columns, true
}

func (r *rexBackend) Spawn(bin, sessionID string) error {
	g, err := r.geometry()
	if err != nil {
		return err
	}
	p, size := initialLayout(int(math.Round(g.cols.cells)), int(math.Round(g.rows.cells)), true)
	// --ratio is the new block's percentage of the anchor's space.
	split, frac := "above", g.rows.fraction(size)/g.main.rect[3]
	if p == Right {
		split, frac = "right", g.cols.fraction(size)/g.main.rect[2]
	}
	pct := int(math.Round(clampRatio(frac) * 100))
	args := []string{"split", "-s", r.block, "-b", g.main.id, "--split=" + split,
		"--ratio", strconv.Itoa(pct), "--focus=false", "--label", panelLabel, "--"}
	_, err = r.run(append(args, PanelArgv(bin, sessionID, p, true)...)...)
	return err
}

func (r *rexBackend) Close(p Panel) error {
	_, err := r.run("block", "close", "-s", r.block, p.ID)
	return err
}

func (r *rexBackend) Move(p Placement, size int) error {
	g, err := r.geometry()
	if err != nil {
		return err
	}
	if g.main.id == g.me.id {
		return nil // alone in the window; nothing to move beside
	}
	// ratio is the fraction of the anchor's space the before part gets:
	// the panel when it goes on top, the main pane when the panel goes
	// right.
	params := map[string]any{"block_id": r.block, "anchor_block_id": g.main.id}
	if p == Right {
		params["direction"], params["side"] = "horizontal", "after"
		params["ratio"] = clampRatio(1 - g.cols.fraction(size)/g.main.rect[2])
	} else {
		params["direction"], params["side"] = "vertical", "before"
		params["ratio"] = clampRatio(g.rows.fraction(size) / g.main.rect[3])
	}
	return r.api("session.move_block", params)
}

func (r *rexBackend) Resize(p Placement, size int) error {
	g, err := r.geometry()
	if err != nil {
		return err
	}
	if g.main.id == g.me.id {
		return nil
	}
	// The border between the panel and the main pane: the panel is the
	// before block on top, the after block on the right. The split spans
	// both blocks, so ratios are of their combined share of the window.
	params := map[string]any{}
	if p == Right {
		params["direction"] = "horizontal"
		params["before_block_id"], params["after_block_id"] = g.main.id, r.block
		params["ratio"] = clampRatio(1 - g.cols.fraction(size)/(g.me.rect[2]+g.main.rect[2]))
	} else {
		params["direction"] = "vertical"
		params["before_block_id"], params["after_block_id"] = r.block, g.main.id
		params["ratio"] = clampRatio(g.rows.fraction(size) / (g.me.rect[3] + g.main.rect[3]))
	}
	return r.api("session.resize_pane", params)
}
