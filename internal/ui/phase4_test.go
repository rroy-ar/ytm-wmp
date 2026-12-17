package ui

import (
	"archive/zip"
	"context"
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/image/bmp"

	"github.com/rroy-ar/ytm-wmp/internal/m3u"
	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/playback"
	"github.com/rroy-ar/ytm-wmp/internal/skin"
)

func TestMainControlsShuffleRepeatTimeAndClose(t *testing.T) {
	ctrl := newFakeController()
	ctrl.setSnapshot(playback.Snapshot{
		State:    playback.StatePlaying,
		Position: 30 * time.Second,
		Duration: 120 * time.Second,
		Volume:   0.8,
		Repeat:   playback.RepeatOff,
	})
	g := NewGame(context.Background(), nil, ctrl, &fakeAudioLifecycle{})
	defer g.Close()
	if err := g.Update(); err != nil {
		t.Fatalf("Update = %v", err)
	}

	g.onClick(WidgetMainShuffle)
	g.onClick(WidgetMainRepeat)
	g.onClick(WidgetMainTime)
	if !g.timeRemaining {
		t.Fatal("WidgetMainTime did not toggle remaining time mode")
	}

	cmds := ctrl.sentCommands()
	if len(cmds) != 2 {
		t.Fatalf("cmds = %#v, want 2", cmds)
	}
	if sh, ok := cmds[0].(playback.SetShuffle); !ok || !sh.Enabled {
		t.Fatalf("cmd[0] = %#v, want SetShuffle{true}", cmds[0])
	}
	if rp, ok := cmds[1].(playback.SetRepeat); !ok || rp.Mode != playback.RepeatAll {
		t.Fatalf("cmd[1] = %#v, want SetRepeat{RepeatAll}", cmds[1])
	}

	g.onClick(WidgetMainClose)
	if err := g.Update(); err != ebiten.Termination {
		t.Fatalf("Update after close = %v, want ebiten.Termination", err)
	}
}

func TestMainSlidersVolumeBalanceAndSeek(t *testing.T) {
	ctrl := newFakeController()
	ctrl.setSnapshot(playback.Snapshot{
		State:    playback.StatePlaying,
		Position: 10 * time.Second,
		Duration: 100 * time.Second,
		Volume:   0.5,
	})
	g := NewGame(context.Background(), nil, ctrl, &fakeAudioLifecycle{})
	defer g.Close()
	if err := g.Update(); err != nil {
		t.Fatalf("Update = %v", err)
	}

	// Simulate volume slider drag to right edge.
	g.dragSlider = WidgetMainVolume
	g.updateMainSliders(MainVolumeBounds.Max.X, true)
	g.updateMainSliders(MainVolumeBounds.Max.X, false)

	// Simulate balance slider drag to left edge then center (should snap to 0 and wire sink).
	sink := g.sink.(*fakeAudioLifecycle)
	g.dragSlider = WidgetMainBalance
	g.updateMainSliders(MainBalanceBounds.Min.X, true)
	if sink.balance != -1 {
		t.Fatalf("sink.balance at left edge = %v, want -1", sink.balance)
	}
	g.updateMainSliders(MainBalanceBounds.Min.X+MainBalanceBounds.Dx()/2, true)
	if g.balance != 0 || sink.balance != 0 {
		t.Fatalf("balance near center = (%v, sink=%v), want 0", g.balance, sink.balance)
	}
	g.updateMainSliders(MainBalanceBounds.Min.X+MainBalanceBounds.Dx()/2, false)

	// Simulate position slider drag to midpoint and release -> sends Seek.
	g.dragSlider = WidgetMainPosition
	midX := MainPositionBounds.Min.X + MainPositionBounds.Dx()/2
	g.updateMainSliders(midX, true)
	if g.seekPreviewFrac <= 0.4 || g.seekPreviewFrac >= 0.6 {
		t.Fatalf("seekPreviewFrac = %v, want ~0.5", g.seekPreviewFrac)
	}
	g.updateMainSliders(midX, false)

	var sawVol, sawSeek bool
	for _, cmd := range ctrl.sentCommands() {
		switch c := cmd.(type) {
		case playback.SetVolume:
			if c.Volume > 0.9 {
				sawVol = true
			}
		case playback.Seek:
			if c.Position > 40*time.Second && c.Position < 60*time.Second {
				sawSeek = true
			}
		}
	}
	if !sawVol || !sawSeek {
		t.Fatalf("missing expected slider commands: vol=%v seek=%v (%#v)", sawVol, sawSeek, ctrl.sentCommands())
	}
}

