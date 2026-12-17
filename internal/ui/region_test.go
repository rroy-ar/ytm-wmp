package ui

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/bmp"

	"github.com/rroy-ar/ytm-wmp/internal/skin"
)

// regionTestSkin cuts x<10 from the main window and x>=265 from the EQ.
func regionTestSkin(t *testing.T) *skin.Skin {
	t.Helper()
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "main.bmp"))
	if err != nil {
		t.Fatal(err)
	}
	if err := bmp.Encode(f, image.NewRGBA(image.Rect(0, 0, 275, 116))); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	region := "[Normal]\nNumPoints=4\nPointList=10,0 275,0 275,116 10,116\n" +
		"[Equalizer]\nNumPoints=4\nPointList=0,0 265,0 265,116 0,116\n"
	if err := os.WriteFile(filepath.Join(dir, "region.txt"), []byte(region), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := skin.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRegionMaskFollowsRackLayout(t *testing.T) {
	var shapes []*image.Alpha
	g := NewGame(context.Background(), regionTestSkin(t), newFakeController(), &fakeAudioLifecycle{},
		WithWindowShaper(func(m *image.Alpha) { shapes = append(shapes, m) }))
	defer g.Close()
	last := func() *image.Alpha { return shapes[len(shapes)-1] }

	g.syncRegion()
	g.syncRegion()
	if len(shapes) != 1 || last() == nil {
		t.Fatalf("got %d shape updates, want exactly 1 mask", len(shapes))
	}
	if got, want := last().Bounds().Size(), image.Pt(WindowWidth, g.canvasHeight()); got != want {
		t.Fatalf("mask size = %v, want %v", got, want)
	}
	if !g.outsideRegion(image.Pt(9, 50)) || g.outsideRegion(image.Pt(10, 50)) {
		t.Error("main window cut at the wrong column")
	}
	if g.outsideRegion(image.Pt(0, MainWindowHeight)) {
		t.Error("playlist must stay rectangular")
	}

	g.dispatchAction(actionToggleEQ)
	g.syncRegion()
	if !g.outsideRegion(image.Pt(270, g.eqTop())) || g.outsideRegion(image.Pt(0, g.eqTop())) {
		t.Error("EQ mask not stacked at the EQ's offset")
	}

	// Neither shade mode has a section, so the rack becomes a plain rectangle.
	g.panels[panelMain].shaded = true
	g.panels[panelEQ].shaded = true
	g.syncRegion()
	if last() != nil || g.regionTex != nil || g.outsideRegion(image.Pt(0, 0)) {
		t.Error("shaded rack should clear the shape")
	}

	g.panels[panelMain].shaded = false
	g.syncRegion()
	g.skin = nil
	g.syncRegion()
	if len(shapes) != 5 || last() != nil {
		t.Errorf("switching to a plain skin should clear the shape (updates = %d)", len(shapes))
	}
}

func TestRegionMasksAreOptIn(t *testing.T) {
	g := NewGame(context.Background(), regionTestSkin(t), newFakeController(), &fakeAudioLifecycle{})
	defer g.Close()
	g.syncRegion()
	if g.regionMask != nil {
		t.Error("a decorated window must not be masked")
	}
}

func TestRegionHidesPointerOverCutAwayAreas(t *testing.T) {
	g := NewGame(context.Background(), regionTestSkin(t), newFakeController(), &fakeAudioLifecycle{},
		WithWindowShaper(nil))
	defer g.Close()
	g.syncRegion()

	step := func(x int, pressed bool) (int, bool) {
		gotX, _, gotPressed := g.filterRegionPointer(x, 50, pressed)
		g.pointer.Update(gotX, 50, gotPressed, nil)
		return gotX, gotPressed
	}
	if x, _ := step(5, false); x != -1 {
		t.Error("hover over a cut-away area should be hidden")
	}
	step(5, true)
	if _, pressed := step(100, true); pressed {
		t.Error("a press that began outside must not become a press on the skin")
	}
	step(100, false)
	if x, pressed := step(100, true); x != 100 || !pressed {
		t.Error("a press on the skin should pass through")
	}
	if x, pressed := step(5, true); x != 5 || !pressed {
		t.Error("a drag that began on the skin should survive crossing a cut-away area")
	}
}

func TestRegionKeepsOverlaysVisible(t *testing.T) {
	var shapes []*image.Alpha
	g := NewGame(context.Background(), regionTestSkin(t), newFakeController(), &fakeAudioLifecycle{},
		WithWindowShaper(func(m *image.Alpha) { shapes = append(shapes, m) }))
	defer g.Close()
	g.toasts = nil
	if g.showPL() {
		g.dispatchAction(actionTogglePL) // the toast then sits over the main window
	}
	g.syncRegion()

	g.pushToast(toastInfo, "hello", 0)
	g.syncRegion()
	box, _, _, _ := g.toastLayout(g.toasts[0])
	if g.canvasHeight() != g.mainHeight() || box.Min.X >= 10 {
		t.Fatalf("toast %v does not cross the cut-away column", box)
	}
	if pt := box.Min; g.outsideRegion(pt) || shapes[len(shapes)-1].AlphaAt(pt.X, pt.Y).A == 0 {
		t.Error("toast cut by the region")
	}
	g.dismissActiveToast()
	g.syncRegion()
	if !g.outsideRegion(box.Min) {
		t.Error("dismissed toast left a hole in the region")
	}

	g.openContextMenu(image.Pt(0, 50))
	g.syncRegion()
	menu, _ := g.contextMenuLayout()
	if g.outsideRegion(menu.Min) {
		t.Error("context menu cut by the region")
	}
	g.closeContextMenu()
	g.syncRegion()
	if !g.outsideRegion(menu.Min) {
		t.Error("closed context menu left a hole in the region")
	}
}
