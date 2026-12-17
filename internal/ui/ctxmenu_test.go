package ui

import (
	"context"
	"errors"
	"image"
	"sync/atomic"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

func newContextMenuTestGame(t *testing.T, picks *atomic.Int32) *Game {
	t.Helper()
	g := NewGame(
		context.Background(),
		nil,
		newFakeController(),
		&fakeAudioLifecycle{},
		WithSkinPicker(func(ctx context.Context, startDir string) (string, error) {
			picks.Add(1)
			return "", nil
		}),
	)
	t.Cleanup(g.Close)
	return g
}

func contextMenuItemRect(t *testing.T, g *Game, id string) image.Rectangle {
	t.Helper()
	for _, w := range g.appendContextMenuWidgets(nil) {
		if w.ID == id {
			return w.Bounds
		}
	}
	t.Fatalf("context menu has no %q item", id)
	return image.Rectangle{}
}

func TestContextMenuOpensOnMainWindowOnly(t *testing.T) {
	var picks atomic.Int32
	g := newContextMenuTestGame(t, &picks)

	if g.onContextMenuRightClick(image.Pt(50, g.plTop()+40)) || g.ctxMenu.open {
		t.Fatal("right-click on the playlist opened the context menu")
	}
	if !g.onContextMenuRightClick(image.Pt(50, 30)) || !g.ctxMenu.open {
		t.Fatal("right-click on the main window did not open the context menu")
	}
	box, _ := g.contextMenuLayout()
	if box.Min != image.Pt(50, 30) {
		t.Fatalf("menu box = %v, want it to open at the cursor", box)
	}

	// A second right-click on the main window moves it; one elsewhere closes it.
	g.onContextMenuRightClick(image.Pt(10, 10))
	if box, _ := g.contextMenuLayout(); !g.ctxMenu.open || box.Min != image.Pt(10, 10) {
		t.Fatalf("menu open=%v box=%v, want it moved to (10,10)", g.ctxMenu.open, box)
	}
	if !g.onContextMenuRightClick(image.Pt(50, g.plTop()+40)) || g.ctxMenu.open {
		t.Fatal("right-click outside the main window did not close the menu")
	}
}

func TestContextMenuChangeSkinOpensPicker(t *testing.T) {
	var picks atomic.Int32
	g := newContextMenuTestGame(t, &picks)
	g.onContextMenuRightClick(image.Pt(50, 30))

	at := contextMenuItemRect(t, g, WidgetCtxMenuSkin).Min.Add(image.Pt(2, 2))
	g.updateContextMenuPointer(at.X, at.Y, true)
	if picks.Load() != 0 {
		t.Fatal("skin picker opened on press, want release")
	}
	g.updateContextMenuPointer(at.X, at.Y, false)
	if g.ctxMenu.open {
		t.Fatal("menu still open after choosing an item")
	}
	waitGameCondition(t, g, func() bool { return picks.Load() == 1 && !g.skinPickActive })
}

func TestContextMenuExitQuits(t *testing.T) {
	var picks atomic.Int32
	g := newContextMenuTestGame(t, &picks)
	g.onContextMenuRightClick(image.Pt(50, 30))

	at := contextMenuItemRect(t, g, WidgetCtxMenuExit).Min.Add(image.Pt(2, 2))
	g.updateContextMenuPointer(at.X, at.Y, true)
	g.updateContextMenuPointer(at.X, at.Y, false)
	if err := g.Update(); !errors.Is(err, ebiten.Termination) {
		t.Fatalf("Update after Exit = %v, want ebiten.Termination", err)
	}
}

func TestContextMenuOutsidePressClosesAndIsSwallowed(t *testing.T) {
	var picks atomic.Int32
	g := newContextMenuTestGame(t, &picks)
	g.onContextMenuRightClick(image.Pt(50, 30))

	// The press that closes the menu, and the rest of it, reach nothing else.
	for _, pressed := range []bool{true, true} {
		if x, y, p := g.filterContextMenuPointer(200, 60, pressed); x != -1 || y != -1 || p {
			t.Fatalf("filter(200,60,%v) = (%d,%d,%v), want the press hidden", pressed, x, y, p)
		}
	}
	if g.ctxMenu.open {
		t.Fatal("press outside the menu did not close it")
	}
	if x, y, p := g.filterContextMenuPointer(200, 60, false); x != 200 || y != 60 || p {
		t.Fatalf("filter after release = (%d,%d,%v), want the pointer back", x, y, p)
	}

	// A press inside the menu is left for its items.
	g.onContextMenuRightClick(image.Pt(50, 30))
	if x, y, p := g.filterContextMenuPointer(55, 35, true); x != 55 || y != 35 || !p || !g.ctxMenu.open {
		t.Fatalf("filter inside menu = (%d,%d,%v) open=%v", x, y, p, g.ctxMenu.open)
	}
}

func TestContextMenuStaysOnCanvas(t *testing.T) {
	var picks atomic.Int32
	g := newContextMenuTestGame(t, &picks)
	canvas := func() image.Rectangle { return image.Rect(0, 0, WindowWidth, g.canvasHeight()) }

	// Bottom-right of the main window with only the main window showing.
	g.panels[panelPlaylist].visible = false
	g.onContextMenuRightClick(image.Pt(270, 110))
	box, items := g.contextMenuLayout()
	if !box.In(canvas()) || box.Max.X > 270 || box.Max.Y > 110 {
		t.Fatalf("menu box = %v, want it flipped up and left inside %v", box, canvas())
	}
	if items[0].Max.Y > items[1].Min.Y {
		t.Fatalf("items %v, want a column", items)
	}

	// WindowShade alone is 14px tall: the items sit in one row.
	g.panels[panelMain].shaded = true
	g.onContextMenuRightClick(image.Pt(260, 5))
	box, items = g.contextMenuLayout()
	if !box.In(canvas()) {
		t.Fatalf("shaded menu box = %v, want inside %v", box, canvas())
	}
	if items[0].Min.Y != items[1].Min.Y || items[0].Max.X > items[1].Min.X {
		t.Fatalf("shaded items %v, want one row", items)
	}
}
