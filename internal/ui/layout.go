package ui

import (
	"image"

	"github.com/rroy-ar/ytm-wmp/internal/catalog"
	"github.com/rroy-ar/ytm-wmp/internal/skin"
)

// Fixed logical dimensions in 1x skin coordinates.
// Scaling, if any, happens only at the draw boundary.
const (
	MainWindowWidth   = 275
	MainWindowHeight  = 116
	EQWindowHeight    = 116
	BrowserHeight     = 232
	PlaylistHeight    = 232
	ShadeWindowHeight = 14

	WindowWidth  = MainWindowWidth
	WindowHeight = MainWindowHeight + BrowserHeight

	VisibleResultRows   = 6
	ResultRowHeight     = 22
	VisiblePlaylistRows = 13
	PlaylistRowHeight   = 13
)

// Widget IDs used by the game loop.
const (
	WidgetPrevious = "previous"
	WidgetPlay     = "play"
	WidgetPause    = "pause"
	WidgetStop     = "stop"
	WidgetNext     = "next"
	WidgetEject    = "eject"

	WidgetMainClose      = "main.close"
	WidgetMainShade      = "main.shade"
	WidgetMainMinimize   = "main.minimize"
	WidgetMainDoubleSize = "main.double_size"
	WidgetMainTime       = "main.time"
	WidgetMainVis        = "main.vis"
	WidgetMainVolume     = "main.volume"
	WidgetMainBalance    = "main.balance"
	WidgetMainEQ         = "main.eq"
	WidgetMainPL         = "main.pl"
	WidgetMainPosition   = "main.position"
	WidgetMainShuffle    = "main.shuffle"
	WidgetMainRepeat     = "main.repeat"
	WidgetMainSkin       = "main.skin"

	WidgetMainShadePrev  = "main.shade.prev"
	WidgetMainShadePlay  = "main.shade.play"
	WidgetMainShadePause = "main.shade.pause"
	WidgetMainShadeStop  = "main.shade.stop"
	WidgetMainShadeNext  = "main.shade.next"
	WidgetMainShadeEject = "main.shade.eject"
	WidgetMainShadePos   = "main.shade.pos"

	WidgetEQClose    = "eq.close"
	WidgetEQShade    = "eq.shade"
	WidgetEQShadeVol = "eq.shade.vol"
	WidgetEQShadeBal = "eq.shade.bal"
	WidgetEQOn       = "eq.on"
	WidgetEQAuto     = "eq.auto"
	WidgetEQPresets  = "eq.presets"
	WidgetEQPlus12   = "eq.plus12"
	WidgetEQZero     = "eq.zero"
	WidgetEQMinus12  = "eq.minus12"
	WidgetEQPreamp   = "eq.preamp"

	WidgetPlaylistClose     = "playlist.close"
	WidgetPlaylistShade     = "playlist.shade"
	WidgetPlaylistScrollbar = "playlist.scrollbar"
	WidgetPlaylistAdd       = "playlist.add"
	WidgetPlaylistRem       = "playlist.rem"
	WidgetPlaylistSel       = "playlist.sel"
	WidgetPlaylistMisc      = "playlist.misc"
	WidgetPlaylistList      = "playlist.list"
	WidgetPlaylistMiniPrev  = "playlist.mini.prev"
	WidgetPlaylistMiniPlay  = "playlist.mini.play"
	WidgetPlaylistMiniPause = "playlist.mini.pause"
	WidgetPlaylistMiniStop  = "playlist.mini.stop"
	WidgetPlaylistMiniNext  = "playlist.mini.next"
	WidgetPlaylistMiniEject = "playlist.mini.eject"

	WidgetPLMenuItem0 = "playlist.menu.0"
	WidgetPLMenuItem1 = "playlist.menu.1"
	WidgetPLMenuItem2 = "playlist.menu.2"

	WidgetNowPlayingArt      = "browser.nowplaying.art"
	WidgetBrowserSettings    = "browser.settings"
	WidgetBrowserModePL      = "browser.mode_playlist"
	WidgetBrowserTabSongs    = "browser.tab.songs"
	WidgetBrowserTabPlaylist = "browser.tab.playlists"
	WidgetBrowserTabAlbums   = "browser.tab.albums"
	WidgetBrowserTabArtists  = "browser.tab.artists"
	WidgetBrowserTabQueue    = "browser.tab.queue"
	WidgetDetailBack         = "browser.detail.back"
	WidgetDetailModeToggle   = "browser.detail.mode"
	WidgetQueueMoveUp        = "browser.queue.up"
	WidgetQueueMoveDown      = "browser.queue.down"
	WidgetQueueRemove        = "browser.queue.rem"
	WidgetQueueClear         = "browser.queue.clr"
	WidgetSearchInput        = "browser.search.input"
	WidgetSearchSubmit       = "browser.search.submit"
	WidgetSearchClear        = "browser.search.clear"
	WidgetResultRow0         = "browser.result.0"
	WidgetResultRow1         = "browser.result.1"
	WidgetResultRow2         = "browser.result.2"
	WidgetResultRow3         = "browser.result.3"
	WidgetResultRow4         = "browser.result.4"
	WidgetResultRow5         = "browser.result.5"
	WidgetBrowserPlay        = "browser.play"
	WidgetBrowserQueue       = "browser.queue"
	WidgetBrowserImportAll   = "browser.import_all"
	WidgetBrowserAutoplay    = "browser.autoplay"

	WidgetToastBody    = "toast.body"
	WidgetToastDismiss = "toast.dismiss"
	WidgetCtxMenuSkin  = "ctxmenu.skin"
	WidgetCtxMenuExit  = "ctxmenu.exit"
	WidgetToastAction  = "toast.action"

	WidgetSettingsSkinPick     = "settings.skin.pick"
	WidgetSettingsSkinDev      = "settings.skin.dev"
	WidgetSettingsScale        = "settings.scale"
	WidgetSettingsBuffer       = "settings.buffer"
	WidgetSettingsFadeDown     = "settings.crossfade.down"
	WidgetSettingsFadeUp       = "settings.crossfade.up"
	WidgetSettingsDiscord      = "settings.discord"
	WidgetSettingsCacheEdit    = "settings.cache.edit"
	WidgetSettingsCacheMax     = "settings.cache.max"
	WidgetSettingsCachePrune   = "settings.cache.prune"
	WidgetSettingsCacheClear   = "settings.cache.clear"
	WidgetSettingsYTDLPEdit    = "settings.ytdlp.edit"
	WidgetSettingsYTDLPClr     = "settings.ytdlp.clr"
	WidgetSettingsFFmpegEdit   = "settings.ffmpeg.edit"
	WidgetSettingsFFmpegClr    = "settings.ffmpeg.clr"
	WidgetSettingsRecheck      = "settings.recheck"
	WidgetSettingsClose        = "settings.close"
	WidgetSettingsInlineInput  = "settings.inline.input"
	WidgetSettingsInlineApply  = "settings.inline.apply"
	WidgetSettingsInlinePaste  = "settings.inline.paste"
	WidgetSettingsInlineCancel = "settings.inline.cancel"
)

