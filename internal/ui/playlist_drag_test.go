package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"

	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/playback"
	"github.com/rroy-ar/ytm-wmp/internal/skin"
)

func makeDragTestTracks(n int) []model.Track {
	tracks := make([]model.Track, n)
	for i := range tracks {
		tracks[i] = model.Track{
			ID:       fmt.Sprintf("track-%02d", i),
			Artist:   "Artist",
			Title:    fmt.Sprintf("Song %02d", i),
			Duration: time.Duration(120+i) * time.Second,
		}
	}
	return tracks
}

func newPlaylistDragGame(t *testing.T, n int, withSkin bool) (*Game, *fakeController) {
	t.Helper()
	var s *skin.Skin
	if withSkin {
		var err error
		s, err = skin.Open(filepath.Join("..", "..", "assets", "dev-skin"))
		if err != nil {
			t.Fatalf("Open(dev skin) = %v", err)
		}
	}
	ctrl := newFakeController()
	ctrl.setSnapshot(playback.Snapshot{
		State: playback.StateIdle,
		Queue: makeDragTestTracks(n),
		Index: 0,
	})
	g := NewGame(context.Background(), s, ctrl, &fakeAudioLifecycle{})
	t.Cleanup(g.Close)
	if err := g.Update(); err != nil {
		t.Fatalf("Update = %v", err)
	}
	return g, ctrl
}

func playlistRowPoint(topY, row, offsetY int) (int, int) {
	return 60, topY + 20 + row*PlaylistRowHeight + offsetY
}

func stepPlaylistDragInput(g *Game, topY, cx, cy int, pressed bool) (clicked string, suppress bool) {
	justPressed := pressed && !g.pointer.Pressed()
	clicked = g.pointer.Update(cx, cy, pressed, g.activeWidgets())
	suppress = g.updatePlaylist(topY, cx, cy, pressed, justPressed)
	return clicked, suppress
}

func TestPlaylistDragSingleTrackUpAndDown(t *testing.T) {
	g, ctrl := newPlaylistDragGame(t, 5, false)
	topY := g.plTop()

	// Drag row 1 down past row 3 -> MoveTracks{Indices: [1], Target: 4}.
	x, yStart := playlistRowPoint(topY, 1, 6)
	_, suppress := stepPlaylistDragInput(g, topY, x, yStart, true)
	if suppress {
		t.Fatal("press unexpectedly suppressed click")
	}
	if !g.plDrag.armed || g.plDrag.active {
		t.Fatalf("after press: armed=%v active=%v, want true, false", g.plDrag.armed, g.plDrag.active)
	}

	// Move past threshold to bottom edge of row 3 (slot 4).
	_, yEnd := playlistRowPoint(topY, 3, 10)
	stepPlaylistDragInput(g, topY, x, yEnd, true)
	if !g.plDrag.active || g.plDrag.target != 4 {
		t.Fatalf("during drag: active=%v target=%d, want true, 4", g.plDrag.active, g.plDrag.target)
	}

	clicked, suppress := stepPlaylistDragInput(g, topY, x, yEnd, false)
	if !suppress {
		t.Fatal("release after drag should suppress click")
	}
	_ = clicked

	cmds := ctrl.sentCommands()
	if len(cmds) != 1 {
		t.Fatalf("cmds = %#v, want 1", cmds)
	}
	mv, ok := cmds[0].(playback.MoveTracks)
	if !ok || !reflect.DeepEqual(mv.Indices, []int{1}) || mv.Target != 4 {
		t.Fatalf("cmd = %#v, want MoveTracks{Indices:[1], Target:4}", cmds[0])
	}
	if !g.plSelected[3] || len(g.plSelected) != 1 || g.plAnchor != 3 {
		t.Fatalf("selection after drop = %v anchor=%d, want {3} anchor=3", g.plSelected, g.plAnchor)
	}

	// Drag row 3 up above row 0 -> MoveTracks{Indices:[3], Target:0}.
	_, yStartUp := playlistRowPoint(topY, 3, 6)
	stepPlaylistDragInput(g, topY, x, yStartUp, true)
	_, yEndUp := playlistRowPoint(topY, 0, 2)
	stepPlaylistDragInput(g, topY, x, yEndUp, true)
	if g.plDrag.target != 0 {
		t.Fatalf("upward drag target = %d, want 0", g.plDrag.target)
	}
	_, suppress = stepPlaylistDragInput(g, topY, x, yEndUp, false)
	if !suppress {
		t.Fatal("release after upward drag should suppress click")
	}

	cmds = ctrl.sentCommands()
	if len(cmds) != 2 {
		t.Fatalf("cmds = %#v, want 2", cmds)
	}
	mv2, ok := cmds[1].(playback.MoveTracks)
	if !ok || !reflect.DeepEqual(mv2.Indices, []int{3}) || mv2.Target != 0 {
		t.Fatalf("cmd[1] = %#v, want MoveTracks{Indices:[3], Target:0}", cmds[1])
	}
}

