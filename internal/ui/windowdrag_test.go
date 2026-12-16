package ui

import (
	"context"
	"image"
	"testing"
)

// fakeWindow stands in for the OS window: the screen cursor stays put while the
// window moves under it, and the window manager may add a frame offset.
type fakeWindow struct {
	x, y       int
	frame      int
	moves      int
	minimized  bool
	curX, curY float64
	scale      float64
}

func (w *fakeWindow) controls() WindowControls {
	return WindowControls{
		Position: func() (int, int) { return w.x, w.y },
		Move: func(x, y int) {
			w.moves++
			w.x, w.y = x+w.frame, y+w.frame
		},
		Minimize: func() { w.minimized = true },
	}
}

func (w *fakeWindow) local() (float64, float64) {
	return (w.curX - float64(w.x)) / w.scale, (w.curY - float64(w.y)) / w.scale
}

func (w *fakeWindow) cursorAt(x, y float64) {
	w.curX, w.curY = float64(w.x)+x*w.scale, float64(w.y)+y*w.scale
}

func newDragGame(t *testing.T, win *fakeWindow) *Game {
	t.Helper()
	g := NewGame(context.Background(), nil, newFakeController(), &fakeAudioLifecycle{}, WithWindowControls(win.controls()))
	t.Cleanup(g.Close)
	g.scale = win.scale
	return g
}

func TestWindowDragFollowsScreenCursor(t *testing.T) {
	for _, frame := range []int{0, 2} {
		win := &fakeWindow{x: 100, y: 200, scale: 2, frame: frame}
		g := newDragGame(t, win)
		win.cursorAt(40, 5)
		g.beginWindowDrag(win.local())

		win.curX++
		x, y := win.local()
		g.updateWindowDrag(x, y, true)
		if win.moves != 0 {
			t.Fatal("window moved before the drag threshold")
		}
		for i := 0; i < 20; i++ {
			win.curX += 5
			win.curY -= 3
			x, y = win.local()
			g.updateWindowDrag(x, y, true)
		}
		if want := (image.Point{X: 201 + frame, Y: 140 + frame}); image.Pt(win.x, win.y) != want {
			t.Errorf("frame %d: window at %d,%d, want %v", frame, win.x, win.y, want)
		}

		g.updateWindowDrag(x, y, false)
		moves := win.moves
		win.curX += 50
		x, y = win.local()
		g.updateWindowDrag(x, y, true)
		if win.moves != moves {
			t.Error("window kept moving after release")
		}
	}
}

func TestWindowDragOnlyStartsOnBareTitlebar(t *testing.T) {
	win := &fakeWindow{scale: 1}
	g := newDragGame(t, win)
	g.panels[panelEQ].visible = true
	for _, tc := range []struct {
		name string
		x, y float64
		want bool
	}{
		{"main title", 100, 5, true},
		{"eq title", 100, float64(g.eqTop() + 5), true},
		{"playlist title", 100, float64(g.plTop() + 5), true},
		{"minimize", 246, 5, false},
		{"close", 266, 5, false},
		{"play button", 45, 95, false},
	} {
		g.winDrag = windowDrag{}
		g.beginWindowDrag(tc.x, tc.y)
		if g.winDrag.armed != tc.want {
			t.Errorf("%s: armed = %v, want %v", tc.name, g.winDrag.armed, tc.want)
		}
	}

	g.windowControls = WindowControls{}
	g.winDrag = windowDrag{}
	g.beginWindowDrag(100, 5)
	if g.winDrag.armed {
		t.Error("a decorated window must not be dragged by the skin")
	}
	g.onClick(WidgetMainMinimize) // must not panic without controls
}

func TestMinimizeButton(t *testing.T) {
	win := &fakeWindow{scale: 1}
	g := newDragGame(t, win)
	for _, shaded := range []bool{false, true} {
		g.panels[panelMain].shaded = shaded
		if got := topmostAt(246, 5, g.activeWidgets()); got != WidgetMainMinimize {
			t.Fatalf("shaded=%v: widget at minimize = %q", shaded, got)
		}
	}
	g.onClick(WidgetMainMinimize)
	if !win.minimized {
		t.Error("minimize button did not minimize the window")
	}
}