func TestDockedRackTogglesResizeOnlyOnDiscreteChangesAndDrawsAllModes(t *testing.T) {
	s, err := skin.Open(filepath.Join("..", "..", "assets", "dev-skin"))
	if err != nil {
		t.Fatalf("Open(dev skin) = %v", err)
	}
	var resizes []image.Point
	g := NewGame(
		context.Background(),
		s,
		newFakeController(),
		&fakeAudioLifecycle{},
		WithSkinName("dev-skin"),
		WithWindowResizer(func(w, h int) {
			resizes = append(resizes, image.Pt(w, h))
		}),
	)
	defer g.Close()
	if err := g.Update(); err != nil {
		t.Fatalf("Update = %v", err)
	}

	if w, h := g.Layout(0, 0); w != 275 || h != 348 {
		t.Fatalf("initial Layout = %dx%d, want 275x348", w, h)
	}
	if len(resizes) != 0 {
		t.Fatalf("unexpected initial resizes: %v", resizes)
	}

	// Open EQ -> 275x464.
	g.onClick(WidgetMainEQ)
	if w, h := g.Layout(0, 0); w != 275 || h != 464 {
		t.Fatalf("Layout with EQ+PL = %dx%d, want 275x464", w, h)
	}
	// Draw playlist + EQ + debug overlay.
	screen := ebiten.NewImage(275, 464)
	g.Draw(screen)
	g.toggleDebug()
	g.Draw(screen)

	// Switch to Browser mode via Eject while EQ is open and draw.
	g.onClick(WidgetEject)
	if !g.inBrowser() {
		t.Fatal("WidgetEject should switch to browserMode")
	}
	g.Draw(screen)

	// Hide PL -> 275x232.
	g.onClick(WidgetMainPL)
	if w, h := g.Layout(0, 0); w != 275 || h != 232 {
		t.Fatalf("Layout with EQ only = %dx%d, want 275x232", w, h)
	}
	g.Draw(ebiten.NewImage(275, 232))

	// Close EQ -> 275x116.
	g.onClick(WidgetEQClose)
	if w, h := g.Layout(0, 0); w != 275 || h != 116 {
		t.Fatalf("Layout main only = %dx%d, want 275x116", w, h)
	}
	g.Draw(ebiten.NewImage(275, 116))

	wantResizes := []image.Point{{275, 464}, {275, 232}, {275, 116}}
	if len(resizes) != len(wantResizes) {
		t.Fatalf("resizes = %v, want %v", resizes, wantResizes)
	}
	for i, want := range wantResizes {
		if resizes[i] != want {
			t.Fatalf("resize[%d] = %v, want %v", i, resizes[i], want)
		}
	}
}