func TestPlaylistDragMultiSelectAndUnselectedRow(t *testing.T) {
	g, ctrl := newPlaylistDragGame(t, 6, false)
	topY := g.plTop()

	// Pre-select non-contiguous rows {1, 3}.
	g.plSelected[1] = true
	g.plSelected[3] = true
	g.plAnchor = 1

	// Drag row 3 down to bottom of row 5 (slot 6).
	x, yStart := playlistRowPoint(topY, 3, 6)
	stepPlaylistDragInput(g, topY, x, yStart, true)
	_, yEnd := playlistRowPoint(topY, 5, 10)
	stepPlaylistDragInput(g, topY, x, yEnd, true)
	_, suppress := stepPlaylistDragInput(g, topY, x, yEnd, false)
	if !suppress {
		t.Fatal("expected click suppression after multi-track drag")
	}

	cmds := ctrl.sentCommands()
	if len(cmds) != 1 {
		t.Fatalf("cmds = %#v, want 1", cmds)
	}
	mvs, ok := cmds[0].(playback.MoveTracks)
	if !ok || !reflect.DeepEqual(mvs.Indices, []int{1, 3}) || mvs.Target != 6 {
		t.Fatalf("cmd = %#v, want MoveTracks{Indices:[1 3], Target:6}", cmds[0])
	}
	// Contiguous block [4, 5], grabbed row was second element (offset 1) -> anchor=5.
	if !g.plSelected[4] || !g.plSelected[5] || len(g.plSelected) != 2 || g.plAnchor != 5 {
		t.Fatalf("selection after multi-drop = %v anchor=%d, want {4,5} anchor=5", g.plSelected, g.plAnchor)
	}

	// Dragging an unselected row (0) replaces selection with just {0} and sends MoveTracks.
	_, yUnselected := playlistRowPoint(topY, 0, 6)
	stepPlaylistDragInput(g, topY, x, yUnselected, true)
	_, yDest := playlistRowPoint(topY, 2, 10)
	stepPlaylistDragInput(g, topY, x, yDest, true)
	stepPlaylistDragInput(g, topY, x, yDest, false)

	cmds = ctrl.sentCommands()
	if len(cmds) != 2 {
		t.Fatalf("cmds = %#v, want 2", cmds)
	}
	mv, ok := cmds[1].(playback.MoveTracks)
	if !ok || !reflect.DeepEqual(mv.Indices, []int{0}) || mv.Target != 3 {
		t.Fatalf("cmd[1] = %#v, want MoveTracks{Indices:[0], Target:3}", cmds[1])
	}
	if !g.plSelected[2] || len(g.plSelected) != 1 {
		t.Fatalf("selection after dragging unselected row = %v, want {2}", g.plSelected)
	}
}

