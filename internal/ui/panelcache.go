package ui

import (
	"image"
	"math"
	"strings"
	"time"

	"github.com/hajimehoshi/ebiten/v2"

	"github.com/rroy-ar/ytm-wmp/internal/playback"
	"github.com/rroy-ar/ytm-wmp/internal/store"
	"github.com/rroy-ar/ytm-wmp/internal/ui/skinview"
)

type dirtyBits uint8

const (
	dirtyMain dirtyBits = 1 << iota
	dirtyEQ
	dirtyPL
	dirtyBrowser
	dirtyCompositor

	dirtyAll = dirtyMain | dirtyEQ | dirtyPL | dirtyBrowser | dirtyCompositor
)

type panelCache struct {
	img     *ebiten.Image
	dirty   bool
	redraws uint64
}

func (p *panelCache) ensure(w, h int) {
	if p.img == nil {
		p.img = ebiten.NewImage(w, h)
		p.dirty = true
	}
}

func (p *panelCache) markDirty() {
	p.dirty = true
}

func (p *panelCache) deallocate() {
	if p.img != nil {
		p.img.Deallocate()
		p.img = nil
	}
	p.dirty = true
}

// drawStamp records the lightweight render-compositor inputs checked inside
// Draw() without recomputing full UI state or hashing list windows.
type drawStamp struct {
	screen         *ebiten.Image
	bounds         image.Rectangle
	minimized      bool
	visEpoch       uint64
	debug          bool
	pointerHot     string
	pointerActive  string
	pointerPressed bool
}

// uiDigest is a flat, allocation-free snapshot of UI/panel state diffed at the
// end of Update() to mark only affected panels dirty.
type uiDigest struct {
	valid bool

	// Layout & skin state
	view          *skinview.View
	scale         float64
	windowFocused bool
	focusedPanel  panelKind
	panels        [3]panelSlot
	bottom        bottomMode
	modal         activeModal

	// Playback & main window state
	state           playback.State
	trackID         string
	trackTitle      string
	trackArtist     string
	displaySec      int
	posSec          int
	plClockSec      int
	durSec          int
	volStep         int
	balStep         int
	shuffle         bool
	repeat          playback.RepeatMode
	autoplay        bool
	timeRemaining   bool
	pauseBlink      bool
	dragSlider      string
	seekPreviewStep int
	marqueeMsg      string
	marqueeStep     uint64
	marqueeScroll   int
	visMode         visMode
	visImgReady     bool

	// EQ panel state
	eqOn       bool
	eqAuto     bool
	eqPreamp   float64
	eqBands    [10]float64
	eqDragBand int

	// Playlist panel state
	plScroll       int
	plAnchor       int
	queueRev       uint64
	queueIdx       int
	queueLen       int
	queueHeadID    string
	queueHeadTitle string
	plRowsHash     uint64
	plSelCount     int
	plSelHash      uint64
	plMenu         playlistMenuKind
	plScrollDrag   bool
	plDragActive   bool
	plDragTarget   int
	plStatus       string
	plStatusActive bool

	// Browser & Settings panel state
	activeTab       browserTab
	searchQuery     string
	searchFocused   bool
	searchCaret     int
	searchPreedit   string
	caretBlink      bool
	searchStatus    string
	selectedResult  int
	scrollOffset    int
	queueSelected   int
	queueScroll     int
	queueDragActive bool
	queueDragFrom   int
	queueDragTarget int
	detailDepth     int
	detailShowAlb   bool
	detailSelected  int
	detailScroll    int
	detailTitle     string
	browserCount    int
	browserListHash uint64
	artEpoch        uint64

	// Settings panel state
	skinName    string
	skinPath    string
	bufferMs    int
	crossfade   time.Duration
	discord     bool
	cacheDir    string
	cacheMaxMB  int
	cacheFiles  int
	cacheBytes  int64
	ytOK        bool
	ytVer       string
	ytPath      string
	ffOK        bool
	ffVer       string
	ffPath      string
	toolPending int
	editTarget  settingsEditTarget
	editText    string
	editCaret   int

	// Toast & debug overlay state
	toastActive bool
	toastMsg    string
	toastKind   toastKind
	toastAction string
	ctxMenuOpen bool
	ctxMenuAt   image.Point
	debug       bool
	debugTick   uint64
	debugCur    image.Point
}

