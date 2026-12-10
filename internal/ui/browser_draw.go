package ui

import (
	"fmt"
	"image"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/vector"

	"github.com/rroy-ar/ytm-wmp/internal/catalog"
	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/playback"
)

type browserRenderKey struct {
	showSettings    bool
	showArtModal    bool
	activeTab       browserTab
	searchQuery     string
	searchFocused   bool
	searchCaret     int
	searchPreedit   string
	caretBlinkOn    bool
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
	listHash        uint64
	state           playback.State
	queueIdx        int
	queueLen        int
	trackID         string
	trackTitle      string
	trackArtist     string
	posSec          int
	durSec          int
	autoplay        bool
	artEpoch        uint64
	pressedWidget   string
	skinName        string
	skinPath        string
	scale           float64
	bufferMs        int
	cacheDir        string
	cacheMaxMB      int
	cacheFiles      int
	cacheBytes      int64
	ytStatusOK      bool
	ytStatusVer     string
	ytStatusPath    string
	ffStatusOK      bool
	ffStatusVer     string
	ffStatusPath    string
	toolChecking    bool
	editTarget      settingsEditTarget
	editText        string
	editCaret       int
}

func (g *Game) ensureBrowserCache() {
	if g.browserCacheImg == nil {
		g.browserCacheImg = ebiten.NewImage(WindowWidth, BrowserHeight)
		g.browserCacheValid = false
	}
}

func hashTracksWindow(h uint64, tracks []model.Track, scroll int) uint64 {
	h = hashInt(h, len(tracks))
	for row := 0; row < VisibleResultRows; row++ {
		idx := scroll + row
		if idx >= len(tracks) {
			break
		}
		tr := tracks[idx]
		h = hashStr(h, tr.ID)
		h = hashStr(h, tr.Title)
		h = hashStr(h, tr.Artist)
		h = hashUint64(h, uint64(tr.Duration))
	}
	return h
}

func hashCollectionsWindow(h uint64, items []catalog.Collection, scroll int) uint64 {
	h = hashInt(h, len(items))
	for row := 0; row < VisibleResultRows; row++ {
		idx := scroll + row
		if idx >= len(items) {
			break
		}
		c := items[idx]
		h = hashStr(h, c.ID)
		h = hashStr(h, string(c.Kind))
		h = hashStr(h, c.Title)
		h = hashStr(h, c.Subtitle)
	}
	return h
}