func TestPlaylistDragThresholdNoOpModifiersCancelAndGuards(t *testing.T) {
	g, ctrl := newPlaylistDragGame(t, 5, false)
	topY := g.plTop()
	x, yRow1 := playlistRowPoint(topY, 1, 6)

	// 1. Sub-threshold jitter (< 4px) does not activate drag or suppress click.
	stepPlaylistDragInput(g, topY, x, yRow1, true)
	stepPlaylistDragInput(g, topY, x, yRow1+2, true)
	if g.plDrag.active {
		t.Fatal("sub-threshold move should not activate drag")
	}
	clicked, suppress := stepPlaylistDragInput(g, topY, x, yRow1+2, false)
	if suppress || clicked != playlistRowWidgetIDs[1] {
		t.Fatalf("sub-threshold release = clicked:%q suppress:%v, want %q, false", clicked, suppress, playlistRowWidgetIDs[1])
	}

	// 2. Dragging onto same row's no-op slot suppresses click and emits no command.
	stepPlaylistDragInput(g, topY, x, yRow1, true)
	stepPlaylistDragInput(g, topY, x, yRow1+5, true) // still slot 1 or 2 (no-op for row 1)
	if !g.plDrag.active {
		t.Fatal("expected drag active after >4px move")
	}
	_, suppress = stepPlaylistDragInput(g, topY, x, yRow1+5, false)
	if !suppress {
		t.Fatal("no-op drag release should still suppress click")
	}
	if len(ctrl.sentCommands()) != 0 {
		t.Fatalf("no-op drop sent commands: %#v", ctrl.sentCommands())
	}

	// 3. Ctrl or Shift held, or popup menu open -> does not arm drag.
	g.pointer.Update(x, yRow1, true, g.activeWidgets())
	g.updatePlaylistDragAt(topY, yRow1, true, true, true, false)
	if g.plDrag.armed {
		t.Fatal("Ctrl-held press should not arm drag")
	}
	g.pointer.Update(x, yRow1, false, g.activeWidgets())
	g.updatePlaylistDragAt(topY, yRow1, false, false, false, false)

	g.pointer.Update(x, yRow1, true, g.activeWidgets())
	g.updatePlaylistDragAt(topY, yRow1, true, true, false, true)
	if g.plDrag.armed {
		t.Fatal("Shift-held press should not arm drag")
	}
	g.pointer.Update(x, yRow1, false, g.activeWidgets())
	g.updatePlaylistDragAt(topY, yRow1, false, false, false, false)

	g.plMenu = plMenuAdd
	stepPlaylistDragInput(g, topY, x, yRow1, true)
	if g.plDrag.armed {
		t.Fatal("press while popup menu open should not arm drag")
	}
	stepPlaylistDragInput(g, topY, x, yRow1, false)
	g.plMenu = plMenuNone

	// 4. Escape cancel while dragging suppresses click on subsequent release and sends nothing.
	stepPlaylistDragInput(g, topY, x, yRow1, true)
	_, yRow3 := playlistRowPoint(topY, 3, 10)
	stepPlaylistDragInput(g, topY, x, yRow3, true)
	if !g.plDrag.active {
		t.Fatal("expected active drag before Escape")
	}
	if !g.cancelPlaylistDrag() {
		t.Fatal("cancelPlaylistDrag = false, want true")
	}
	if g.plDrag.active || !g.plDrag.canceled {
		t.Fatalf("after cancel: active=%v canceled=%v", g.plDrag.active, g.plDrag.canceled)
	}
	_, suppress = stepPlaylistDragInput(g, topY, x, yRow3, false)
	if !suppress {
		t.Fatal("release after Escape cancel must suppress click")
	}
	if len(ctrl.sentCommands()) != 0 {
		t.Fatalf("canceled drag sent commands: %#v", ctrl.sentCommands())
	}

	// 5. Window focus loss or external queue length/rev change cancels active drag.
	stepPlaylistDragInput(g, topY, x, yRow1, true)
	stepPlaylistDragInput(g, topY, x, yRow3, true)
	g.windowFocused = false
	stepPlaylistDragInput(g, topY, x, yRow3, true)
	if g.plDrag.active || g.plDrag.armed {
		t.Fatal("focus loss should cancel drag")
	}
	stepPlaylistDragInput(g, topY, x, yRow3, false)
	g.windowFocused = true

	stepPlaylistDragInput(g, topY, x, yRow1, true)
	stepPlaylistDragInput(g, topY, x, yRow3, true)
	ctrl.setSnapshot(playback.Snapshot{Queue: makeDragTestTracks(3), Index: 0})
	if err := g.Update(); err != nil {
		t.Fatalf("Update = %v", err)
	}
	if g.plDrag.active || g.plDrag.armed {
		t.Fatal("external queue resize should cancel drag")
	}

	// 6. QueueRev bump even with identical queue length cancels active drag.
	stepPlaylistDragInput(g, topY, x, yRow1, false)
	stepPlaylistDragInput(g, topY, x, yRow1, true)
	stepPlaylistDragInput(g, topY, x, yRow3, true)
	ctrl.setSnapshot(playback.Snapshot{Queue: makeDragTestTracks(3), QueueRev: 7, Index: 0})
	if err := g.Update(); err != nil {
		t.Fatalf("Update = %v", err)
	}
	if g.plDrag.active || g.plDrag.armed {
		t.Fatal("QueueRev change with identical queue length should cancel drag")
	}
}