var eqBandWidgetIDs = [10]string{
	"eq.band.0", "eq.band.1", "eq.band.2", "eq.band.3", "eq.band.4",
	"eq.band.5", "eq.band.6", "eq.band.7", "eq.band.8", "eq.band.9",
}

var playlistRowWidgetIDs = [VisiblePlaylistRows]string{
	"playlist.row.0", "playlist.row.1", "playlist.row.2", "playlist.row.3",
	"playlist.row.4", "playlist.row.5", "playlist.row.6", "playlist.row.7",
	"playlist.row.8", "playlist.row.9", "playlist.row.10", "playlist.row.11",
	"playlist.row.12",
}

// Named bounds in 1x logical coordinates shared between hit testing, input
// focus checks, and rendering.
var (
	EjectButtonBounds    = image.Rect(136, 89, 158, 105)
	MainMinimizeBounds   = image.Rect(244, 3, 253, 12)
	MainShadeBounds      = image.Rect(254, 3, 263, 12)
	MainCloseBounds      = image.Rect(264, 3, 273, 12)
	MainDoubleSizeBounds = image.Rect(10, 47, 18, 55)
	MainShadePrevBounds  = image.Rect(168, 2, 177, 12)
	MainShadePlayBounds  = image.Rect(177, 2, 186, 12)
	MainShadePauseBounds = image.Rect(186, 2, 195, 12)
	MainShadeStopBounds  = image.Rect(195, 2, 204, 12)
	MainShadeNextBounds  = image.Rect(204, 2, 214, 12)
	MainShadeEjectBounds = image.Rect(214, 2, 224, 12)
	MainShadePosBounds   = image.Rect(226, 4, 243, 11)
	MainShadeTimeBounds  = image.Rect(124, 2, 163, 12)
	MainTimeBounds       = image.Rect(39, 26, 98, 39)
	MainVisBounds        = image.Rect(24, 43, 100, 59)
	MainMarqueeBounds    = image.Rect(111, 24, 265, 36)
	MainVolumeBounds     = image.Rect(107, 57, 175, 70)
	MainBalanceBounds    = image.Rect(177, 57, 215, 70)
	MainEQToggleBounds   = image.Rect(219, 58, 242, 70)
	MainPLToggleBounds   = image.Rect(242, 58, 265, 70)
	MainPositionBounds   = image.Rect(16, 72, 264, 82)
	MainShuffleBounds    = image.Rect(164, 89, 210, 104)
	MainRepeatBounds     = image.Rect(210, 89, 238, 104)
	MainSkinBounds       = image.Rect(252, 90, 266, 104)

	// Browser & Settings panel bounds use panel-local Y coordinates (0..232),
	// translated by g.plTop() for screen hit-testing or 0 for cached rendering.
	NowPlayingArtBounds    = image.Rect(6, 14, 28, 36)
	BrowserSettingsBounds  = image.Rect(194, 1, 226, 12)
	BrowserModePLBounds    = image.Rect(228, 1, 272, 12)
	BrowserTabSongsBounds  = image.Rect(6, 39, 56, 53)
	BrowserTabPLBounds     = image.Rect(58, 39, 112, 53)
	BrowserTabAlbumsBounds = image.Rect(114, 39, 166, 53)
	BrowserTabArtistBounds = image.Rect(168, 39, 222, 53)
	BrowserTabQueueBounds  = image.Rect(224, 39, 269, 53)
	SearchInputBounds      = image.Rect(6, 55, 198, 71)
	SearchSubmitBounds     = image.Rect(200, 55, 234, 71)
	SearchClearBounds      = image.Rect(236, 55, 269, 71)
	DetailBackBounds       = image.Rect(6, 55, 48, 71)
	DetailModeBounds       = image.Rect(216, 55, 269, 71)
	QueueMoveUpBounds      = image.Rect(160, 55, 182, 71)
	QueueMoveDownBounds    = image.Rect(184, 55, 206, 71)
	QueueRemoveBounds      = image.Rect(208, 55, 237, 71)
	QueueClearBounds       = image.Rect(239, 55, 269, 71)
	ResultListBounds       = image.Rect(6, 73, 269, 205)
	BrowserPlayBounds      = image.Rect(6, 210, 40, 228)
	BrowserQueueBounds     = image.Rect(43, 210, 83, 228)
	BrowserImportAllBounds = image.Rect(86, 210, 132, 228)
	BrowserAutoplayBounds  = image.Rect(135, 210, 185, 228)
	ArtModalBounds         = image.Rect(38, 8, 238, 208)

	SettingsSkinPickBounds      = image.Rect(190, 16, 230, 31)
	SettingsSkinDevBounds       = image.Rect(233, 16, 269, 31)
	SettingsScaleBounds         = image.Rect(6, 48, 126, 65)
	SettingsBufferBounds        = image.Rect(132, 48, 269, 65)
	SettingsCrossfadeDownBounds = image.Rect(6, 67, 22, 84)
	SettingsCrossfadeUpBounds   = image.Rect(118, 67, 134, 84)
	SettingsDiscordBounds       = image.Rect(140, 67, 269, 84)
	SettingsCacheEditBounds     = image.Rect(228, 88, 269, 103)
	SettingsCacheMaxBounds      = image.Rect(6, 118, 120, 135)
	SettingsCachePruneBounds    = image.Rect(124, 118, 194, 135)
	SettingsCacheClearBounds    = image.Rect(198, 118, 269, 135)
	SettingsYTDLPEditBounds     = image.Rect(192, 140, 232, 155)
	SettingsYTDLPClrBounds      = image.Rect(235, 140, 269, 155)
	SettingsFFmpegEditBounds    = image.Rect(192, 177, 232, 192)
	SettingsFFmpegClrBounds     = image.Rect(235, 177, 269, 192)
	SettingsRecheckBounds       = image.Rect(6, 212, 118, 229)
	SettingsCloseBounds         = image.Rect(210, 212, 269, 229)
	SettingsInlineInputBounds   = image.Rect(6, 194, 164, 211)
	SettingsInlineApplyBounds   = image.Rect(166, 194, 202, 211)
	SettingsInlinePasteBounds   = image.Rect(204, 194, 240, 211)
	SettingsInlineCancelBounds  = image.Rect(242, 194, 269, 211)
)

