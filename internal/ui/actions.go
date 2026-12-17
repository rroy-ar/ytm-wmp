package ui

import (
	"image"
	"log/slog"
	"strings"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"

	"github.com/rroy-ar/ytm-wmp/internal/playback"
)

var widgetActions = map[string]uiAction{
	WidgetMainShade:      actionToggleMainShade,
	WidgetMainDoubleSize: actionToggleDoubleSize,
	WidgetMainMinimize:   actionMinimize,
	WidgetMainClose:      actionQuit,
	WidgetMainTime:       actionToggleTimeMode,
	WidgetMainVis:        actionCycleVis,
	WidgetMainEQ:         actionToggleEQ,
	WidgetMainPL:         actionTogglePL,
	WidgetMainSkin:       actionOpenSkinPicker,
	WidgetMainShadeEject: actionFocusSearch,
	WidgetPrevious:       actionPrev,
	WidgetMainShadePrev:  actionPrev,
	WidgetPlay:           actionPlay,
	WidgetMainShadePlay:  actionPlay,
	WidgetPause:          actionPause,
	WidgetMainShadePause: actionPause,
	WidgetStop:           actionStop,
	WidgetMainShadeStop:  actionStop,
	WidgetNext:           actionNext,
	WidgetMainShadeNext:  actionNext,
	WidgetMainShuffle:    actionToggleShuffle,
	WidgetMainRepeat:     actionCycleRepeat,
}

func (g *Game) dispatchAction(a uiAction) {
	switch a {
	case actionToggleMainShade:
		g.panels[panelMain].shaded = !g.panels[panelMain].shaded
		g.dragSlider = ""
		g.syncWindowSize()
		g.markConfigDirty()
	case actionToggleDoubleSize:
		g.toggleDoubleSize()
	case actionMinimize:
		if g.windowControls.Minimize != nil {
			g.windowControls.Minimize()
		}
	case actionQuit:
		g.quitRequested = true
	case actionToggleTimeMode:
		g.timeRemaining = !g.timeRemaining
		g.markConfigDirty()
	case actionCycleVis:
		g.cycleVisMode()
	case actionToggleEQ:
		g.panels[panelEQ].visible = !g.panels[panelEQ].visible
		g.syncWindowSize()
		g.markConfigDirty()
	case actionTogglePL:
		g.panels[panelPlaylist].visible = !g.panels[panelPlaylist].visible
		g.plMenu = plMenuNone
		g.syncWindowSize()
		g.markConfigDirty()
	case actionToggleSettings:
		if g.inSettings() {
			g.bottom = bottomBrowser
		} else {
			g.openSettings()
		}
	case actionFocusSearch:
		g.focusSearch()
	case actionOpenSkinPicker:
		g.clearError()
		g.openSkinPicker()
	case actionPrev:
		if g.ctrl != nil {
			g.clearError()
			g.ctrl.Send(playback.Prev{})
		}
	case actionPlay:
		if g.ctrl != nil {
			g.clearError()
			g.ctrl.Send(playback.Play{})
		}
	case actionPause:
		if g.ctrl != nil {
			g.ctrl.Send(playback.Pause{})
		}
	case actionTogglePlayPause:
		if g.ctrl != nil {
			g.clearError()
			g.ctrl.Send(playback.TogglePlayPause{})
		}
	case actionStop:
		if g.ctrl != nil {
			g.clearError()
			g.ctrl.Send(playback.Stop{})
		}
	case actionNext:
		if g.ctrl != nil {
			g.clearError()
			g.ctrl.Send(playback.Next{})
		}
	case actionToggleShuffle:
		if g.ctrl != nil {
			next := !g.snap.Shuffle
			g.ctrl.Send(playback.SetShuffle{Enabled: next})
			g.markConfigDirty()
			if next {
				g.setTransientStatus("SHUFFLE: ON")
			} else {
				g.setTransientStatus("SHUFFLE: OFF")
			}
		}
	case actionCycleRepeat:
		if g.ctrl != nil {
			next := (g.snap.Repeat + 1) % 3
			g.ctrl.Send(playback.SetRepeat{Mode: next})
			g.markConfigDirty()
			g.setTransientStatus("REPEAT: " + strings.ToUpper(next.String()))
		}
	case actionToggleAutoplay:
		if g.ctrl != nil {
			g.ctrl.Send(playback.SetAutoplay{Enabled: !g.snap.Autoplay})
			g.markConfigDirty()
		}
	}
}

func (g *Game) onClick(id string) {
	defer g.markDirty(dirtyAll)
	if g.onToastClick(id) {
		return
	}
	if g.onEQClick(id) {
		return
	}
	if g.onPlaylistClick(id) {
		return
	}
	if g.onBrowserClick(id) {
		return
	}
	if act, ok := widgetActions[id]; ok {
		slog.Debug("ui action", "widget", id)
		g.dispatchAction(act)
	}
}