func TestPlaylistDragAutoScrollAndRenderCache(t *testing.T) {
	g, ctrl := newPlaylistDragGame(t, 20, true)
	topY := g.plTop()
	screen := ebiten.NewImage(WindowWidth, g.canvasHeight())
	g.Draw(screen)
	initialRedraws := g.plCache.redraws

	// Start dragging row 2 down past the bottom edge to trigger auto-scroll.
	x, yRow2 := playlistRowPoint(topY, 2, 6)
	stepPlaylistDragInput(g, topY, x, yRow2, true)
	yBelow := topY + 196
	for i := 0; i < listDragFastScrollTicks; i++ {
		stepPlaylistDragInput(g, topY, x, yBelow, true)
	}
	if g.plScroll != 1 {
		t.Fatalf("plScroll after bottom-edge drag = %d, want 1", g.plScroll)
	}
	if g.plDrag.target != 14 {
		t.Fatalf("plDrag.target after scroll = %d, want 14", g.plDrag.target)
	}

	// Drawing while dragging redraws plCache cleanly.
	g.Draw(screen)
	if g.plCache.dirty || g.plCache.redraws <= initialRedraws {
		t.Fatalf("plCache did not redraw during active drag: dirty=%v redraws=%d (was %d)", g.plCache.dirty, g.plCache.redraws, initialRedraws)
	}
	dragRedraws := g.plCache.redraws

	// Drag past top edge to scroll back up to 0.
	yAbove := topY + 18
	for i := 0; i < listDragFastScrollTicks; i++ {
		stepPlaylistDragInput(g, topY, x, yAbove, true)
	}
	if g.plScroll != 0 {
		t.Fatalf("plScroll after top-edge drag = %d, want 0", g.plScroll)
	}
	if g.plDrag.target != 0 {
		t.Fatalf("plDrag.target at top edge = %d, want 0", g.plDrag.target)
	}

	// Release at top -> MoveTracks{Indices:[2], Target:0} and cache stabilizes.
	stepPlaylistDragInput(g, topY, x, yAbove, false)
	cmds := ctrl.sentCommands()
	if len(cmds) != 1 {
		t.Fatalf("cmds = %#v, want 1", cmds)
	}
	if mv, ok := cmds[0].(playback.MoveTracks); !ok || !reflect.DeepEqual(mv.Indices, []int{2}) || mv.Target != 0 {
		t.Fatalf("cmd = %#v, want MoveTracks{Indices:[2], Target:0}", cmds[0])
	}

	g.Draw(screen)
	if g.plDrag.active || g.plDrag.target != -1 || g.plCache.dirty || g.plCache.redraws <= dragRedraws {
		t.Fatalf("plCache did not settle after drag release: dragActive=%v target=%d dirty=%v redraws=%d (was %d)",
			g.plDrag.active, g.plDrag.target, g.plCache.dirty, g.plCache.redraws, dragRedraws)
	}
	drawsBefore := g.drawCount
	g.Draw(screen)
	if g.drawCount != drawsBefore {
		t.Fatalf("expected skip-draw after drag release, drawCount %d -> %d", drawsBefore, g.drawCount)
	}
}

func browserQueueRowPoint(dy, row, offsetY int) (int, int) {
	return 80, ResultListBounds.Min.Y + dy + row*ResultRowHeight + offsetY
}

func stepBrowserQueueDragInput(g *Game, dy, cx, cy int, pressed bool) (clicked string, suppress bool) {
	justPressed := pressed && !g.pointer.Pressed()
	clicked = g.pointer.Update(cx, cy, pressed, g.activeWidgets())
	suppress = g.updateBrowserQueueDrag(dy, cy, pressed, justPressed)
	return clicked, suppress
}

