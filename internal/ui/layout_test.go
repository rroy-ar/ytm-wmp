package ui

import (
	"context"
	"image"
	"testing"

	"github.com/rroy-ar/ytm-wmp/internal/catalog"
	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/skin"
)

func TestLayoutIsFixedLogicalCanvas(t *testing.T) {
	g := &Game{panels: defaultPanels()}
	if width, height := g.Layout(1920, 1080); width != WindowWidth || height != WindowHeight {
		t.Fatalf("Layout = %dx%d, want %dx%d", width, height, WindowWidth, WindowHeight)
	}
}

func TestTransportWidgetsMatchButtonPlacements(t *testing.T) {
	want := map[string]image.Rectangle{
		WidgetPrevious: image.Rect(16, 88, 39, 106),
		WidgetPlay:     image.Rect(39, 88, 62, 106),
		WidgetPause:    image.Rect(62, 88, 85, 106),
		WidgetStop:     image.Rect(85, 88, 108, 106),
		WidgetNext:     image.Rect(108, 88, 131, 106),
		WidgetEject:    image.Rect(136, 89, 158, 105),
	}
	if len(mainWidgets) != len(want) {
		t.Fatalf("len(mainWidgets) = %d, want %d", len(mainWidgets), len(want))
	}
	for _, widget := range mainWidgets {
		if got := widget.Bounds; got != want[widget.ID] {
			t.Errorf("%s bounds = %v, want %v", widget.ID, got, want[widget.ID])
		}
	}
}

func TestAllPlacementsReferenceKnownSprites(t *testing.T) {
	for _, p := range mainPlacements {
		def, ok := skin.Definition(p.Sprite)
		if !ok {
			t.Errorf("placement %q has no sprite definition", p.Sprite)
			continue
		}
		if def.Src.Dx() <= 0 || def.Src.Dy() <= 0 {
			t.Errorf("placement %q has empty source rect %v", p.Sprite, def.Src)
		}
		if p.At.X < 0 || p.At.Y < 0 || p.At.X+def.Src.Dx() > MainWindowWidth || p.At.Y+def.Src.Dy() > MainWindowHeight {
			t.Errorf("placement %q at %v with size %v is outside the %dx%d main window",
				p.Sprite, p.At, def.Src.Size(), MainWindowWidth, MainWindowHeight)
		}
	}
}

func TestWidgetsStayInsideWindowAndDoNotOverlap(t *testing.T) {
	mainArea := image.Rect(0, 0, MainWindowWidth, MainWindowHeight)
	for _, widget := range mainWidgets {
		if !widget.Bounds.In(mainArea) {
			t.Errorf("main widget %q bounds %v are outside main window", widget.ID, widget.Bounds)
		}
	}
	for i, widget := range mainControlWidgets {
		if !widget.Bounds.In(mainArea) {
			t.Errorf("main control widget %q bounds %v are outside main window", widget.ID, widget.Bounds)
		}
		for j := i + 1; j < len(mainControlWidgets); j++ {
			if widget.Bounds.Overlaps(mainControlWidgets[j].Bounds) {
				t.Errorf("main control widgets %q and %q overlap", widget.ID, mainControlWidgets[j].ID)
			}
		}
		for _, mw := range mainWidgets {
			if widget.Bounds.Overlaps(mw.Bounds) {
				t.Errorf("main control widget %q and main widget %q overlap", widget.ID, mw.ID)
			}
		}
	}
	if MainSkinBounds.Min.X <= MainRepeatBounds.Max.X {
		t.Errorf("MainSkinBounds %v should sit to the right of MainRepeatBounds %v", MainSkinBounds, MainRepeatBounds)
	}

	shadeArea := image.Rect(0, 0, MainWindowWidth, ShadeWindowHeight)
	for i, widget := range mainShadeWidgets {
		if !widget.Bounds.In(shadeArea) {
			t.Errorf("main shade widget %q bounds %v are outside %v", widget.ID, widget.Bounds, shadeArea)
		}
		for j := i + 1; j < len(mainShadeWidgets); j++ {
			if widget.Bounds.Overlaps(mainShadeWidgets[j].Bounds) {
				t.Errorf("main shade widgets %q and %q overlap", widget.ID, mainShadeWidgets[j].ID)
			}
		}
	}

	assertNoOverlapIn := func(label string, area image.Rectangle, widgets []Widget) {
		t.Helper()
		for i, w := range widgets {
			if !w.Bounds.In(area) {
				t.Errorf("%s widget %q bounds %v outside %v", label, w.ID, w.Bounds, area)
			}
			for j := i + 1; j < len(widgets); j++ {
				if w.Bounds.Overlaps(widgets[j].Bounds) {
					t.Errorf("%s widgets %q (%v) and %q (%v) overlap", label, w.ID, w.Bounds, widgets[j].ID, widgets[j].Bounds)
				}
			}
		}
	}

	g := NewGame(context.Background(), nil, newFakeController(), &fakeAudioLifecycle{})
	defer g.Close()

	// Playlist + EQ.
	g.panels[panelEQ].visible = true
	assertNoOverlapIn("playlist+eq", image.Rect(0, 0, WindowWidth, g.canvasHeight()), g.activeWidgets())

	// Browser mode (search).
	g.bottom = bottomBrowser
	assertNoOverlapIn("browser", image.Rect(0, 0, WindowWidth, g.canvasHeight()), g.activeWidgets())

	// Browser detail header mode.
	g.detailStack = []detailFrame{{
		detail: catalog.CollectionDetail{
			Collection: catalog.Collection{ID: "UC1", Kind: catalog.CollectionArtist},
			Albums:     []catalog.Collection{{ID: "MP1", Kind: catalog.CollectionAlbum}},
		},
	}}
	assertNoOverlapIn("browser-detail", image.Rect(0, 0, WindowWidth, g.canvasHeight()), g.activeWidgets())
	g.detailStack = nil

	// Browser queue tab.
	g.activeTab = browserTabQueue
	assertNoOverlapIn("browser-queue", image.Rect(0, 0, WindowWidth, g.canvasHeight()), g.activeWidgets())

	// Settings mode (idle and inline editing).
	g.openSettings()
	assertNoOverlapIn("settings", image.Rect(0, 0, WindowWidth, g.canvasHeight()), g.activeWidgets())
	g.startSettingsEdit(editTargetCacheDir, "/tmp/cache")
	assertNoOverlapIn("settings-edit", image.Rect(0, 0, WindowWidth, g.canvasHeight()), g.activeWidgets())
	_ = model.Track{}
}