func TestPlaylistSelectionDoubleClickMenusAndM3U(t *testing.T) {
	dir := t.TempDir()
	m3uPath := filepath.Join(dir, "playlist.m3u")

	ctrl := newFakeController()
	ctrl.setSnapshot(playback.Snapshot{
		State: playback.StateIdle,
		Queue: []model.Track{
			{ID: "0wRYvsfhsR8", Artist: "Daft Punk", Title: "Something About Us", Duration: 232 * time.Second},
			{ID: "oz3LxqoyQFQ", Artist: "Artist B", Title: "Track B", Duration: 120 * time.Second},
			{ID: "dQw4w9WgXcQ", Artist: "Artist C", Title: "Track C", Duration: 180 * time.Second},
		},
		Index: 0,
	})

	clipData := "#EXTM3U\nhttps://youtu.be/abcDEF12345\n"
	g := NewGame(
		context.Background(),
		nil,
		ctrl,
		&fakeAudioLifecycle{},
		WithPlaylistPath(m3uPath),
		WithClipboard(func(context.Context) (string, error) { return clipData, nil }),
	)
	defer g.Close()
	if err := g.Update(); err != nil {
		t.Fatalf("Update = %v", err)
	}

	now := time.Now()
	// Single click row 1 selects without playing.
	g.onPlaylistRowClickAt(1, now, false, false)
	if !g.plSelected[1] || len(g.plSelected) != 1 {
		t.Fatalf("plSelected = %v, want {1}", g.plSelected)
	}
	if len(ctrl.sentCommands()) != 0 {
		t.Fatalf("single click sent commands: %#v", ctrl.sentCommands())
	}

	// Double click row 1 plays it.
	g.onPlaylistRowClickAt(1, now.Add(100*time.Millisecond), false, false)
	cmds := ctrl.sentCommands()
	if len(cmds) != 1 {
		t.Fatalf("double click cmds = %#v, want 1", cmds)
	}
	if pi, ok := cmds[0].(playback.PlayIndex); !ok || pi.Index != 1 {
		t.Fatalf("cmd = %#v, want PlayIndex{1}", cmds[0])
	}

	// Shift+click row 2 selects range [1..2].
	g.onPlaylistRowClickAt(2, now.Add(time.Second), false, true)
	if !g.plSelected[1] || !g.plSelected[2] || g.plSelected[0] {
		t.Fatalf("shift selection = %v, want {1, 2}", g.plSelected)
	}

	// Ctrl+click row 0 toggles row 0 on.
	g.onPlaylistRowClickAt(0, now.Add(2*time.Second), true, false)
	if !g.plSelected[0] || !g.plSelected[1] || !g.plSelected[2] {
		t.Fatalf("ctrl selection = %v, want {0, 1, 2}", g.plSelected)
	}

	// Save M3U via LIST -> SAVE menu.
	g.onClick(WidgetPlaylistList)
	if g.plMenu != plMenuList {
		t.Fatalf("plMenu = %v, want plMenuList", g.plMenu)
	}
	g.onClick(WidgetPLMenuItem1) // list.save
	rawM3U, err := os.ReadFile(m3uPath)
	if err != nil {
		t.Fatalf("ReadFile(%s) = %v", m3uPath, err)
	}
	if !strings.Contains(string(rawM3U), "0wRYvsfhsR8") {
		t.Fatalf("saved M3U missing track:\n%s", string(rawM3U))
	}

	// Load M3U via LIST -> LOAD menu.
	g.onClick(WidgetPlaylistList)
	g.onClick(WidgetPLMenuItem0) // list.load
	cmds = ctrl.sentCommands()
	lastSet, ok := cmds[len(cmds)-1].(playback.SetQueue)
	if !ok || len(lastSet.Tracks) != 3 {
		t.Fatalf("load M3U last cmd = %#v, want SetQueue(3 tracks)", cmds[len(cmds)-1])
	}

	// Import M3U from clipboard via ADD -> Paste M3U.
	g.onClick(WidgetPlaylistAdd)
	g.onClick(WidgetPLMenuItem0) // add.paste_m3u
	cmds = ctrl.sentCommands()
	lastEnq, ok := cmds[len(cmds)-1].(playback.Enqueue)
	if !ok || len(lastEnq.Tracks) != 1 || lastEnq.Tracks[0].ID != "abcDEF12345" {
		t.Fatalf("clipboard M3U enqueue cmd = %#v", cmds[len(cmds)-1])
	}
	_ = m3u.Format(nil)
}

func TestEQControlsAndPersistence(t *testing.T) {
	eqPath := filepath.Join(t.TempDir(), "eq.json")

	g1 := NewGame(context.Background(), nil, newFakeController(), &fakeAudioLifecycle{}, WithEQPath(eqPath))
	g1.onClick(WidgetEQOn)
	g1.onClick(WidgetEQAuto)
	g1.onClick(WidgetEQPresets)
	g1.onClick(WidgetEQPlus12)
	for i, val := range g1.eqBands {
		if val != 100 {
			t.Fatalf("band[%d] after +12dB = %v, want 100", i, val)
		}
	}
	g1.onClick(WidgetEQZero)
	g1.eqPreamp = 77
	g1.eqBands[3] = 88
	g1.markEQDirty()
	g1.Close()

	g2 := NewGame(context.Background(), nil, newFakeController(), &fakeAudioLifecycle{}, WithEQPath(eqPath))
	defer g2.Close()
	if !g2.eqOn || !g2.eqAuto || g2.eqPreamp != 77 || g2.eqBands[3] != 88 {
		t.Fatalf("reloaded EQ state = on=%v auto=%v preamp=%v band3=%v", g2.eqOn, g2.eqAuto, g2.eqPreamp, g2.eqBands[3])
	}
}