func (g *Game) handleKeys() {
	if g.handleSettingsKeys() {
		return
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyF2) {
		g.dispatchAction(actionToggleSettings)
		return
	}
	if !g.artModalOpen() && isPasteJustPressed() {
		if g.focusedPanel == panelPlaylist && !g.inBrowser() && g.showPL() && !g.plShaded() && !g.searchFocused {
			g.importM3UFromClipboard()
			return
		}
		g.pasteSearch()
		return
	}
	if !g.searchFocused && inpututil.IsKeyJustPressed(ebiten.KeySlash) {
		g.dispatchAction(actionFocusSearch)
		return
	}
	if g.searchFocused {
		g.handleSearchKeys()
		return
	}
	if isCtrlOrMetaPressed() && inpututil.IsKeyJustPressed(ebiten.KeyD) {
		g.dispatchAction(actionToggleDoubleSize)
		return
	}
	if g.artModalOpen() && inpututil.IsKeyJustPressed(ebiten.KeyEscape) {
		g.modal = modalNone
		return
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyEscape) && g.dismissActiveToast() {
		return
	}
	if g.inBrowser() && g.showPL() && inpututil.IsKeyJustPressed(ebiten.KeyEscape) {
		if g.cancelBrowserQueueDrag() {
			return
		}
		g.closeCatalog()
		return
	}
	g.handlePlaylistKeys()

	if g.ctrl == nil {
		return
	}
	snap := g.snap

	if inpututil.IsKeyJustPressed(ebiten.KeySpace) {
		g.dispatchAction(actionTogglePlayPause)
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyS) {
		g.dispatchAction(actionStop)
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyZ) {
		g.dispatchAction(actionPrev)
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyB) {
		g.dispatchAction(actionNext)
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyLeft) {
		g.ctrl.Send(playback.SeekRelative{Delta: -seekStep})
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyRight) {
		g.ctrl.Send(playback.SeekRelative{Delta: seekStep})
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyUp) {
		g.ctrl.Send(playback.SetVolume{Volume: snap.Volume + volumeStep})
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyDown) {
		g.ctrl.Send(playback.SetVolume{Volume: snap.Volume - volumeStep})
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyR) {
		g.dispatchAction(actionCycleRepeat)
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyH) {
		g.dispatchAction(actionToggleShuffle)
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyA) {
		g.dispatchAction(actionToggleAutoplay)
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyE) {
		g.dispatchAction(actionToggleEQ)
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyP) {
		g.dispatchAction(actionTogglePL)
	}
}

// titlebarPanelAt returns the panel whose title bar contains pt, excluding the
// window buttons on its right edge.
func (g *Game) titlebarPanelAt(pt image.Point) (panelKind, bool) {
	switch {
	case pt.Y >= 0 && pt.Y < ShadeWindowHeight:
		if (!g.mainShaded() && pt.X >= 0 && pt.X < MainMinimizeBounds.Min.X) || (g.mainShaded() && pt.X >= 0 && pt.X < 168) {
			return panelMain, true
		}
	case g.showEQ() && pt.Y >= g.eqTop() && pt.Y < g.eqTop()+ShadeWindowHeight:
		if !g.eqShaded() && pt.X >= 0 && pt.X < 254 {
			return panelEQ, true
		} else if g.eqShaded() && ((pt.X >= 0 && pt.X < 61) || (pt.X > 158 && pt.X < 164) || (pt.X > 206 && pt.X < 254)) {
			return panelEQ, true
		}
	case g.showPL() && (!g.inBrowser() || g.plShaded()) && pt.Y >= g.plTop() && pt.Y < g.plTop()+ShadeWindowHeight:
		if pt.X >= 0 && pt.X < 254 {
			return panelPlaylist, true
		}
	}
	return 0, false
}

// handleTitlebarDoubleClick observes a press and reports whether it completed a
// double-click, which toggles WindowShade for that panel.
func (g *Game) handleTitlebarDoubleClick(pt image.Point, now time.Time) bool {
	pKind, ok := g.titlebarPanelAt(pt)
	if !ok || !g.titleClick.Observe(int(pKind), now) {
		return false
	}
	g.panels[pKind].shaded = !g.panels[pKind].shaded
	switch pKind {
	case panelMain:
		g.dragSlider = ""
	case panelEQ:
		g.eqDragBand = -1
		g.eqShadeDrag = ""
	case panelPlaylist:
		g.plMenu = plMenuNone
	}
	g.syncWindowSize()
	g.markConfigDirty()
	return true
}

func (g *Game) updatePanelFocus(pt image.Point) {
	switch {
	case pt.Y < g.mainHeight():
		g.focusedPanel = panelMain
	case g.showEQ() && pt.Y < g.plTop():
		g.focusedPanel = panelEQ
	case g.showPL():
		g.focusedPanel = panelPlaylist
	default:
		g.focusedPanel = panelMain
	}
}

// onMainRightClick opens the skin picker, as the main window's skin button
// does, when pt lies on the main window. It reports whether it did.
func (g *Game) onMainRightClick(pt image.Point) bool {
	if g.pointer.Pressed() || !pt.In(image.Rect(0, 0, MainWindowWidth, g.mainHeight())) {
		return false
	}
	g.dispatchAction(actionOpenSkinPicker)
	return true
}