func (g *Game) computeBrowserRenderKey() browserRenderKey {
	pressedWidget := ""
	if g.pointer.Pressed() {
		pressedWidget = g.pointer.Active()
	}
	if g.showSettings {
		caretBlink := g.editTarget != editTargetNone && (g.tick/20)%2 == 0
		return browserRenderKey{
			showSettings:  true,
			caretBlinkOn:  caretBlink,
			pressedWidget: pressedWidget,
			skinName:      g.skinName,
			skinPath:      g.skinPath,
			scale:         g.scale,
			bufferMs:      g.bufferMs,
			cacheDir:      g.cacheDir,
			cacheMaxMB:    g.cacheMaxMB,
			cacheFiles:    g.cacheFiles,
			cacheBytes:    g.cacheBytes,
			ytStatusOK:    g.ytdlpStatus.OK,
			ytStatusVer:   g.ytdlpStatus.Version,
			ytStatusPath:  toolStatusPath(g.ytdlpStatus),
			ffStatusOK:    g.ffmpegStatus.OK,
			ffStatusVer:   g.ffmpegStatus.Version,
			ffStatusPath:  toolStatusPath(g.ffmpegStatus),
			toolChecking:  g.toolChecking(),
			editTarget:    g.editTarget,
			editText:      g.editField.Text(),
			editCaret:     g.editField.Caret(),
		}
	}

	g.syncSearchFieldFromQuery()
	snap := g.snap
	v := g.activeBrowserList()
	lh := fnvOffset64
	if v.isCollections() {
		lh = hashCollectionsWindow(lh, v.cols, v.scroll)
	} else {
		lh = hashTracksWindow(lh, v.tracks, v.scroll)
	}
	var detailShowAlb bool
	var detailSelected, detailScroll int
	var detailTitle string
	if len(g.detailStack) > 0 {
		cur := g.detailStack[len(g.detailStack)-1]
		detailShowAlb = cur.showAlbums
		detailSelected = cur.selected
		detailScroll = cur.scroll
		detailTitle = cur.detail.Collection.Title
	}

	caretBlink := g.searchFocused && !g.showArtModal && (g.tick/20)%2 == 0
	queueDragFrom := -1
	queueDragTarget := -1
	if g.queueDrag.active {
		queueDragFrom = g.queueDrag.pressRow
		queueDragTarget = g.queueDrag.target
	}
	return browserRenderKey{
		showArtModal:    g.showArtModal,
		activeTab:       g.activeTab,
		searchQuery:     g.searchQuery,
		searchFocused:   g.searchFocused,
		searchCaret:     g.searchField.Caret(),
		searchPreedit:   g.searchField.Preedit(),
		caretBlinkOn:    caretBlink,
		searchStatus:    g.searchStatus,
		selectedResult:  g.selectedResult,
		scrollOffset:    g.scrollOffset,
		queueSelected:   g.queueSelected,
		queueScroll:     g.queueScroll,
		queueDragActive: g.queueDrag.active,
		queueDragFrom:   queueDragFrom,
		queueDragTarget: queueDragTarget,
		detailDepth:     len(g.detailStack),
		detailShowAlb:   detailShowAlb,
		detailSelected:  detailSelected,
		detailScroll:    detailScroll,
		detailTitle:     detailTitle,
		listHash:        lh,
		state:           snap.State,
		queueIdx:        snap.Index,
		queueLen:        len(snap.Queue),
		trackID:         snap.Track.ID,
		trackTitle:      snap.Track.Title,
		trackArtist:     snap.Track.Artist,
		posSec:          int(snap.Position.Round(time.Second).Seconds()),
		durSec:          int(snap.Duration.Round(time.Second).Seconds()),
		autoplay:        snap.Autoplay,
		artEpoch:        g.artEpoch,
		pressedWidget:   pressedWidget,
	}
}

func toolStatusPath(st ToolStatus) string {
	if st.Configured != "" {
		return st.Configured
	}
	if st.ResolvedPath != "" {
		return st.ResolvedPath
	}
	return st.Hint
}

func (g *Game) drawBrowser(screen *ebiten.Image) {
	if g.browserCacheImg == nil {
		g.drawBrowserContent(screen, g.browserDeltaY())
		return
	}
	key := g.computeBrowserRenderKey()
	if !g.browserCacheValid || key != g.browserCacheKey {
		g.browserCacheImg.Clear()
		g.drawBrowserContent(g.browserCacheImg, -MainWindowHeight)
		g.browserCacheKey = key
		g.browserCacheValid = true
	}
	var op ebiten.DrawImageOptions
	op.Filter = ebiten.FilterNearest
	op.GeoM.Translate(0, float64(g.plTop()))
	screen.DrawImage(g.browserCacheImg, &op)
}