func TestMainSkinButtonOpensPickerAndReloadsSkin(t *testing.T) {
	devDir := filepath.Join("..", "..", "assets", "dev-skin")
	initialSkin, err := skin.Open(devDir)
	if err != nil {
		t.Fatalf("Open(dev skin) = %v", err)
	}

	// Build a minimal valid .wsz archive in a temp dir.
	wszDir := t.TempDir()
	wszPath := filepath.Join(wszDir, "custom.wsz")
	mainData, err := os.ReadFile(filepath.Join(devDir, "main.bmp"))
	if err != nil {
		t.Fatalf("read dev main.bmp: %v", err)
	}
	writeTestZip(t, wszPath, map[string][]byte{"main.bmp": mainData})

	badPath := filepath.Join(wszDir, "modern.wsz")
	writeTestZip(t, badPath, map[string][]byte{"skin.xml": []byte("<WinampAbstractionLayer/>")})

	var mode atomic.Int32 // 0=valid, 1=cancel, 2=invalid, 3=gate
	var calls atomic.Int32
	gate := make(chan struct{})
	started := make(chan struct{}, 1)

	g := NewGame(
		context.Background(),
		initialSkin,
		newFakeController(),
		&fakeAudioLifecycle{},
		WithSkinPath(devDir),
		WithSkinPicker(func(ctx context.Context, startDir string) (string, error) {
			calls.Add(1)
			switch mode.Load() {
			case 0:
				return wszPath, nil
			case 1:
				return "", nil
			case 2:
				return badPath, nil
			default:
				select {
				case started <- struct{}{}:
				default:
				}
				select {
				case <-gate:
					return "", nil
				case <-ctx.Done():
					return "", ctx.Err()
				}
			}
		}),
	)
	defer g.Close()
	if err := g.Update(); err != nil {
		t.Fatalf("initial Update = %v", err)
	}

	// 1. Picking a valid .wsz replaces skin, view, skinName, and skinPath.
	g.onClick(WidgetMainSkin)
	waitGameCondition(t, g, func() bool {
		return g.skinName == "custom.wsz" && !g.skinPickActive
	})
	if g.skinPath != wszPath {
		t.Fatalf("skinPath = %q, want %q", g.skinPath, wszPath)
	}
	if g.errorMessage() != "" {
		t.Fatalf("unexpected errorMessage = %q", g.errorMessage())
	}
	if g.view == nil || g.view.HasSprite(skin.PlayButton) {
		t.Fatalf("new minimal skin view should not have cbuttons play sprite")
	}
	if !strings.Contains(g.transientMsg, "CUSTOM.WSZ") {
		t.Fatalf("transientMsg = %q, want skin name announcement", g.transientMsg)
	}

	// 2. Cancelling leaves the active skin untouched with no error.
	prevSkin := g.skin
	prevView := g.view
	mode.Store(1)
	g.onClick(WidgetMainSkin)
	waitGameCondition(t, g, func() bool {
		return calls.Load() == 2 && !g.skinPickActive
	})
	if g.skin != prevSkin || g.view != prevView || g.errorMessage() != "" {
		t.Fatalf("cancel altered skin/view or set error=%q", g.errorMessage())
	}

	// 3. Selecting a modern/invalid skin reports an error and preserves current skin.
	mode.Store(2)
	g.onClick(WidgetMainSkin)
	waitGameCondition(t, g, func() bool {
		return g.errorMessage() != "" && !g.skinPickActive
	})
	if g.skin != prevSkin || g.view != prevView {
		t.Fatal("invalid skin replaced active skin")
	}

	// 4. Clicking again while a dialog is open does not launch a duplicate picker.
	mode.Store(3)
	g.onClick(WidgetMainSkin)
	<-started
	g.onClick(WidgetMainSkin)
	if calls.Load() != 4 {
		t.Fatalf("calls = %d while picker active, want 4", calls.Load())
	}
	close(gate)
	waitGameCondition(t, g, func() bool {
		return !g.skinPickActive
	})
}