// placement is a sprite name and its destination in logical coordinates.
type placement struct {
	Sprite string
	At     image.Point
}

// mainPlacements is drawn back-to-front.
var mainPlacements = []placement{
	{Sprite: skin.MainBackground, At: image.Pt(0, 0)},
	{Sprite: skin.TitlebarActive, At: image.Pt(0, 0)},
	{Sprite: skin.PreviousButton, At: image.Pt(16, 88)},
	{Sprite: skin.PlayButton, At: image.Pt(39, 88)},
	{Sprite: skin.PauseButton, At: image.Pt(62, 88)},
	{Sprite: skin.StopButton, At: image.Pt(85, 88)},
	{Sprite: skin.NextButton, At: image.Pt(108, 88)},
	{Sprite: skin.EjectButton, At: EjectButtonBounds.Min},
}

// mainWidgets follows the classic main-window transport coordinates.
var mainWidgets = []Widget{
	{ID: WidgetPrevious, Bounds: image.Rect(16, 88, 39, 106)},
	{ID: WidgetPlay, Bounds: image.Rect(39, 88, 62, 106)},
	{ID: WidgetPause, Bounds: image.Rect(62, 88, 85, 106)},
	{ID: WidgetStop, Bounds: image.Rect(85, 88, 108, 106)},
	{ID: WidgetNext, Bounds: image.Rect(108, 88, 131, 106)},
	{ID: WidgetEject, Bounds: EjectButtonBounds},
}