func (g *Game) drawBrowserContent(screen *ebiten.Image, dy int) {
	topY := MainWindowHeight + dy
	vector.DrawFilledRect(screen, 0, float32(topY), WindowWidth, BrowserHeight, colPanelBg, false)
	vector.DrawFilledRect(screen, 0, float32(topY), WindowWidth, 12, colHeaderBg, false)
	vector.StrokeRect(screen, 0.5, float32(topY)+0.5, WindowWidth-1, BrowserHeight-1, 1, colBorder, false)

	headerLabel := "CATALOG"
	headerStatus := g.searchStatus
	if g.showSettings {
		headerLabel = "SETTINGS"
		headerStatus = "Config & tools"
	}
	ebitenutil.DebugPrintAt(screen, headerLabel, 6, topY)
	ebitenutil.DebugPrintAt(screen, truncateRunes(headerStatus, 20), 58, topY)
	g.drawToggleButtonRect(screen, offsetRect(BrowserSettingsBounds, dy), WidgetBrowserSettings, "SET", g.showSettings)
	g.drawButtonRect(screen, offsetRect(BrowserModePLBounds, dy), WidgetBrowserModePL, "PL")

	if g.showSettings {
		g.drawSettings(screen, dy)
		return
	}

	snap := g.snap

	// Compact Now-Playing strip.
	artRect := offsetRect(NowPlayingArtBounds, dy)
	vector.DrawFilledRect(screen, 4, float32(129+dy), 267, 24, colSurfaceBg, false)
	drawScaledImage(screen, g.artworkListImage(snap.Track), artRect)
	vector.StrokeRect(screen, float32(artRect.Min.X)-0.5, float32(artRect.Min.Y)-0.5, float32(artRect.Dx()+1), float32(artRect.Dy()+1), 1, colBorder, false)

	title := trackDisplayTitle(snap.Track)
	if title == "" {
		title = "No track selected"
	}
	artist := snap.Track.Artist
	if artist == "" {
		artist = snap.State.String()
	}
	infoLine := fmt.Sprintf("%s [%s/%s]", truncateRunes(artist, 22), formatClock(snap.Position), formatClock(snap.Duration))
	ebitenutil.DebugPrintAt(screen, truncateRunes(title, 39), 32, 128+dy)
	ebitenutil.DebugPrintAt(screen, truncateRunes(infoLine, 39), 32, 139+dy)

	// Browser tabs.
	g.drawBrowserTabs(screen, dy)

	// Subheader bar: Detail header, Queue header, or Search input.
	switch {
	case len(g.detailStack) > 0:
		cur := g.detailStack[len(g.detailStack)-1]
		g.drawButtonRect(screen, offsetRect(DetailBackBounds, dy), WidgetDetailBack, "<BACK")
		detailTitle := cur.detail.Collection.Title
		if detailTitle == "" {
			detailTitle = cur.detail.Collection.ID
		}
		maxChars := 34
		if cur.detail.Collection.Kind == catalog.CollectionArtist && len(cur.detail.Albums) > 0 {
			maxChars = 25
			toggleLabel := "ALBUMS"
			if cur.showAlbums {
				toggleLabel = "SONGS"
			}
			g.drawButtonRect(screen, offsetRect(DetailModeBounds, dy), WidgetDetailModeToggle, toggleLabel)
		}
		ebitenutil.DebugPrintAt(screen, truncateRunes(detailTitle, maxChars), 52, 171+dy)
	case g.activeTab == browserTabQueue:
		ebitenutil.DebugPrintAt(screen, fmt.Sprintf("QUEUE (%d tracks)", len(snap.Queue)), 8, 171+dy)
		g.drawButtonRect(screen, offsetRect(QueueMoveUpBounds, dy), WidgetQueueMoveUp, "UP")
		g.drawButtonRect(screen, offsetRect(QueueMoveDownBounds, dy), WidgetQueueMoveDown, "DN")
		g.drawButtonRect(screen, offsetRect(QueueRemoveBounds, dy), WidgetQueueRemove, "REM")
		g.drawButtonRect(screen, offsetRect(QueueClearBounds, dy), WidgetQueueClear, "CLR")
	default:
		g.drawSearchBar(screen, dy)
	}

	// List area.
	listRect := offsetRect(ResultListBounds, dy)
	vector.DrawFilledRect(screen, float32(listRect.Min.X), float32(listRect.Min.Y), float32(listRect.Dx()), float32(listRect.Dy()), colSurfaceBg, false)
	vector.StrokeRect(screen, float32(listRect.Min.X)+0.5, float32(listRect.Min.Y)+0.5, float32(listRect.Dx()-1), float32(listRect.Dy()-1), 1, colBorder, false)

	v := g.activeBrowserList()
	switch v.kind {
	case browserListEmpty:
		if g.activeTab == browserTabSongs {
			ebitenutil.DebugPrintAt(screen, "Press / or click search box", 16, 206+dy)
			ebitenutil.DebugPrintAt(screen, "to search YTM (yt: for YouTube)", 16, 222+dy)
			ebitenutil.DebugPrintAt(screen, "2x left-click: clear queue & play", 16, 246+dy)
			ebitenutil.DebugPrintAt(screen, "Right-click: add to queue", 16, 262+dy)
		} else {
			ebitenutil.DebugPrintAt(screen, "Search above to browse "+string(g.activeTab.catalogTab()), 16, 206+dy)
			ebitenutil.DebugPrintAt(screen, "2x left-click: open item", 16, 230+dy)
			ebitenutil.DebugPrintAt(screen, "Right-click: add to queue", 16, 246+dy)
		}
	case browserListDetailAlbums:
		g.drawCollectionRows(screen, listRect, v.cols, v.scroll, v.selected, "No albums found")
	case browserListDetailTracks:
		g.drawTrackRows(screen, listRect, v.tracks, v.scroll, v.selected, -1, "No tracks in collection")
	case browserListQueue:
		g.drawTrackRows(screen, listRect, v.tracks, v.scroll, v.selected, v.playingIdx, "Queue is empty")
		drawDropIndicator(screen, &g.queueDrag, listRect, ResultRowHeight, VisibleResultRows, g.queueScroll, len(snap.Queue), colFocusBorder, 1)
	case browserListCollections:
		g.drawCollectionRows(screen, listRect, v.cols, v.scroll, v.selected, "No results")
	case browserListTracks:
		g.drawTrackRows(screen, listRect, v.tracks, v.scroll, v.selected, -1, "")
	}

	// Bottom action bar.
	playLabel := "PLAY"
	if v.isCollections() {
		playLabel = "OPEN"
	}
	g.drawButtonRect(screen, offsetRect(BrowserPlayBounds, dy), WidgetBrowserPlay, playLabel)
	qBtnLabel := "QUEUE"
	if v.kind == browserListQueue {
		qBtnLabel = "REM"
	}
	g.drawButtonRect(screen, offsetRect(BrowserQueueBounds, dy), WidgetBrowserQueue, qBtnLabel)
	g.drawButtonRect(screen, offsetRect(BrowserImportAllBounds, dy), WidgetBrowserImportAll, "ALL->Q")
	autoLabel := "AUTO:OF"
	if snap.Autoplay {
		autoLabel = "AUTO:ON"
	}
	g.drawToggleButtonRect(screen, offsetRect(BrowserAutoplayBounds, dy), WidgetBrowserAutoplay, autoLabel, snap.Autoplay)

	queueSummary := fmt.Sprintf("Q:%d/%d", snap.Index+1, len(snap.Queue))
	if len(snap.Queue) == 0 {
		queueSummary = "Q:0/0"
	}
	ebitenutil.DebugPrintAt(screen, queueSummary, 190, 327+dy)

	if g.showArtModal {
		g.drawBrowserArtworkModal(screen, snap, dy)
	}
}