func TestDrawEQWithPartial275x294Sheet(t *testing.T) {
	writeBMP := func(t *testing.T, dir, name string, w, h int) {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := bmp.Encode(f, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("275x294 omits graph and preamp line", func(t *testing.T) {
		dir := t.TempDir()
		writeBMP(t, dir, "main.bmp", 275, 116)
		writeBMP(t, dir, "eqmain.bmp", 275, 294)

		s, err := skin.Open(dir)
		if err != nil {
			t.Fatalf("skin.Open = %v", err)
		}
		g := NewGame(context.Background(), s, newFakeController(), &fakeAudioLifecycle{})
		defer g.Close()
		if err := g.Update(); err != nil {
			t.Fatalf("Update = %v", err)
		}

		if g.view.HasSprite(skin.EQGraphBackground) {
			t.Fatal("EQGraphBackground should be absent on 275x294 eqmain.bmp")
		}
		if g.view.HasSprite(skin.EQGraphLineColors) {
			t.Fatal("EQGraphLineColors should be absent on 275x294 eqmain.bmp")
		}
		if g.view.HasSprite(skin.EQPreampLine) {
			t.Fatal("EQPreampLine should be absent on 275x294 eqmain.bmp")
		}

		g.panels[panelEQ].visible = true
		screen := ebiten.NewImage(275, 464)
		for _, preamp := range []float64{0, 50, 100} {
			g.eqPreamp = preamp
			g.Draw(screen)
		}
	})

	t.Run("275x163 hides sliders and presets button", func(t *testing.T) {
		dir := t.TempDir()
		writeBMP(t, dir, "main.bmp", 275, 116)
		writeBMP(t, dir, "eqmain.bmp", 275, 163)

		s, err := skin.Open(dir)
		if err != nil {
			t.Fatalf("skin.Open = %v", err)
		}
		g := NewGame(context.Background(), s, newFakeController(), &fakeAudioLifecycle{})
		defer g.Close()
		g.panels[panelEQ].visible = true
		if err := g.Update(); err != nil {
			t.Fatalf("Update = %v", err)
		}
		g.Draw(ebiten.NewImage(275, g.canvasHeight()))

		if !g.view.Omitted(skin.EQPresetsButton) {
			t.Fatal("EQPresetsButton should be omitted on 275x163 eqmain.bmp")
		}
		if g.view.Missing("EQ_SLIDER_FRAME") {
			t.Fatal("cropped EQ strip should draw no sliders, not placeholders")
		}
	})

	t.Run("275x314 draws graph without preamp line", func(t *testing.T) {
		dir := t.TempDir()
		writeBMP(t, dir, "main.bmp", 275, 116)
		writeBMP(t, dir, "eqmain.bmp", 275, 314)

		s, err := skin.Open(dir)
		if err != nil {
			t.Fatalf("skin.Open = %v", err)
		}
		g := NewGame(context.Background(), s, newFakeController(), &fakeAudioLifecycle{})
		defer g.Close()
		if err := g.Update(); err != nil {
			t.Fatalf("Update = %v", err)
		}

		if !g.view.HasSprite(skin.EQGraphBackground) {
			t.Fatal("EQGraphBackground should be present on 275x314 eqmain.bmp")
		}
		if !g.view.HasSprite(skin.EQGraphLineColors) {
			t.Fatal("EQGraphLineColors should be present on 275x314 eqmain.bmp")
		}
		if g.view.HasSprite(skin.EQPreampLine) {
			t.Fatal("EQPreampLine should be absent on 275x314 eqmain.bmp")
		}

		g.panels[panelEQ].visible = true
		screen := ebiten.NewImage(275, 464)
		g.Draw(screen)
	})
}

func writeTestZip(t *testing.T, dst string, files map[string][]byte) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			_ = zw.Close()
			_ = f.Close()
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMainRightClickOpensSkinPicker(t *testing.T) {
	var calls atomic.Int32
	g := NewGame(
		context.Background(),
		nil,
		newFakeController(),
		&fakeAudioLifecycle{},
		WithSkinPicker(func(ctx context.Context, startDir string) (string, error) {
			calls.Add(1)
			return "", nil
		}),
	)
	defer g.Close()

	// Outside the main window: below it, or hidden by a region cut-away.
	for _, pt := range []image.Point{{X: 50, Y: g.mainHeight()}, {X: -1, Y: -1}} {
		if g.onMainRightClick(pt) {
			t.Fatalf("onMainRightClick(%v) = true, want false", pt)
		}
	}
	if g.skinPickActive {
		t.Fatal("right-click outside the main window opened the skin picker")
	}

	if !g.onMainRightClick(image.Pt(50, 30)) {
		t.Fatal("onMainRightClick on the main window = false, want true")
	}
	waitGameCondition(t, g, func() bool { return calls.Load() == 1 && !g.skinPickActive })

	g.panels[panelMain].shaded = true
	if !g.onMainRightClick(image.Pt(50, 5)) {
		t.Fatal("onMainRightClick on the shaded main window = false, want true")
	}
	waitGameCondition(t, g, func() bool { return calls.Load() == 2 && !g.skinPickActive })
	if g.onMainRightClick(image.Pt(50, ShadeWindowHeight)) {
		t.Fatal("onMainRightClick below the shaded main window = true, want false")
	}
}
