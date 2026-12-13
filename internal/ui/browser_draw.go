package ui

import (
	"fmt"
	"image"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/vector"

	"github.com/rroy-ar/ytm-wmp/internal/catalog"
	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/playback"
)

func (g *Game) ensureBrowserCache() {
	g.browserCache.ensure(WindowWidth, BrowserHeight)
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
	if g.browserCache.img == nil {
		g.drawBrowserContent(screen, g.plTop())
		return
	}
	if g.browserCache.dirty {
		g.browserCache.img.Clear()
		g.drawBrowserContent(g.browserCache.img, 0)
		g.browserCache.dirty = false
		g.browserCache.redraws++
	}
	var op ebiten.DrawImageOptions
	op.Filter = ebiten.FilterNearest
	op.GeoM.Translate(0, float64(g.plTop()))
	screen.DrawImage(g.browserCache.img, &op)
}

func (g *Game) drawBrowserContent(screen *ebiten.Image, topY int) {
	vector.DrawFilledRect(screen, 0, float32(topY), WindowWidth, BrowserHeight, colPanelBg, false)
	vector.DrawFilledRect(screen, 0, float32(topY), WindowWidth, 12, colHeaderBg, false)
	vector.StrokeRect(screen, 0.5, float32(topY)+0.5, WindowWidth-1, BrowserHeight-1, 1, colBorder, false)

	headerLabel := "CATALOG"
	headerStatus := g.searchStatus
	if g.inSettings() {
		headerLabel = "SETTINGS"
		headerStatus = "Config & tools"
	}
	ebitenutil.DebugPrintAt(screen, headerLabel, 6, topY)
	ebitenutil.DebugPrintAt(screen, truncateRunes(headerStatus, 20), 58, topY)
	g.drawToggleButtonRect(screen, offsetRect(BrowserSettingsBounds, topY), WidgetBrowserSettings, "SET", g.inSettings())
	g.drawButtonRect(screen, offsetRect(BrowserModePLBounds, topY), WidgetBrowserModePL, "PL")

	if g.inSettings() {
		g.drawSettings(screen, topY)
		return
	}

	snap := g.snap

	// Compact Now-Playing strip.
	artRect := offsetRect(NowPlayingArtBounds, topY)
	vector.DrawFilledRect(screen, 4, float32(13+topY), 267, 24, colSurfaceBg, false)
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
	ebitenutil.DebugPrintAt(screen, truncateRunes(title, 39), 32, 12+topY)
	ebitenutil.DebugPrintAt(screen, truncateRunes(infoLine, 39), 32, 23+topY)

	// Browser tabs.
	g.drawBrowserTabs(screen, topY)

	// Subheader bar: Detail header, Queue header, or Search input.
	switch {
	case len(g.detailStack) > 0:
		cur := g.detailStack[len(g.detailStack)-1]
		g.drawButtonRect(screen, offsetRect(DetailBackBounds, topY), WidgetDetailBack, "<BACK")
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
			g.drawButtonRect(screen, offsetRect(DetailModeBounds, topY), WidgetDetailModeToggle, toggleLabel)
		}
		ebitenutil.DebugPrintAt(screen, truncateRunes(detailTitle, maxChars), 52, 55+topY)
	case g.activeTab == browserTabQueue:
		ebitenutil.DebugPrintAt(screen, fmt.Sprintf("QUEUE (%d tracks)", len(snap.Queue)), 8, 55+topY)
		g.drawButtonRect(screen, offsetRect(QueueMoveUpBounds, topY), WidgetQueueMoveUp, "UP")
		g.drawButtonRect(screen, offsetRect(QueueMoveDownBounds, topY), WidgetQueueMoveDown, "DN")
		g.drawButtonRect(screen, offsetRect(QueueRemoveBounds, topY), WidgetQueueRemove, "REM")
		g.drawButtonRect(screen, offsetRect(QueueClearBounds, topY), WidgetQueueClear, "CLR")
	default:
		g.drawSearchBar(screen, topY)
	}

	// List area.
	listRect := offsetRect(ResultListBounds, topY)
	vector.DrawFilledRect(screen, float32(listRect.Min.X), float32(listRect.Min.Y), float32(listRect.Dx()), float32(listRect.Dy()), colSurfaceBg, false)
	vector.StrokeRect(screen, float32(listRect.Min.X)+0.5, float32(listRect.Min.Y)+0.5, float32(listRect.Dx()-1), float32(listRect.Dy()-1), 1, colBorder, false)

	v := g.activeBrowserList()
	switch v.kind {
	case browserListEmpty:
		if g.activeTab == browserTabSongs {
			ebitenutil.DebugPrintAt(screen, "Press / or click search box", 16, 90+topY)
			ebitenutil.DebugPrintAt(screen, "to search YTM (yt: for YouTube)", 16, 106+topY)
			ebitenutil.DebugPrintAt(screen, "2x left-click: clear queue & play", 16, 130+topY)
			ebitenutil.DebugPrintAt(screen, "Right-click: add to queue", 16, 146+topY)
		} else {
			ebitenutil.DebugPrintAt(screen, "Search above to browse "+string(g.activeTab.catalogTab()), 16, 90+topY)
			ebitenutil.DebugPrintAt(screen, "2x left-click: open item", 16, 114+topY)
			ebitenutil.DebugPrintAt(screen, "Right-click: add to queue", 16, 130+topY)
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
	g.drawButtonRect(screen, offsetRect(BrowserPlayBounds, topY), WidgetBrowserPlay, playLabel)
	qBtnLabel := "QUEUE"
	if v.kind == browserListQueue {
		qBtnLabel = "REM"
	}
	g.drawButtonRect(screen, offsetRect(BrowserQueueBounds, topY), WidgetBrowserQueue, qBtnLabel)
	g.drawButtonRect(screen, offsetRect(BrowserImportAllBounds, topY), WidgetBrowserImportAll, "ALL->Q")
	autoLabel := "AUTO:OF"
	if snap.Autoplay {
		autoLabel = "AUTO:ON"
	}
	g.drawToggleButtonRect(screen, offsetRect(BrowserAutoplayBounds, topY), WidgetBrowserAutoplay, autoLabel, snap.Autoplay)

	queueSummary := fmt.Sprintf("Q:%d/%d", snap.Index+1, len(snap.Queue))
	if len(snap.Queue) == 0 {
		queueSummary = "Q:0/0"
	}
	ebitenutil.DebugPrintAt(screen, queueSummary, 190, 211+topY)

	if g.artModalOpen() {
		g.drawBrowserArtworkModal(screen, snap, topY)
	}
}

func (g *Game) drawBrowserTabs(screen *ebiten.Image, topY int) {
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
		r := offsetRect(tb.bounds, topY)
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

func (g *Game) drawSearchBar(screen *ebiten.Image, topY int) {
	g.searchField.Draw(screen, offsetRect(SearchInputBounds, topY), g.searchFocused, "Search or playlist URL (/)", 30, (g.tick/20)%2 == 0)
	g.drawButtonRect(screen, offsetRect(SearchSubmitBounds, topY), WidgetSearchSubmit, "GO")
	g.drawButtonRect(screen, offsetRect(SearchClearBounds, topY), WidgetSearchClear, "CLR")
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

func (g *Game) drawBrowserArtworkModal(screen *ebiten.Image, snap playback.Snapshot, topY int) {
	vector.DrawFilledRect(screen, 0, float32(topY), WindowWidth, BrowserHeight, colModalBg, false)
	modalRect := offsetRect(ArtModalBounds, topY)
	drawScaledImage(screen, g.artworkNowPlayingImage(snap.Track), modalRect)
	vector.StrokeRect(screen, float32(modalRect.Min.X)-0.5, float32(modalRect.Min.Y)-0.5, float32(modalRect.Dx()+1), float32(modalRect.Dy()+1), 1, colFocusBorder, false)
	ebitenutil.DebugPrintAt(screen, truncateRunes(trackDisplayTitle(snap.Track), 38), 16, 212+topY)
}
