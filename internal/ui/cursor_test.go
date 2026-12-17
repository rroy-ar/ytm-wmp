package ui

import (
	"context"
	"encoding/binary"
	"image"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/bmp"

	"github.com/rroy-ar/ytm-wmp/internal/skin"
)

// cursorTestSkin ships the named cursors. Each one's hotspot X is its index, so
// a test can tell which file is showing.
func cursorTestSkin(t *testing.T, names ...string) *skin.Skin {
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
	for i, name := range names {
		// One 32x32 24-bit image: directory, header, colors, and mask.
		const dib = 22
		data := make([]byte, dib+40+32*32*3+32*4)
		le := binary.LittleEndian
		le.PutUint16(data[2:], 2)
		le.PutUint16(data[4:], 1)
		le.PutUint16(data[10:], uint16(i))
		le.PutUint32(data[18:], dib)
		le.PutUint32(data[dib:], 40)
		le.PutUint32(data[dib+4:], 32)
		le.PutUint32(data[dib+8:], 64)
		le.PutUint16(data[dib+14:], 24)
		if err := os.WriteFile(filepath.Join(dir, name+".cur"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := skin.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if w := s.Warnings(); len(w) != 0 {
		t.Fatalf("fixture warnings: %q", w)
	}
	return s
}

func TestCursorFollowsTheAreaUnderThePointer(t *testing.T) {
	names := []string{
		"normal", "titlebar", "min", "winbut", "close", "songname", "volbal", "posbar",
		"wsnormal", "wsmin", "wswinbut", "wsclose", "wsposbar",
		"eqnormal", "eqtitle", "eqclose", "eqslid",
		"pnormal", "ptbar", "pwinbut", "pclose", "pvscroll", "pwsnorm",
	}
	shown := ""
	g := NewGame(context.Background(), cursorTestSkin(t, names...), newFakeController(), &fakeAudioLifecycle{},
		WithCursorSetter(func(img *image.NRGBA, hot image.Point) {
			shown = "system"
			if img != nil {
				shown = names[hot.X]
			}
		}))
	defer g.Close()
	g.panels[panelEQ].visible = true
	g.panels[panelPlaylist].visible = true

	// Points are relative to the panel's top edge.
	type probe struct {
		panel panelKind
		x, y  int
		want  string
	}
	check := func(mode string, probes []probe) {
		t.Helper()
		tops := map[panelKind]int{panelMain: 0, panelEQ: g.eqTop(), panelPlaylist: g.plTop()}
		for _, p := range probes {
			g.pointer.Update(p.x, tops[p.panel]+p.y, false, g.activeWidgets())
			g.syncCursor()
			if shown != p.want {
				t.Errorf("%s: panel %d at (%d,%d) shows %s, want %s", mode, p.panel, p.x, p.y, shown, p.want)
			}
		}
	}

	g.bottom = bottomPlaylist
	check("full", []probe{
		{panelMain, 100, 5, "titlebar"},
		{panelMain, 248, 7, "min"},
		{panelMain, 258, 7, "winbut"},
		{panelMain, 268, 7, "close"},
		{panelMain, 150, 30, "songname"},
		{panelMain, 120, 60, "volbal"},
		{panelMain, 190, 60, "volbal"},
		{panelMain, 100, 77, "posbar"},
		{panelMain, 50, 95, "normal"},
		{panelMain, 5, 110, "normal"},
		{panelEQ, 100, 5, "eqtitle"},
		{panelEQ, 268, 7, "eqclose"},
		{panelEQ, 28, 60, "eqslid"},
		{panelEQ, 85, 60, "eqslid"},
		{panelEQ, 20, 24, "eqnormal"},
		{panelPlaylist, 100, 5, "ptbar"},
		{panelPlaylist, 258, 7, "pwinbut"},
		{panelPlaylist, 268, 7, "pclose"},
		{panelPlaylist, 265, 100, "pvscroll"},
		{panelPlaylist, 100, 100, "pnormal"},
	})

	g.bottom = bottomBrowser
	check("browser", []probe{{panelPlaylist, 100, 5, "pnormal"}, {panelPlaylist, 100, 60, "pnormal"}})

	g.bottom = bottomPlaylist
	for i := range g.panels {
		g.panels[i].shaded = true
	}
	check("shaded", []probe{
		{panelMain, 50, 5, "wsnormal"},
		{panelMain, 248, 7, "wsmin"},
		{panelMain, 258, 7, "wswinbut"},
		{panelMain, 268, 7, "wsclose"},
		{panelMain, 230, 7, "wsposbar"},
		{panelEQ, 30, 5, "eqtitle"},
		{panelEQ, 100, 7, "eqslid"},
		{panelPlaylist, 100, 5, "pwsnorm"},
		{panelPlaylist, 268, 7, "pclose"},
	})
}

func TestCursorUpdatesOnlyWhenItChanges(t *testing.T) {
	var shown []int
	g := NewGame(context.Background(), cursorTestSkin(t, "normal", "volbal"), newFakeController(), &fakeAudioLifecycle{},
		WithCursorSetter(func(img *image.NRGBA, hot image.Point) {
			if img == nil {
				hot.X = -1
			}
			shown = append(shown, hot.X)
		}))
	defer g.Close()
	step := func(x, y int, pressed bool, want ...int) {
		t.Helper()
		shown = nil
		g.pointer.Update(x, y, pressed, g.activeWidgets())
		g.syncCursor()
		if len(shown) != len(want) || len(want) == 1 && shown[0] != want[0] {
			t.Errorf("at (%d,%d) pressed=%v: updates = %v, want %v", x, y, pressed, shown, want)
		}
	}

	step(5, 110, false, 0)
	step(6, 110, false)
	step(120, 60, true, 1) // moved and pressed within one tick
	step(5, 110, true)     // dragged off the slider
	step(5, 110, false, 0)
	step(5, g.plTop()+100, false, -1) // no pnormal.cur
	step(-1, -1, false)               // over a cut-away area
	step(5, 110, false, 0)

	g.skin = cursorTestSkin(t)
	step(5, 110, false, -1)
}
