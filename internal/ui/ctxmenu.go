package ui

import (
	"image"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

const (
	ctxMenuItemHeight = 15
	ctxMenuPad        = 2
	ctxMenuCharWidth  = 6 // ebitenutil debug font advance
	ctxMenuTextInset  = 6
)

type ctxMenuItem struct {
	id     string
	label  string
	action uiAction
}

var ctxMenuItems = [...]ctxMenuItem{
	{id: WidgetCtxMenuSkin, label: "Change skin...", action: actionOpenSkinPicker},
	{id: WidgetCtxMenuExit, label: "Exit", action: actionQuit},
}

// ctxMenuState is the main window's right-click menu. While it is open it owns
// the mouse: a left press outside it closes the menu and is swallowed until
// the button is released, as native context menus do.
type ctxMenuState struct {
	open    bool
	at      image.Point
	swallow bool
}

// contextMenuLayout places the menu at the point it was opened, flipped left
// or up when it would run off the canvas. When the rack is too short for a
// column (WindowShade with nothing below it) the items sit in one row.
func (g *Game) contextMenuLayout() (box image.Rectangle, items [len(ctxMenuItems)]image.Rectangle) {
	canvas := image.Rect(0, 0, WindowWidth, g.canvasHeight())
	at := g.ctxMenu.at

	maxLabel := 0
	for _, it := range ctxMenuItems {
		maxLabel = max(maxLabel, len(it.label))
	}
	colW := maxLabel*ctxMenuCharWidth + 2*ctxMenuTextInset
	colH := len(ctxMenuItems)*ctxMenuItemHeight + 2*ctxMenuPad

	if colH <= canvas.Dy() {
		box = image.Rect(0, 0, colW+2*ctxMenuPad, colH).Add(fitMenuOrigin(at, colW+2*ctxMenuPad, colH, canvas))
		for i := range items {
			y := box.Min.Y + ctxMenuPad + i*ctxMenuItemHeight
			items[i] = image.Rect(box.Min.X+ctxMenuPad, y, box.Max.X-ctxMenuPad, y+ctxMenuItemHeight)
		}
		return box, items
	}

	rowW := ctxMenuPad
	for _, it := range ctxMenuItems {
		rowW += len(it.label)*ctxMenuCharWidth + 2*ctxMenuTextInset
	}
	rowW += ctxMenuPad
	box = image.Rect(0, 0, rowW, canvas.Dy()).Add(fitMenuOrigin(image.Pt(at.X, 0), rowW, canvas.Dy(), canvas))
	x := box.Min.X + ctxMenuPad
	for i, it := range ctxMenuItems {
		w := len(it.label)*ctxMenuCharWidth + 2*ctxMenuTextInset
		items[i] = image.Rect(x, box.Min.Y+1, x+w, box.Max.Y-1)
		x += w
	}
	return box, items
}

// fitMenuOrigin opens a w×h menu down and to the right of at, flipping to the
// other side on an axis where it would leave the canvas.
func fitMenuOrigin(at image.Point, w, h int, canvas image.Rectangle) image.Point {
	o := at
	if o.X+w > canvas.Max.X {
		o.X = at.X - w
	}
	if o.Y+h > canvas.Max.Y {
		o.Y = at.Y - h
	}
	o.X = max(canvas.Min.X, min(o.X, canvas.Max.X-w))
	o.Y = max(canvas.Min.Y, min(o.Y, canvas.Max.Y-h))
	return o
}

func (g *Game) openContextMenu(at image.Point) {
	g.ctxMenu.open = true
	g.ctxMenu.at = at
	g.plMenu = plMenuNone
}

func (g *Game) closeContextMenu() {
	g.ctxMenu.open = false
}

// onContextMenuRightClick handles a right-button press at pt. On the main
// window it opens the menu there (or moves it, if already open); elsewhere it
// closes an open menu. It reports whether it used the press.
func (g *Game) onContextMenuRightClick(pt image.Point) bool {
	if g.pointer.Pressed() {
		return false
	}
	if pt.In(image.Rect(0, 0, MainWindowWidth, g.mainHeight())) {
		g.openContextMenu(pt)
		return true
	}
	if g.ctxMenu.open {
		g.closeContextMenu()
		return true
	}
	return false
}

// filterContextMenuPointer closes the menu on a left press outside it and
// hides that press from everything else until the button is released.
func (g *Game) filterContextMenuPointer(x, y int, pressed bool) (int, int, bool) {
	if !pressed {
		g.ctxMenu.swallow = false
	}
	if g.ctxMenu.open && pressed && !g.pointer.Pressed() {
		if box, _ := g.contextMenuLayout(); !image.Pt(x, y).In(box) {
			g.closeContextMenu()
			g.ctxMenu.swallow = true
		}
	}
	if g.ctxMenu.swallow {
		return -1, -1, false
	}
	return x, y, pressed
}

func (g *Game) appendContextMenuWidgets(dst []Widget) []Widget {
	if !g.ctxMenu.open {
		return dst
	}
	_, items := g.contextMenuLayout()
	for i, it := range ctxMenuItems {
		dst = append(dst, Widget{ID: it.id, Bounds: items[i]})
	}
	return dst
}

// updateContextMenuPointer is the mouse step while the menu is open: only its
// items take hover and clicks.
func (g *Game) updateContextMenuPointer(x, y int, pressed bool) {
	widgets := g.appendContextMenuWidgets(g.widgetBuf[:0])
	g.widgetBuf = widgets
	if clicked := g.pointer.Update(x, y, pressed, widgets); clicked != "" {
		g.onClick(clicked)
	}
}

func (g *Game) onContextMenuClick(id string) bool {
	for _, it := range ctxMenuItems {
		if it.id == id {
			g.closeContextMenu()
			g.dispatchAction(it.action)
			return true
		}
	}
	return false
}

func (g *Game) drawContextMenu(screen *ebiten.Image) {
	box, items := g.contextMenuLayout()
	vector.DrawFilledRect(screen, float32(box.Min.X), float32(box.Min.Y), float32(box.Dx()), float32(box.Dy()), colButtonBg, false)
	vector.StrokeRect(screen, float32(box.Min.X)+0.5, float32(box.Min.Y)+0.5, float32(box.Dx()-1), float32(box.Dy()-1), 1, colFocusBorder, false)
	for i, it := range ctxMenuItems {
		r := items[i]
		if g.pointer.Hot() == it.id {
			vector.DrawFilledRect(screen, float32(r.Min.X), float32(r.Min.Y), float32(r.Dx()), float32(r.Dy()), colButtonActive, false)
		}
		// Centre the debug font's 15px line in the item; a one-row menu is shorter.
		ty := r.Min.Y + (r.Dy()-ctxMenuItemHeight)/2
		ebitenutil.DebugPrintAt(screen, it.label, r.Min.X+ctxMenuTextInset, ty)
	}
}