type panelCacheState struct {
	eqCache      panelCache
	plCache      panelCache
	browserCache panelCache
	screenDirty  dirtyBits
	prevDigest   uiDigest
	lastStamp    drawStamp
	hasDrawn     bool
	drawCount    uint64
}

func (g *Game) markDirty(bits dirtyBits) {
	g.screenDirty |= bits
	if bits&dirtyEQ != 0 {
		g.eqCache.markDirty()
	}
	if bits&dirtyPL != 0 {
		g.plCache.markDirty()
	}
	if bits&dirtyBrowser != 0 {
		g.browserCache.markDirty()
	}
}

func (g *Game) invalidatePanelCaches() {
	g.visDirty = true
	g.visTickCountdown = 0
	g.resetVisRowCache()
	g.markDirty(dirtyAll)
}

func panelBitForWidget(id string) dirtyBits {
	switch {
	case id == "":
		return 0
	case strings.HasPrefix(id, "eq."):
		return dirtyEQ
	case strings.HasPrefix(id, "playlist."), strings.HasPrefix(id, "plmenu."):
		return dirtyPL
	case strings.HasPrefix(id, "browser."), strings.HasPrefix(id, "settings."),
		strings.HasPrefix(id, "search."), strings.HasPrefix(id, "detail."),
		strings.HasPrefix(id, "queue."), strings.HasPrefix(id, "art."):
		return dirtyBrowser
	case id == WidgetToastAction || id == WidgetToastBody || id == WidgetToastDismiss,
		strings.HasPrefix(id, "ctxmenu."):
		return dirtyCompositor
	default:
		return dirtyMain
	}
}

func (g *Game) currentDrawStamp(screen *ebiten.Image, bounds image.Rectangle) drawStamp {
	hot := ""
	if g.debug || g.plMenu != plMenuNone || g.ctxMenu.open {
		hot = g.pointer.Hot()
	}
	return drawStamp{
		screen:         screen,
		bounds:         bounds,
		minimized:      g.windowMinimized,
		visEpoch:       g.visEpoch,
		debug:          g.debug,
		pointerHot:     hot,
		pointerActive:  g.pointer.Active(),
		pointerPressed: g.pointer.Pressed(),
	}
}

func (g *Game) prepareDraw(screen *ebiten.Image, bounds image.Rectangle) bool {
	if g.hasDrawn && g.windowMinimized && screen == g.lastStamp.screen {
		return false
	}
	cur := g.currentDrawStamp(screen, bounds)
	if !g.hasDrawn {
		g.markDirty(dirtyAll)
		return true
	}
	prev := g.lastStamp
	if cur.screen != prev.screen || cur.bounds != prev.bounds ||
		cur.minimized != prev.minimized || cur.visEpoch != prev.visEpoch ||
		cur.debug != prev.debug {
		g.screenDirty |= dirtyCompositor
	}
	if cur.pointerActive != prev.pointerActive || cur.pointerPressed != prev.pointerPressed {
		g.markDirty(panelBitForWidget(prev.pointerActive) | panelBitForWidget(cur.pointerActive) | dirtyCompositor)
	}
	if cur.pointerHot != prev.pointerHot {
		g.markDirty(panelBitForWidget(prev.pointerHot) | panelBitForWidget(cur.pointerHot) | dirtyCompositor)
	}
	return g.screenDirty != 0
}

func updateField[T comparable](dst *T, val T, dirty *dirtyBits, mask dirtyBits) {
	if *dst != val {
		*dst = val
		*dirty |= mask
	}
}

