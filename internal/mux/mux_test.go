package mux

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestDecide(t *testing.T) {
	cases := []struct {
		name string
		cols int
		rows int
		want Placement
	}{
		// Visually tall — top.
		{"tall", 60, 60, Top},
		// Visually wide — right.
		{"wide", 200, 60, Right},
		// Exactly visually square — right (>= threshold).
		{"square", 120, 60, Right},
		// Just under visually square — top.
		{"just under square", 119, 60, Top},
		// Zero rows is a safe default to top.
		{"zero rows", 100, 0, Top},
		// Below the min-width threshold, force top even if aspect favors right.
		// 63 cols × 8 rows → aspect 3.94 would normally be right, but cols < 64.
		{"below min-width forces top", 63, 8, Top},
		// At the min-width threshold, right placement is admissible (and aspect agrees).
		{"at min-width with right aspect", minWindowColsForRight, 30, Right},
	}
	for _, c := range cases {
		got := Decide(c.cols, c.rows)
		if got != c.want {
			t.Errorf("%s: Decide(%d, %d) = %v, want %v",
				c.name, c.cols, c.rows, got, c.want)
		}
	}
}

func TestRightWidthFor(t *testing.T) {
	cases := []struct {
		name    string
		winCols int
		want    int
	}{
		// At or above 4 × rightCols, the cap matches rightCols.
		{"wide window stays at rightCols", rightCols*4 + 100, rightCols},
		{"exactly 4×rightCols stays at rightCols", rightCols * 4, rightCols},
		// Below 4 × rightCols, the cap kicks in: width = winCols / 4.
		{"100 cols clamps to 25", 100, 25},
		{"80 cols clamps to 20", 80, 20},
		// At the minWindowColsForRight floor, returns minRightWidth.
		{"at min-window floor returns min-right-width",
			minWindowColsForRight, minRightWidth},
		// Zero / unknown winCols falls back to rightCols.
		{"unknown winCols falls back", 0, rightCols},
	}
	for _, c := range cases {
		got := RightWidthFor(c.winCols)
		if got != c.want {
			t.Errorf("%s: RightWidthFor(%d) = %d, want %d",
				c.name, c.winCols, got, c.want)
		}
	}
}

func TestLegacyHooks(t *testing.T) {
	bin := "/home/u/go/bin/stack"
	show := `client-resized[0] run-shell "/home/u/go/bin/stack reflow"
client-resized[1] run-shell "/other/bin reflow"
window-resized[0] run-shell '/home/u/go/bin/stack tui reflow #{window_id}'
window-resized[1] run-shell 'echo hi'
window-resized[2] run-shell '/home/u/go/bin/stack tui reflow #{window_id}'
pane-exited[0] run-shell '/home/u/go/bin/stack tui reflow'
window-resized[3] run-shell '/old/path/stack tui reflow #{window_id}'`
	got := legacyHooks(show, bin)
	want := []string{"client-resized[0]", "window-resized[0]", "window-resized[2]", "window-resized[3]"}
	if len(got) != len(want) {
		t.Fatalf("legacyHooks = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("legacyHooks[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestSolveAxis(t *testing.T) {
	// Measured in Rex: a 103-column main pane at 0.7612 of the window
	// beside a 30-column panel at 0.2388 → ~140 columns, ~3.4 per pane
	// lost to chrome.
	a, fit := solveAxis(30, 0.2388, 103, 0.7612, 0)
	if !fit {
		t.Errorf("solveAxis: two-point fit not reported")
	}
	if math.Abs(a.cells-139.7) > 0.5 || math.Abs(a.chrome-3.35) > 0.2 {
		t.Errorf("solveAxis = %+v, want ~{139.7 3.35}", a)
	}
	// 34 cells needs (34+3.35)/139.7 of the window.
	if f := a.fraction(34); math.Abs(f-0.2674) > 0.002 {
		t.Errorf("fraction(34) = %.4f, want ~0.2674", f)
	}
	// Stale sizes (layout moved, cells not yet re-reported) fit an
	// implausible chrome; fall back to the larger pane alone.
	if a, _ := solveAxis(30, 0.2746, 103, 0.7254, 0); math.Abs(a.cells-142) > 0.5 || a.chrome != 0 {
		t.Errorf("solveAxis(stale) = %+v, want ~{142 0}", a)
	}
	// Equal shares can't separate chrome: fall back to cells/fraction.
	if a, fit := solveAxis(45, 1, 45, 1, 0); a.cells != 45 || a.chrome != 0 || fit {
		t.Errorf("solveAxis(equal) = %+v fit=%v, want {45 0} false", a, fit)
	}
	// A lone 137-column agent pane with 3.4 cells of known chrome: the
	// window is 140.4 cells, and a 35-column panel needs (35+3.4)/140.4.
	lone, _ := solveAxis(137, 1, 137, 1, 3.4)
	if math.Abs(lone.cells-140.4) > 0.01 || math.Abs(lone.fraction(35)-38.4/140.4) > 1e-9 {
		t.Errorf("solveAxis(lone, known chrome) = %+v", lone)
	}
	if a, _ := solveAxis(0, 0, 0, 0, 0); a.cells != 0 || a.fraction(10) != 0 {
		t.Errorf("solveAxis(empty) = %+v", a)
	}
}

func TestRexSizeTrusted(t *testing.T) {
	cases := []struct {
		name string
		s    rexSize
		want bool
	}{
		{"owned with desired", parseSize(t, `{"owner":"client:1","desired":[{"columns":80}]}`), true},
		{"no owner", parseSize(t, `{"owner":null,"desired":[{"columns":80}]}`), false},
		{"empty desired", parseSize(t, `{"owner":"client:1","desired":[]}`), false},
		{"null desired", parseSize(t, `{"owner":"client:1","desired":null}`), false},
	}
	for _, c := range cases {
		if got := c.s.trusted(); got != c.want {
			t.Errorf("%s: trusted() = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRexViewWindows(t *testing.T) {
	raw := `{"windows":[{"window_id":"window:w","layers":[
	  {"kind":"tiled","layout":{"rect":[0,0,1,1],"split":{"direction":"horizontal","ratio":0.75,
	    "before":{"rect":[0,0,0.75,1],"block_id":"block:a"},
	    "after":{"rect":[0.75,0,0.25,1],"block_id":"block:p"}}},
	   "blocks":[{"block_id":"block:a","label":"shell"},{"block_id":"block:p","label":"stack-tui"}]}]}]}`
	var v rexView
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	wins := v.windows()
	if len(wins) != 1 || len(wins[0].blocks) != 2 {
		t.Fatalf("windows() = %+v", wins)
	}
	p, ok := wins[0].find("block:p")
	if !ok || p.rect != [4]float64{0.75, 0, 0.25, 1} || !p.tiled || p.label != panelLabel {
		t.Errorf("panel block = %+v", p)
	}
	r := &rexBackend{block: "block:p"}
	if main := r.mainBlock(wins[0]); main.id != "block:a" {
		t.Errorf("mainBlock = %q, want block:a", main.id)
	}
}

func TestPanelArgv(t *testing.T) {
	got := strings.Join(shellQuoteAll(PanelArgv("/bin/st ack", "abc", Right, true)), " ")
	want := `'/bin/st ack' 'tui' '--placement' 'right' '--panel' '--session' 'abc'`
	if got != want {
		t.Errorf("PanelCommand = %s, want %s", got, want)
	}
}

func parseSize(t *testing.T, raw string) rexSize {
	t.Helper()
	var s rexSize
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatal(err)
	}
	return s
}