var mainControlWidgets = []Widget{
	{ID: WidgetMainMinimize, Bounds: MainMinimizeBounds},
	{ID: WidgetMainShade, Bounds: MainShadeBounds},
	{ID: WidgetMainClose, Bounds: MainCloseBounds},
	{ID: WidgetMainDoubleSize, Bounds: MainDoubleSizeBounds},
	{ID: WidgetMainTime, Bounds: MainTimeBounds},
	{ID: WidgetMainVis, Bounds: MainVisBounds},
	{ID: WidgetMainVolume, Bounds: MainVolumeBounds},
	{ID: WidgetMainBalance, Bounds: MainBalanceBounds},
	{ID: WidgetMainEQ, Bounds: MainEQToggleBounds},
	{ID: WidgetMainPL, Bounds: MainPLToggleBounds},
	{ID: WidgetMainPosition, Bounds: MainPositionBounds},
	{ID: WidgetMainShuffle, Bounds: MainShuffleBounds},
	{ID: WidgetMainRepeat, Bounds: MainRepeatBounds},
	{ID: WidgetMainSkin, Bounds: MainSkinBounds},
}

var mainShadeWidgets = []Widget{
	{ID: WidgetMainTime, Bounds: MainShadeTimeBounds},
	{ID: WidgetMainShadePrev, Bounds: MainShadePrevBounds},
	{ID: WidgetMainShadePlay, Bounds: MainShadePlayBounds},
	{ID: WidgetMainShadePause, Bounds: MainShadePauseBounds},
	{ID: WidgetMainShadeStop, Bounds: MainShadeStopBounds},
	{ID: WidgetMainShadeNext, Bounds: MainShadeNextBounds},
	{ID: WidgetMainShadeEject, Bounds: MainShadeEjectBounds},
	{ID: WidgetMainShadePos, Bounds: MainShadePosBounds},
	{ID: WidgetMainMinimize, Bounds: MainMinimizeBounds},
	{ID: WidgetMainShade, Bounds: MainShadeBounds},
	{ID: WidgetMainClose, Bounds: MainCloseBounds},
}