func (g *Game) drawBrowserTabs(screen *ebiten.Image, dy int) {
	tabs := []struct {
		tab    browserTab
		id     string
		bounds image.Rectangle
		label  string
	}{
		{browserTabSongs, WidgetBrowserTabSongs, BrowserTabSongsBounds, "SONGS"},
		{browserTabPlaylists, WidgetBrowserTabPlaylist, BrowserTabPLBounds, "PLAYLST"},
		{browserTabAlbums, WidgetBrowserTabAlbums, BrowserTabAlbumsBounds, "ALBUMS"},
		{browserTabArtists, WidgetBrowserTabArtists, BrowserTabArtistBounds, "ARTISTS"},
		{browserTabQueue, WidgetBrowserTabQueue, BrowserTabQueueBounds, "QUEUE"},
	}
	for _, tb := range tabs {
		r := offsetRect(tb.bounds, dy)
		supported := g.supportsBrowserTab(tb.tab)
		active := g.activeTab == tb.tab && len(g.detailStack) == 0
		if !supported {
			vector.DrawFilledRect(screen, float32(r.Min.X), float32(r.Min.Y), float32(r.Dx()), float32(r.Dy()), colButtonMuted, false)
			vector.StrokeRect(screen, float32(r.Min.X)+0.5, float32(r.Min.Y)+0.5, float32(r.Dx()-1), float32(r.Dy()-1), 1, colBorder, false)
			ebitenutil.DebugPrintAt(screen, tb.label, r.Min.X+4, r.Min.Y-1)
			continue
		}
		g.drawToggleButtonRect(screen, r, tb.id, tb.label, active)
	}
}