func TestBrowserQueueDragReorderCancelAutoScrollAndRender(t *testing.T) {
	g, ctrl := newPlaylistDragGame(t, 10, true)
	g.bottom = bottomBrowser
	g.switchBrowserTab(browserTabQueue)
	g.ensureBrowserCache()
	plTop := g.plTop()
	screen := ebiten.NewImage(WindowWidth, g.canvasHeight())
	g.Draw(screen)
	initialRedraws := g.browserCache.redraws

	// 1. Drag row 1 down past row 4 (slot 5 -> MoveTracks{[1], 5}) and suppress click.
	x, yStart := browserQueueRowPoint(plTop, 1, 11)
	stepBrowserQueueDragInput(g, plTop, x, yStart, true)
	if !g.queueDrag.armed || g.queueDrag.active {
		t.Fatalf("after press: armed=%v active=%v, want true, false", g.queueDrag.armed, g.queueDrag.active)
	}
	_, yEnd := browserQueueRowPoint(plTop, 4, 17)
	stepBrowserQueueDragInput(g, plTop, x, yEnd, true)
	if !g.queueDrag.active || g.queueDrag.target != 5 {
		t.Fatalf("during drag: active=%v target=%d, want true, 5", g.queueDrag.active, g.queueDrag.target)
	}

	g.Draw(screen)
	if g.browserCache.dirty || g.browserCache.redraws <= initialRedraws {
		t.Fatalf("browserCache did not redraw during active queue drag: dirty=%v redraws=%d (was %d)",
			g.browserCache.dirty, g.browserCache.redraws, initialRedraws)
	}
	dragRedraws := g.browserCache.redraws

	_, suppress := stepBrowserQueueDragInput(g, plTop, x, yEnd, false)
	if !suppress {
		t.Fatal("release after browser queue drag should suppress click")
	}
	cmds := ctrl.sentCommands()
	if len(cmds) != 1 {
		t.Fatalf("cmds = %#v, want 1", cmds)
	}
	if mv, ok := cmds[0].(playback.MoveTracks); !ok || !reflect.DeepEqual(mv.Indices, []int{1}) || mv.Target != 5 || g.queueSelected != 4 {
		t.Fatalf("cmd = %#v queueSelected=%d, want MoveTracks{[1], 5} and queueSelected=4", cmds[0], g.queueSelected)
	}

	// 2. Drag row 3 up above row 0 -> MoveTracks{[3], 0}.
	_, yRow3 := browserQueueRowPoint(plTop, 3, 11)
	stepBrowserQueueDragInput(g, plTop, x, yRow3, true)
	_, yRow0Top := browserQueueRowPoint(plTop, 0, 3)
	stepBrowserQueueDragInput(g, plTop, x, yRow0Top, true)
	_, suppress = stepBrowserQueueDragInput(g, plTop, x, yRow0Top, false)
	if !suppress {
		t.Fatal("release after upward queue drag should suppress click")
	}
	cmds = ctrl.sentCommands()
	if len(cmds) != 2 {
		t.Fatalf("cmds = %#v, want 2", cmds)
	}
	if mv, ok := cmds[1].(playback.MoveTracks); !ok || !reflect.DeepEqual(mv.Indices, []int{3}) || mv.Target != 0 {
		t.Fatalf("cmd[1] = %#v, want MoveTracks{[3], 0}", cmds[1])
	}

	// 3. No-op drop emits no command and suppresses click.
	_, yRow2 := browserQueueRowPoint(plTop, 2, 11)
	stepBrowserQueueDragInput(g, plTop, x, yRow2, true)
	stepBrowserQueueDragInput(g, plTop, x, yRow2+5, true)
	_, suppress = stepBrowserQueueDragInput(g, plTop, x, yRow2+5, false)
	if !suppress || len(ctrl.sentCommands()) != 2 {
		t.Fatalf("no-op queue drag: suppress=%v cmds=%d, want true, 2", suppress, len(ctrl.sentCommands()))
	}

	// 4. Escape cancels active drag and suppresses click on release.
	stepBrowserQueueDragInput(g, plTop, x, yRow2, true)
	stepBrowserQueueDragInput(g, plTop, x, yEnd, true)
	if !g.cancelBrowserQueueDrag() {
		t.Fatal("cancelBrowserQueueDrag = false, want true")
	}
	_, suppress = stepBrowserQueueDragInput(g, plTop, x, yEnd, false)
	if !suppress || len(ctrl.sentCommands()) != 2 {
		t.Fatalf("canceled queue drag: suppress=%v cmds=%d, want true, 2", suppress, len(ctrl.sentCommands()))
	}

	// 5. Auto-scroll past bottom edge (>6 tracks) adjusts queueScroll and queueDragTarget.
	g.queueScroll = 0
	stepBrowserQueueDragInput(g, plTop, x, yRow2, true)
	yBelow := ResultListBounds.Max.Y + plTop + 2
	for i := 0; i < listDragFastScrollTicks; i++ {
		stepBrowserQueueDragInput(g, plTop, x, yBelow, true)
	}
	if g.queueScroll != 1 || g.queueDrag.target != 7 {
		t.Fatalf("after bottom auto-scroll: queueScroll=%d target=%d, want 1, 7", g.queueScroll, g.queueDrag.target)
	}
	stepBrowserQueueDragInput(g, plTop, x, yBelow, false)

	g.Draw(screen)
	if g.queueDrag.active || g.queueDrag.target != -1 || g.browserCache.dirty || g.browserCache.redraws <= dragRedraws {
		t.Fatalf("browserCache still dirty or did not settle after release: dragActive=%v target=%d dirty=%v redraws=%d (was %d)",
			g.queueDrag.active, g.queueDrag.target, g.browserCache.dirty, g.browserCache.redraws, dragRedraws)
	}
}