func (g *Game) syncUIDigest(now time.Time) {
	d := &g.prevDigest
	first := !d.valid
	d.valid = true
	snap := g.snap

	var bits dirtyBits
	if first {
		bits = dirtyAll
	}

	var layoutBits dirtyBits
	updateField(&d.view, g.view, &layoutBits, dirtyAll)
	updateField(&d.scale, store.SanitizeScale(g.scale), &layoutBits, dirtyAll)
	updateField(&d.panels, g.panels, &layoutBits, dirtyAll)
	updateField(&d.bottom, g.bottom, &layoutBits, dirtyAll)
	updateField(&d.modal, g.modal, &layoutBits, dirtyBrowser)
	bits |= layoutBits

	winFocusedChanged := d.windowFocused != g.windowFocused
	focusedPanelChanged := d.focusedPanel != g.focusedPanel
	if winFocusedChanged || focusedPanelChanged {
		if winFocusedChanged {
			bits |= dirtyMain | dirtyEQ | dirtyPL
		} else {
			if d.focusedPanel == panelMain || g.focusedPanel == panelMain {
				bits |= dirtyMain
			}
			if d.focusedPanel == panelEQ || g.focusedPanel == panelEQ {
				bits |= dirtyEQ
			}
			if d.focusedPanel == panelPlaylist || g.focusedPanel == panelPlaylist {
				bits |= dirtyPL
			}
		}
		d.windowFocused = g.windowFocused
		d.focusedPanel = g.focusedPanel
	}

	updateField(&d.state, snap.State, &bits, dirtyMain|dirtyPL|dirtyBrowser)
	updateField(&d.trackID, snap.Track.ID, &bits, dirtyMain|dirtyBrowser)
	updateField(&d.trackTitle, snap.Track.Title, &bits, dirtyMain|dirtyBrowser)
	updateField(&d.trackArtist, snap.Track.Artist, &bits, dirtyMain|dirtyBrowser)
	updateField(&d.durSec, int(snap.Duration.Round(time.Second).Seconds()), &bits, dirtyMain|dirtyBrowser)
	updateField(&d.volStep, int(math.Round(clampUnit(snap.Volume)*1000)), &bits, dirtyMain)
	updateField(&d.balStep, int(math.Round(clampUnit((g.balance+1.0)/2.0)*1000)), &bits, dirtyMain)
	updateField(&d.shuffle, snap.Shuffle, &bits, dirtyMain)
	updateField(&d.repeat, snap.Repeat, &bits, dirtyMain)
	updateField(&d.timeRemaining, g.timeRemaining, &bits, dirtyMain)
	updateField(&d.dragSlider, g.dragSlider, &bits, dirtyMain)
	updateField(&d.visMode, g.visMode, &bits, dirtyMain)
	updateField(&d.visImgReady, g.visImg != nil, &bits, dirtyMain)

	var dispSec, posSec, plClockSec, seekStep int
	var pauseBlink bool
	if snap.State != playback.StateIdle {
		display := snap.Position
		if g.timeRemaining && snap.Duration > 0 {
			display = snap.Duration - snap.Position
		}
		if display < 0 {
			display = 0
		}
		dispSec = int(math.Floor(display.Seconds()))
		posSec = int(snap.Position.Round(time.Second).Seconds())
		plClockSec = int(math.Floor(snap.Position.Seconds()))
		if snap.State == playback.StatePaused {
			pauseBlink = (g.tick/30)%2 == 1
		}
		if snap.Duration > 0 {
			frac := float64(snap.Position) / float64(snap.Duration)
			if g.dragSlider == WidgetMainPosition || g.dragSlider == WidgetMainShadePos {
				frac = g.seekPreviewFrac
			}
			seekStep = int(math.Round(clampUnit(frac) * 1000))
		}
	}
	updateField(&d.displaySec, dispSec, &bits, dirtyMain)
	updateField(&d.posSec, posSec, &bits, dirtyBrowser)
	updateField(&d.plClockSec, plClockSec, &bits, dirtyPL)
	updateField(&d.pauseBlink, pauseBlink, &bits, dirtyMain)
	updateField(&d.seekPreviewStep, seekStep, &bits, dirtyMain)

	if first || d.marqueeStep != g.marqueeStep || (bits&dirtyMain) != 0 || (g.transientMsg != "" && now.Before(g.transientUntil)) {
		d.marqueeStep = g.marqueeStep
		msg := g.marqueeText(snap)
		updateField(&d.marqueeMsg, msg, &bits, dirtyMain)
		if !g.mainShaded() {
			updateField(&d.marqueeScroll, g.marqueeScrollPx(msg), &bits, dirtyMain)
		}
	}

	if g.showEQ() {
		if g.eqShaded() {
			if (bits & dirtyMain) != 0 {
				// Shade EQ shares main's canvas.
			}
		} else {
			updateField(&d.eqOn, g.eqOn, &bits, dirtyEQ)
			updateField(&d.eqAuto, g.eqAuto, &bits, dirtyEQ)
			updateField(&d.eqPreamp, g.eqPreamp, &bits, dirtyEQ)
			updateField(&d.eqBands, g.eqBands, &bits, dirtyEQ)
			updateField(&d.eqDragBand, g.eqDragBand, &bits, dirtyEQ)
		}
	}

	if g.showPL() && !g.plShaded() && !g.inBrowser() && g.view != nil {
		plDragTarget := -1
		if g.plDrag.active {
			plDragTarget = g.plDrag.target
		}
		var headID, headTitle string
		if len(snap.Queue) > 0 {
			headID = snap.Queue[0].ID
			headTitle = snap.Queue[0].Title
		}
		var status string
		var statusActive bool
		if g.plStatus != "" && now.Before(g.plStatusUntil) {
			status = g.plStatus
			statusActive = true
		}

		needHash := first || g.plCache.dirty ||
			d.queueRev != snap.QueueRev || d.queueLen != len(snap.Queue) ||
			d.plScroll != g.plScroll || d.plSelCount != len(g.plSelected) ||
			d.plAnchor != g.plAnchor || d.queueHeadID != headID || d.queueHeadTitle != headTitle

		updateField(&d.plScroll, g.plScroll, &bits, dirtyPL)
		updateField(&d.plAnchor, g.plAnchor, &bits, dirtyPL)
		updateField(&d.queueRev, snap.QueueRev, &bits, dirtyPL)
		updateField(&d.queueIdx, snap.Index, &bits, dirtyPL)
		updateField(&d.queueLen, len(snap.Queue), &bits, dirtyPL)
		updateField(&d.queueHeadID, headID, &bits, dirtyPL)
		updateField(&d.queueHeadTitle, headTitle, &bits, dirtyPL)
		updateField(&d.plSelCount, len(g.plSelected), &bits, dirtyPL)
		updateField(&d.plMenu, g.plMenu, &bits, dirtyPL)
		updateField(&d.plScrollDrag, g.plScrollDrag, &bits, dirtyPL)
		updateField(&d.plDragActive, g.plDrag.active, &bits, dirtyPL)
		updateField(&d.plDragTarget, plDragTarget, &bits, dirtyPL)
		updateField(&d.plStatus, status, &bits, dirtyPL)
		updateField(&d.plStatusActive, statusActive, &bits, dirtyPL)

		if needHash {
			rh, sh := g.visiblePlaylistHashes()
			updateField(&d.plRowsHash, rh, &bits, dirtyPL)
			updateField(&d.plSelHash, sh, &bits, dirtyPL)
		}
	}

	if g.showPL() && !g.plShaded() && (g.inBrowser() || g.view == nil) {
		if g.inSettings() {
			updateField(&d.skinName, g.skinName, &bits, dirtyBrowser)
			updateField(&d.skinPath, g.skinPath, &bits, dirtyBrowser)
			updateField(&d.bufferMs, g.bufferMs, &bits, dirtyBrowser)
			updateField(&d.crossfade, g.snap.Crossfade, &bits, dirtyBrowser)
			updateField(&d.discord, g.discord, &bits, dirtyBrowser)
			updateField(&d.cacheDir, g.cacheDir, &bits, dirtyBrowser)
			updateField(&d.cacheMaxMB, g.cacheMaxMB, &bits, dirtyBrowser)
			updateField(&d.cacheFiles, g.cacheFiles, &bits, dirtyBrowser)
			updateField(&d.cacheBytes, g.cacheBytes, &bits, dirtyBrowser)
			updateField(&d.ytOK, g.ytdlpStatus.OK, &bits, dirtyBrowser)
			updateField(&d.ytVer, g.ytdlpStatus.Version, &bits, dirtyBrowser)
			updateField(&d.ytPath, toolStatusPath(g.ytdlpStatus), &bits, dirtyBrowser)
			updateField(&d.ffOK, g.ffmpegStatus.OK, &bits, dirtyBrowser)
			updateField(&d.ffVer, g.ffmpegStatus.Version, &bits, dirtyBrowser)
			updateField(&d.ffPath, toolStatusPath(g.ffmpegStatus), &bits, dirtyBrowser)
			updateField(&d.toolPending, g.toolCheckPending, &bits, dirtyBrowser)
			updateField(&d.editTarget, g.editTarget, &bits, dirtyBrowser)
			updateField(&d.editText, g.editField.Text(), &bits, dirtyBrowser)
			updateField(&d.editCaret, g.editField.Caret(), &bits, dirtyBrowser)
			updateField(&d.caretBlink, g.editTarget != editTargetNone && (g.tick/20)%2 == 0, &bits, dirtyBrowser)
		} else {
			v := g.activeBrowserList()
			qDragFrom, qDragTarget := -1, -1
			if g.queueDrag.active {
				qDragFrom = g.queueDrag.pressRow
				qDragTarget = g.queueDrag.target
			}
			var detailShowAlb bool
			var detailSel, detailScroll int
			var detailTitle string
			if len(g.detailStack) > 0 {
				cur := g.detailStack[len(g.detailStack)-1]
				detailShowAlb = cur.showAlbums
				detailSel = cur.selected
				detailScroll = cur.scroll
				detailTitle = cur.detail.Collection.Title
			}
			bCount := v.len()
			needHash := first || g.browserCache.dirty ||
				d.activeTab != g.activeTab || d.queueRev != snap.QueueRev ||
				d.queueLen != len(snap.Queue) || d.scrollOffset != g.scrollOffset ||
				d.queueScroll != g.queueScroll || d.detailDepth != len(g.detailStack) ||
				d.detailShowAlb != detailShowAlb || d.detailScroll != detailScroll ||
				d.browserCount != bCount

			updateField(&d.activeTab, g.activeTab, &bits, dirtyBrowser)
			updateField(&d.searchQuery, g.searchQuery, &bits, dirtyBrowser)
			updateField(&d.searchFocused, g.searchFocused, &bits, dirtyBrowser)
			updateField(&d.searchCaret, g.searchField.Caret(), &bits, dirtyBrowser)
			updateField(&d.searchPreedit, g.searchField.Preedit(), &bits, dirtyBrowser)
			updateField(&d.caretBlink, g.searchFocused && !g.artModalOpen() && (g.tick/20)%2 == 0, &bits, dirtyBrowser)
			updateField(&d.searchStatus, g.searchStatus, &bits, dirtyBrowser)
			updateField(&d.selectedResult, g.selectedResult, &bits, dirtyBrowser)
			updateField(&d.scrollOffset, g.scrollOffset, &bits, dirtyBrowser)
			updateField(&d.queueSelected, g.queueSelected, &bits, dirtyBrowser)
			updateField(&d.queueScroll, g.queueScroll, &bits, dirtyBrowser)
			updateField(&d.queueRev, snap.QueueRev, &bits, dirtyBrowser)
			updateField(&d.queueIdx, snap.Index, &bits, dirtyBrowser)
			updateField(&d.queueLen, len(snap.Queue), &bits, dirtyBrowser)
			updateField(&d.queueDragActive, g.queueDrag.active, &bits, dirtyBrowser)
			updateField(&d.queueDragFrom, qDragFrom, &bits, dirtyBrowser)
			updateField(&d.queueDragTarget, qDragTarget, &bits, dirtyBrowser)
			updateField(&d.detailDepth, len(g.detailStack), &bits, dirtyBrowser)
			updateField(&d.detailShowAlb, detailShowAlb, &bits, dirtyBrowser)
			updateField(&d.detailSelected, detailSel, &bits, dirtyBrowser)
			updateField(&d.detailScroll, detailScroll, &bits, dirtyBrowser)
			updateField(&d.detailTitle, detailTitle, &bits, dirtyBrowser)
			updateField(&d.browserCount, bCount, &bits, dirtyBrowser)
			updateField(&d.artEpoch, g.artEpoch, &bits, dirtyBrowser)
			updateField(&d.autoplay, snap.Autoplay, &bits, dirtyBrowser)
			if needHash {
				updateField(&d.browserListHash, visibleBrowserHash(v), &bits, dirtyBrowser)
			}
		}
	}

	if t, ok := g.activeToast(); ok {
		updateField(&d.toastActive, true, &bits, dirtyCompositor)
		updateField(&d.toastMsg, t.message, &bits, dirtyCompositor)
		updateField(&d.toastKind, t.kind, &bits, dirtyCompositor)
		updateField(&d.toastAction, t.actionID, &bits, dirtyCompositor)
	} else {
		updateField(&d.toastActive, false, &bits, dirtyCompositor)
	}
	updateField(&d.ctxMenuOpen, g.ctxMenu.open, &bits, dirtyCompositor)
	updateField(&d.ctxMenuAt, g.ctxMenu.at, &bits, dirtyCompositor)
	updateField(&d.debug, g.debug, &bits, dirtyCompositor)
	if g.debug {
		updateField(&d.debugTick, g.tick/6, &bits, dirtyCompositor)
		updateField(&d.debugCur, g.pointer.Position(), &bits, dirtyCompositor)
	}

	if bits != 0 {
		g.markDirty(bits)
	}
}