func (g *Game) drawSearchBar(screen *ebiten.Image, dy int) {
	g.syncSearchFieldFromQuery()
	g.searchField.Draw(screen, offsetRect(SearchInputBounds, dy), g.searchFocused, "Search or playlist URL (/)", 30, (g.tick/20)%2 == 0)
	g.drawButtonRect(screen, offsetRect(SearchSubmitBounds, dy), WidgetSearchSubmit, "GO")
	g.drawButtonRect(screen, offsetRect(SearchClearBounds, dy), WidgetSearchClear, "CLR")
}

func (g *Game) drawBrowserRows(screen *ebiten.Image, listRect image.Rectangle, count, scroll, selected, playingIdx int, emptyMsg string, rowFn func(idx int) (thumb model.Track, line1, line2 string)) {
	if count == 0 {
		if emptyMsg != "" {
			ebitenutil.DebugPrintAt(screen, emptyMsg, listRect.Min.X+10, listRect.Min.Y+16)
		}
		return
	}
	for row := 0; row < VisibleResultRows; row++ {
		idx := scroll + row
		if idx >= count {
			break
		}
		rowY := listRect.Min.Y + row*ResultRowHeight
		rowBg := colSurfaceBg
		switch {
		case idx == selected:
			rowBg = colRowSelected
		case idx == playingIdx:
			rowBg = colRowPlaying
		case row%2 == 1:
			rowBg = colRowAltBg
		}
		vector.DrawFilledRect(screen, float32(listRect.Min.X+1), float32(rowY), float32(listRect.Dx()-2), ResultRowHeight, rowBg, false)

		thumb, line1, line2 := rowFn(idx)
		thumbRect := image.Rect(9, rowY+2, 27, rowY+20)
		drawScaledImage(screen, g.artworkListImage(thumb), thumbRect)
		ebitenutil.DebugPrintAt(screen, truncateRunes(line1, 38), 31, rowY-1)
		ebitenutil.DebugPrintAt(screen, truncateRunes(line2, 38), 31, rowY+9)
	}
}

func (g *Game) drawTrackRows(screen *ebiten.Image, listRect image.Rectangle, tracks []model.Track, scroll, selected, playingIdx int, emptyMsg string) {
	g.drawBrowserRows(screen, listRect, len(tracks), scroll, selected, playingIdx, emptyMsg, func(idx int) (model.Track, string, string) {
		tr := tracks[idx]
		title := trackDisplayTitle(tr)
		if idx == playingIdx {
			title = "> " + title
		}
		sub := fmt.Sprintf("%s %s", truncateRunes(tr.Artist, 28), formatClock(tr.Duration))
		return tr, title, sub
	})
}

func (g *Game) drawCollectionRows(screen *ebiten.Image, listRect image.Rectangle, items []catalog.Collection, scroll, selected int, emptyMsg string) {
	g.drawBrowserRows(screen, listRect, len(items), scroll, selected, -1, emptyMsg, func(idx int) (model.Track, string, string) {
		col := items[idx]
		badge := "[PL]"
		switch col.Kind {
		case catalog.CollectionAlbum:
			badge = "[AL]"
		case catalog.CollectionArtist:
			badge = "[AR]"
		}
		sub := col.Subtitle
		if sub == "" {
			sub = string(col.Kind)
		}
		return model.Track{ID: col.ID, ThumbnailURL: col.ThumbnailURL}, badge + " " + col.Title, sub
	})
}

func (g *Game) drawBrowserArtworkModal(screen *ebiten.Image, snap playback.Snapshot, dy int) {
	vector.DrawFilledRect(screen, 0, float32(MainWindowHeight+dy), WindowWidth, BrowserHeight, colModalBg, false)
	modalRect := offsetRect(ArtModalBounds, dy)
	drawScaledImage(screen, g.artworkNowPlayingImage(snap.Track), modalRect)
	vector.StrokeRect(screen, float32(modalRect.Min.X)-0.5, float32(modalRect.Min.Y)-0.5, float32(modalRect.Dx()+1), float32(modalRect.Dy()+1), 1, colFocusBorder, false)
	ebitenutil.DebugPrintAt(screen, truncateRunes(trackDisplayTitle(snap.Track), 38), 16, 328+dy)
}
