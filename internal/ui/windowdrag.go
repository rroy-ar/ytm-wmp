package ui

import (
	"image"
	"math"

	"github.com/rroy-ar/ytm-wmp/internal/store"
)

// windowDragThreshold is how far the cursor travels before a title bar press
// becomes a drag, so a double-click never nudges the window.
const windowDragThreshold = 3

// WindowControls lets a borderless window offer what the OS title bar would.
// Positions are device-independent pixels.
type WindowControls struct {
	Position func() (x, y int)
	Move     func(x, y int)
	Minimize func()
}

// WithWindowControls enables dragging the OS window by the skin's title bars
// and the skin's minimize button.
func WithWindowControls(c WindowControls) GameOption {
	return func(g *Game) { g.windowControls = c }
}

type windowDrag struct {
	armed  bool
	moving bool
	// Screen cursor and window positions at the press. Both stay fixed for the
	// whole drag, so an offset or a late move from the window manager cannot
	// accumulate from one tick to the next.
	cursorX, cursorY float64
	winX, winY       int
}

// beginWindowDrag arms a drag when the press landed on bare title bar.
func (g *Game) beginWindowDrag(cursorX, cursorY float64) {
	c := g.windowControls
	if c.Position == nil || c.Move == nil {
		return
	}
	pt := image.Pt(int(math.Floor(cursorX)), int(math.Floor(cursorY)))
	if _, ok := g.titlebarPanelAt(pt); !ok || topmostAt(pt.X, pt.Y, g.activeWidgets()) != "" {
		return
	}
	d := windowDrag{armed: true}
	d.winX, d.winY = c.Position()
	d.cursorX, d.cursorY = g.screenCursor(cursorX, cursorY, d.winX, d.winY)
	g.winDrag = d
}

func (g *Game) updateWindowDrag(cursorX, cursorY float64, pressed bool) {
	d := &g.winDrag
	if !d.armed {
		return
	}
	if !pressed {
		*d = windowDrag{}
		return
	}
	winX, winY := g.windowControls.Position()
	x, y := g.screenCursor(cursorX, cursorY, winX, winY)
	dx, dy := x-d.cursorX, y-d.cursorY
	if !d.moving && math.Hypot(dx, dy) < windowDragThreshold {
		return
	}
	d.moving = true
	toX, toY := d.winX+int(math.Round(dx)), d.winY+int(math.Round(dy))
	if toX != winX || toY != winY {
		g.windowControls.Move(toX, toY)
	}
}

func (g *Game) screenCursor(cursorX, cursorY float64, winX, winY int) (x, y float64) {
	scale := store.SanitizeScale(g.scale)
	return float64(winX) + cursorX*scale, float64(winY) + cursorY*scale
}