func (g *Game) visiblePlaylistHashes() (rowsHash, selHash uint64) {
	rh := fnvOffset64
	sh := fnvOffset64
	for row := 0; row < VisiblePlaylistRows; row++ {
		idx := g.plScroll + row
		if idx >= len(g.snap.Queue) {
			break
		}
		tr := g.snap.Queue[idx]
		rh = hashStr(rh, tr.ID)
		rh = hashStr(rh, tr.Title)
		rh = hashStr(rh, tr.Artist)
		rh = hashUint64(rh, uint64(tr.Duration))
		if g.plSelected[idx] {
			sh = hashInt(sh, idx)
		}
	}
	return rh, sh
}

func visibleBrowserHash(v browserListView) uint64 {
	h := fnvOffset64
	if v.isCollections() {
		h = hashInt(h, len(v.cols))
		for row := 0; row < VisibleResultRows; row++ {
			idx := v.scroll + row
			if idx >= len(v.cols) {
				break
			}
			c := v.cols[idx]
			h = hashStr(h, c.ID)
			h = hashStr(h, string(c.Kind))
			h = hashStr(h, c.Title)
			h = hashStr(h, c.Subtitle)
		}
		return h
	}
	h = hashInt(h, len(v.tracks))
	for row := 0; row < VisibleResultRows; row++ {
		idx := v.scroll + row
		if idx >= len(v.tracks) {
			break
		}
		tr := v.tracks[idx]
		h = hashStr(h, tr.ID)
		h = hashStr(h, tr.Title)
		h = hashStr(h, tr.Artist)
		h = hashUint64(h, uint64(tr.Duration))
	}
	return h
}