var resultRowWidgets = []string{
	WidgetResultRow0,
	WidgetResultRow1,
	WidgetResultRow2,
	WidgetResultRow3,
	WidgetResultRow4,
	WidgetResultRow5,
}

func resultRowBounds(row int) image.Rectangle {
	y := ResultListBounds.Min.Y + row*ResultRowHeight
	return image.Rect(ResultListBounds.Min.X, y, ResultListBounds.Max.X, y+ResultRowHeight)
}

func offsetRect(r image.Rectangle, dy int) image.Rectangle {
	if dy == 0 {
		return r
	}
	return r.Add(image.Pt(0, dy))
}

func (g *Game) appendBrowserWidgets(dst []Widget, topY int) []Widget {
	dst = append(dst,
		Widget{ID: WidgetBrowserSettings, Bounds: offsetRect(BrowserSettingsBounds, topY)},
		Widget{ID: WidgetBrowserModePL, Bounds: offsetRect(BrowserModePLBounds, topY)},
	)
	if g.inSettings() {
		return appendSettingsWidgets(dst, topY, g.editTarget != editTargetNone)
	}

	dst = append(dst,
		Widget{ID: WidgetNowPlayingArt, Bounds: offsetRect(NowPlayingArtBounds, topY)},
		Widget{ID: WidgetBrowserTabSongs, Bounds: offsetRect(BrowserTabSongsBounds, topY)},
		Widget{ID: WidgetBrowserTabPlaylist, Bounds: offsetRect(BrowserTabPLBounds, topY)},
		Widget{ID: WidgetBrowserTabAlbums, Bounds: offsetRect(BrowserTabAlbumsBounds, topY)},
		Widget{ID: WidgetBrowserTabArtists, Bounds: offsetRect(BrowserTabArtistBounds, topY)},
		Widget{ID: WidgetBrowserTabQueue, Bounds: offsetRect(BrowserTabQueueBounds, topY)},
	)

	switch {
	case len(g.detailStack) > 0:
		dst = append(dst, Widget{ID: WidgetDetailBack, Bounds: offsetRect(DetailBackBounds, topY)})
		cur := g.detailStack[len(g.detailStack)-1]
		if cur.detail.Collection.Kind == catalog.CollectionArtist && len(cur.detail.Albums) > 0 {
			dst = append(dst, Widget{ID: WidgetDetailModeToggle, Bounds: offsetRect(DetailModeBounds, topY)})
		}
	case g.activeTab == browserTabQueue:
		dst = append(dst,
			Widget{ID: WidgetQueueMoveUp, Bounds: offsetRect(QueueMoveUpBounds, topY)},
			Widget{ID: WidgetQueueMoveDown, Bounds: offsetRect(QueueMoveDownBounds, topY)},
			Widget{ID: WidgetQueueRemove, Bounds: offsetRect(QueueRemoveBounds, topY)},
			Widget{ID: WidgetQueueClear, Bounds: offsetRect(QueueClearBounds, topY)},
		)
	default:
		dst = append(dst,
			Widget{ID: WidgetSearchInput, Bounds: offsetRect(SearchInputBounds, topY)},
			Widget{ID: WidgetSearchSubmit, Bounds: offsetRect(SearchSubmitBounds, topY)},
			Widget{ID: WidgetSearchClear, Bounds: offsetRect(SearchClearBounds, topY)},
		)
	}

	for i, rw := range resultRowWidgets {
		dst = append(dst, Widget{ID: rw, Bounds: offsetRect(resultRowBounds(i), topY)})
	}
	dst = append(dst,
		Widget{ID: WidgetBrowserPlay, Bounds: offsetRect(BrowserPlayBounds, topY)},
		Widget{ID: WidgetBrowserQueue, Bounds: offsetRect(BrowserQueueBounds, topY)},
		Widget{ID: WidgetBrowserImportAll, Bounds: offsetRect(BrowserImportAllBounds, topY)},
		Widget{ID: WidgetBrowserAutoplay, Bounds: offsetRect(BrowserAutoplayBounds, topY)},
	)
	return dst
}

func (g *Game) browserWidgetsAt(plTop int) []Widget {
	return g.appendBrowserWidgets(make([]Widget, 0, 24), plTop)
}
