package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"time"

	"github.com/hajimehoshi/ebiten/v2"

	"github.com/rroy-ar/ytm-wmp/internal/catalog"
	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/playback"
)

const (
	maxArtTextureCache  = 64
	maxBrowserWorkers   = 4
	enrichRetryCooldown = 30 * time.Second
)

type browserTab int

const (
	browserTabSongs browserTab = iota
	browserTabPlaylists
	browserTabAlbums
	browserTabArtists
	browserTabQueue
)

func (t browserTab) catalogTab() catalog.SearchTab {
	switch t {
	case browserTabPlaylists:
		return catalog.TabPlaylists
	case browserTabAlbums:
		return catalog.TabAlbums
	case browserTabArtists:
		return catalog.TabArtists
	default:
		return catalog.TabSongs
	}
}

type detailFrame struct {
	detail     catalog.CollectionDetail
	showAlbums bool
	selected   int
	scroll     int
}

type collectionQueueResult struct {
	col    catalog.Collection
	tracks []model.Track
	err    error
}

type browserPanel struct {
	searcher          *catalog.Searcher
	clipboard         ClipboardFunc
	searchDebounce    time.Duration
	hasSearchDebounce bool

	searchField     textField
	searchQuery     string
	searchFocused   bool
	searchStatus    string
	activeTab       browserTab
	lastSearchedTab browserTab

	results        []model.Track
	collections    []catalog.Collection
	selectedResult int
	scrollOffset   int

	detailStack []detailFrame

	queueSelected int
	queueScroll   int
	queueDrag     listDragState

	artPlaceholder     *ebiten.Image
	artResults         chan artFetchResult
	enrichResults      chan enrichFetchResult
	queueColResults    chan collectionQueueResult
	artTex             map[string]artTextures
	artPendingNP       map[string]image.Image
	artOrder           []string
	artPending         map[string]bool
	artFailed          map[string]string
	knownThumbURL      map[string]string
	enriched           map[string]bool
	enrichPending      map[string]bool
	enrichFailed       map[string]time.Time
	sem                chan struct{}
	artEpoch           uint64
	lastArtTrackID     string
	lastArtThumbURL    string
	enrichDirty        bool
	lastEnrichScan     time.Time
	lastEnrichQueueLen int
	lastEnrichHeadID   string
}

func (g *Game) initBrowser() {
	g.searchStatus = "Type query or paste URL"
	if g.clipboard == nil {
		g.clipboard = readSystemClipboard
	}
	g.searchField.SetText(g.searchQuery)
	g.artResults = make(chan artFetchResult, 32)
	g.enrichResults = make(chan enrichFetchResult, 32)
	g.queueColResults = make(chan collectionQueueResult, 8)
	g.sem = make(chan struct{}, maxBrowserWorkers)
	g.artTex = make(map[string]artTextures)
	g.artPendingNP = make(map[string]image.Image)
	g.artPending = make(map[string]bool)
	g.artFailed = make(map[string]string)
	g.knownThumbURL = make(map[string]string)
	g.enriched = make(map[string]bool)
	g.enrichPending = make(map[string]bool)
	g.enrichFailed = make(map[string]time.Time)
	g.enrichDirty = true
	g.lastEnrichQueueLen = -1
	g.queueDrag = newListDragState()

	if g.cat != nil {
		debounce := catalog.DefaultDebounce
		if g.hasSearchDebounce {
			debounce = g.searchDebounce
		}
		searchOpts := []catalog.SearcherOption{catalog.WithDebounce(debounce)}
		if g.ytCat != nil {
			searchOpts = append(searchOpts, catalog.WithYouTubeCatalog(g.ytCat))
		}
		g.searcher = catalog.NewSearcher(g.cat, searchOpts...)
		if strings.TrimSpace(g.searchQuery) != "" {
			g.searchStatus = "Searching..."
			g.lastSearchedTab = g.activeTab
			g.searcher.SubmitForTab(g.searchQuery, g.activeTab.catalogTab())
		}
	}
}

func (g *Game) supportsBrowserTab(tab browserTab) bool {
	if tab == browserTabSongs || tab == browserTabQueue {
		return true
	}
	return catalog.SupportsTab(g.cat, tab.catalogTab())
}

func (g *Game) syncSearchFieldFromQuery() {
	if g.searchField.Text() != g.searchQuery {
		g.searchField.SetText(g.searchQuery)
	}
}

func (g *Game) updateTextIME() {
	if !g.imeEnabled {
		g.searchField.UpdateIMEFor(false, false, image.Rectangle{})
		g.editField.UpdateIMEFor(false, false, image.Rectangle{})
		return
	}
	plTop := g.plTop()
	editingSettings := g.showPL() && g.inSettings() && g.editTarget != editTargetNone
	if editingSettings {
		g.searchField.UpdateIMEFor(true, false, image.Rectangle{})
		_, ended := g.editField.UpdateIMEFor(true, true, offsetRect(SettingsInlineInputBounds, plTop))
		if ended {
			g.editTarget = editTargetNone
		}
		return
	}
	g.editField.UpdateIMEFor(true, false, image.Rectangle{})
	g.syncSearchFieldFromQuery()
	active := g.searchFocused && g.showPL() && g.bottom == bottomBrowser && len(g.detailStack) == 0 && g.activeTab != browserTabQueue
	changed, ended := g.searchField.UpdateIMEFor(true, active, offsetRect(SearchInputBounds, plTop))
	if changed {
		g.searchQuery = g.searchField.Text()
		g.onSearchTextChanged()
	}
	if ended {
		g.blurSearch()
	}
}

func (g *Game) updateBrowser() {
	g.ensureArtPlaceholder()

	g.drainSearchResults()
	g.drainQueueCollectionResults()
	g.drainEnrichments()

	if g.snap.Track.ID != "" {
		if g.snap.Track.ID != g.lastArtTrackID || g.snap.Track.ThumbnailURL != g.lastArtThumbURL {
			g.lastArtTrackID = g.snap.Track.ID
			g.lastArtThumbURL = g.snap.Track.ThumbnailURL
			g.maybeEnrichTrack(g.snap.Track)
			g.requestArtwork(g.snap.Track)
		}
		if g.artModalOpen() {
			g.ensureNowPlayingTexture(g.snap.Track)
		}
	} else {
		g.lastArtTrackID = ""
		g.lastArtThumbURL = ""
	}
	qLen := len(g.snap.Queue)
	qHead := ""
	if qLen > 0 {
		qHead = g.snap.Queue[0].ID
	}
	if qLen != g.lastEnrichQueueLen || qHead != g.lastEnrichHeadID {
		g.lastEnrichQueueLen = qLen
		g.lastEnrichHeadID = qHead
		g.enrichDirty = true
	}
	if g.enrichDirty || (len(g.enrichFailed) > 0 && g.currentTime().Sub(g.lastEnrichScan) >= enrichRetryCooldown) {
		g.enrichQueue()
	}

	g.drainArtwork()

	if g.showPL() && !g.plShaded() && g.bottom == bottomBrowser {
		_, wheelY := ebiten.Wheel()
		if wheelY != 0 {
			cx, cy := ebiten.CursorPosition()
			if image.Pt(cx, cy).In(offsetRect(ResultListBounds, g.plTop())) {
				if wheelY > 0 {
					g.scrollResults(-1)
				} else {
					g.scrollResults(1)
				}
			}
		}
	}
}

func (g *Game) drainSearchResults() {
	if g.searcher == nil {
		return
	}
	ch := g.searcher.Results()
	for {
		select {
		case res := <-ch:
			if res.Err != nil {
				g.searchStatus = fmt.Sprintf("Err: %v", res.Err)
				continue
			}
			if res.Detail != nil {
				g.detailStack = append(g.detailStack, detailFrame{detail: *res.Detail})
				col := res.Detail.Collection
				if col.Kind == catalog.CollectionArtist {
					g.searchStatus = fmt.Sprintf("%s (%d trk, %d alb)", truncateRunes(col.Title, 14), len(res.Detail.Tracks), len(res.Detail.Albums))
				} else {
					g.searchStatus = fmt.Sprintf("%s: %d tracks", truncateRunes(col.Title, 14), len(res.Detail.Tracks))
				}
				g.requestVisibleArtwork()
				continue
			}
			if res.Query == "" {
				g.results = nil
				g.collections = nil
				g.selectedResult = 0
				g.scrollOffset = 0
				g.searchStatus = "Type query or paste URL"
				continue
			}
			g.detailStack = nil
			if res.IsPlaylist || res.Tab == "" || res.Tab == catalog.TabSongs {
				g.results = append([]model.Track(nil), res.Tracks...)
				g.collections = nil
				g.selectedResult = 0
				g.scrollOffset = 0
				switch {
				case res.IsPlaylist:
					g.searchStatus = fmt.Sprintf("Playlist: %d tracks", len(res.Tracks))
				case res.IsYouTube:
					g.searchStatus = fmt.Sprintf("YT: %d results", len(res.Tracks))
				default:
					g.searchStatus = fmt.Sprintf("%d results", len(res.Tracks))
				}
			} else {
				g.collections = append([]catalog.Collection(nil), res.Collections...)
				g.results = nil
				g.selectedResult = 0
				g.scrollOffset = 0
				g.searchStatus = fmt.Sprintf("%d %s", len(res.Collections), res.Tab)
			}
			g.requestVisibleArtwork()
		default:
			return
		}
	}
}

func (g *Game) focusSearch() {
	g.panels[panelPlaylist] = panelSlot{visible: true, shaded: false}
	g.bottom = bottomBrowser
	g.modal = modalNone
	g.plMenu = plMenuNone
	g.focusedPanel = panelPlaylist
	if g.activeTab == browserTabQueue {
		g.activeTab = browserTabSongs
	}
	g.detailStack = nil
	g.searchFocused = true
	g.syncSearchFieldFromQuery()
	g.syncWindowSize()
}

func (g *Game) blurSearch() {
	g.searchField.ConfirmIME()
	g.searchFocused = false
}

func (g *Game) typeSearchText(s string) {
	if s == "" {
		return
	}
	g.syncSearchFieldFromQuery()
	if g.searchField.Insert(s) {
		g.searchQuery = g.searchField.Text()
		g.onSearchTextChanged()
	}
}

func (g *Game) backspaceSearch() {
	g.syncSearchFieldFromQuery()
	if g.searchField.Backspace() {
		g.searchQuery = g.searchField.Text()
		g.onSearchTextChanged()
	}
}

func (g *Game) deleteSearch() {
	g.syncSearchFieldFromQuery()
	if g.searchField.Delete() {
		g.searchQuery = g.searchField.Text()
		g.onSearchTextChanged()
	}
}

func (g *Game) clearSearch() {
	g.searchField.Clear()
	g.searchQuery = ""
	g.searchFocused = true
	g.onSearchTextChanged()
}

func (g *Game) pasteSearch() {
	g.focusSearch()
	if g.clipboard == nil {
		return
	}
	raw, err := g.clipboard(g.ctx)
	if err != nil {
		if errors.Is(err, errNoClipboardTool) {
			g.searchStatus = "Paste err: install xclip/wl-paste"
		} else {
			g.searchStatus = truncateRunes("Err: "+err.Error(), 28)
		}
		return
	}
	clean := sanitizePasteText(raw)
	if clean == "" {
		if g.searchQuery == "" {
			g.searchStatus = "Clipboard empty"
		}
		return
	}
	g.syncSearchFieldFromQuery()
	if isURLPaste(clean) {
		g.searchField.SetText(clean)
	} else {
		g.searchField.Insert(clean)
	}
	g.searchQuery = g.searchField.Text()
	g.onSearchTextChanged()
}

func isURLPaste(s string) bool {
	lower := strings.ToLower(s)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func (g *Game) submitSearch() {
	g.blurSearch()
	g.syncSearchFieldFromQuery()
	g.markConfigDirty()
	if g.searcher == nil {
		return
	}
	if strings.TrimSpace(g.searchQuery) == "" {
		g.searcher.SetQueryForTab("", g.activeTab.catalogTab())
		g.searchStatus = "Type query or paste URL"
		return
	}
	g.detailStack = nil
	g.lastSearchedTab = g.activeTab
	g.searchStatus = "Searching..."
	g.searcher.SubmitForTab(g.searchQuery, g.activeTab.catalogTab())
}

func (g *Game) onSearchTextChanged() {
	g.markConfigDirty()
	if g.searcher == nil {
		return
	}
	if strings.TrimSpace(g.searchQuery) == "" {
		g.searcher.SetQueryForTab("", g.activeTab.catalogTab())
		g.searchStatus = "Type query or paste URL"
		return
	}
	g.detailStack = nil
	g.lastSearchedTab = g.activeTab
	g.searchStatus = "Typing..."
	g.searcher.SetQueryForTab(g.searchQuery, g.activeTab.catalogTab())
}

func (g *Game) handleSearchKeys() {
	g.syncSearchFieldFromQuery()
	g.searchField.HandleKeys(textKeyCallbacks{
		AllowUpDown: true,
		OnCancel:    g.blurSearch,
		OnSubmit:    g.submitSearch,
		OnPaste:     g.pasteSearch,
		OnClear:     g.clearSearch,
		OnChange: func() {
			g.searchQuery = g.searchField.Text()
			g.onSearchTextChanged()
		},
		OnStep: g.moveResultSelection,
	})
}

func (g *Game) switchBrowserTab(tab browserTab) {
	defer g.markDirty(dirtyBrowser)
	if tab != browserTabSongs && tab != browserTabQueue && !g.supportsBrowserTab(tab) {
		g.searchStatus = "Tab needs InnerTube"
		return
	}
	g.queueDrag.clear()
	if g.bottom == bottomSettings {
		g.bottom = bottomBrowser
	}
	g.detailStack = nil
	g.activeTab = tab
	if tab == browserTabQueue {
		g.blurSearch()
		g.clampQueueBrowserScroll()
		g.requestVisibleArtwork()
		return
	}
	if strings.TrimSpace(g.searchQuery) != "" && tab != g.lastSearchedTab && g.searcher != nil {
		g.lastSearchedTab = tab
		g.searchStatus = "Searching..."
		g.searcher.SubmitForTab(g.searchQuery, tab.catalogTab())
	} else {
		g.requestVisibleArtwork()
	}
}

func (g *Game) openCollection(col catalog.Collection) {
	if g.searcher == nil || col.ID == "" {
		return
	}
	g.blurSearch()
	g.searchStatus = "Loading..."
	g.searcher.Browse(col)
}

func (g *Game) closeCatalog() {
	g.bottom = bottomPlaylist
	g.blurSearch()
	g.markConfigDirty()
}

func (g *Game) popDetail() {
	if len(g.detailStack) == 0 {
		return
	}
	g.detailStack = g.detailStack[:len(g.detailStack)-1]
	if len(g.detailStack) > 0 {
		cur := g.detailStack[len(g.detailStack)-1]
		g.searchStatus = fmt.Sprintf("%s: %d tracks", truncateRunes(cur.detail.Collection.Title, 14), len(cur.detail.Tracks))
	} else {
		g.searchStatus = fmt.Sprintf("%d %s", len(g.collections), g.activeTab.catalogTab())
	}
	g.requestVisibleArtwork()
}

var browserWidgetTabs = map[string]browserTab{
	WidgetBrowserTabSongs:    browserTabSongs,
	WidgetBrowserTabPlaylist: browserTabPlaylists,
	WidgetBrowserTabAlbums:   browserTabAlbums,
	WidgetBrowserTabArtists:  browserTabArtists,
	WidgetBrowserTabQueue:    browserTabQueue,
}

func (g *Game) onBrowserClick(id string) bool {
	if g.artModalOpen() {
		if id == WidgetNowPlayingArt {
			g.modal = modalNone
		}
		return true
	}

	switch id {
	case WidgetEject:
		g.focusSearch()
		return true
	case WidgetBrowserSettings:
		if g.bottom == bottomSettings {
			g.bottom = bottomBrowser
		} else {
			g.bottom = bottomSettings
		}
		g.blurSearch()
		return true
	case WidgetBrowserModePL:
		g.closeCatalog()
		return true
	}

	if g.inSettings() {
		return g.onSettingsClick(id)
	}

	if tab, ok := browserWidgetTabs[id]; ok {
		g.switchBrowserTab(tab)
		return true
	}

	switch id {
	case WidgetDetailBack:
		g.popDetail()
	case WidgetDetailModeToggle:
		if len(g.detailStack) > 0 {
			cur := &g.detailStack[len(g.detailStack)-1]
			cur.showAlbums = !cur.showAlbums
			cur.selected = 0
			cur.scroll = 0
			g.requestVisibleArtwork()
		}
	case WidgetQueueMoveUp:
		if g.ctrl != nil && g.queueSelected > 0 && g.queueSelected < len(g.snap.Queue) {
			g.ctrl.Send(playback.MoveTracks{Indices: []int{g.queueSelected}, Target: g.queueSelected - 1})
			g.queueSelected--
		}
	case WidgetQueueMoveDown:
		if g.ctrl != nil && g.queueSelected >= 0 && g.queueSelected+1 < len(g.snap.Queue) {
			g.ctrl.Send(playback.MoveTracks{Indices: []int{g.queueSelected}, Target: g.queueSelected + 2})
			g.queueSelected++
		}
	case WidgetQueueRemove:
		g.removeSelectedBrowserQueueTrack()
	case WidgetQueueClear:
		if g.ctrl != nil {
			g.ctrl.Send(playback.SetQueue{Tracks: nil, Index: -1})
			g.queueSelected = 0
			g.queueScroll = 0
		}
	case WidgetSearchInput:
		g.focusSearch()
	case WidgetSearchSubmit:
		g.submitSearch()
	case WidgetSearchClear:
		g.clearSearch()
	case WidgetNowPlayingArt:
		if g.artModalOpen() {
			g.modal = modalNone
		} else {
			g.modal = modalArt
			g.ensureNowPlayingTexture(g.snap.Track)
		}
	case WidgetBrowserPlay:
		g.onBrowserPrimaryAction()
	case WidgetBrowserQueue:
		g.onBrowserQueueAction()
	case WidgetBrowserImportAll:
		g.onBrowserImportAllAction()
	case WidgetBrowserAutoplay:
		if g.ctrl != nil {
			g.ctrl.Send(playback.SetAutoplay{Enabled: !g.snap.Autoplay})
			g.markConfigDirty()
		}
	default:
		if rowIdx, ok := browserRowIndexForWidget(id); ok {
			g.onBrowserRowClick(rowIdx)
			return true
		}
		return false
	}
	return true
}

func browserRowIndexForWidget(id string) (int, bool) {
	for row, rowID := range resultRowWidgets {
		if id == rowID {
			return row, true
		}
	}
	return -1, false
}

func (g *Game) cancelBrowserQueueDrag() bool {
	if g.queueDrag.cancel(g.pointer.Pressed()) {
		g.markDirty(dirtyBrowser)
		return true
	}
	return false
}

func (g *Game) updateBrowserQueueDrag(topY, cy int, pressed, justPressed bool) bool {
	if g.inSettings() || g.artModalOpen() || len(g.detailStack) > 0 || g.activeTab != browserTabQueue {
		if !pressed {
			g.queueDrag.canceled = false
		}
		g.queueDrag.clear()
		return false
	}
	hoveredRow := -1
	if row, ok := browserRowIndexForWidget(g.pointer.Active()); ok {
		hoveredRow = row
	}
	maxScroll := 0
	if len(g.snap.Queue) > VisibleResultRows {
		maxScroll = len(g.snap.Queue) - VisibleResultRows
	}
	wasActive := g.queueDrag.active
	wasTarget := g.queueDrag.target
	wasScroll := g.queueScroll
	suppress := g.queueDrag.update(listDragParams{
		listTop:       ResultListBounds.Min.Y + topY,
		listBottom:    ResultListBounds.Max.Y + topY,
		rowHeight:     ResultRowHeight,
		visibleRows:   VisibleResultRows,
		scroll:        g.queueScroll,
		maxScroll:     maxScroll,
		queueLen:      len(g.snap.Queue),
		queueRev:      g.snap.QueueRev,
		allowStart:    true,
		pressed:       pressed,
		justPressed:   justPressed,
		windowFocused: g.windowFocused,
		cursorY:       cy,
		hoveredRow:    hoveredRow,
		onActivate: func(pressRow int) []int {
			g.queueSelected = pressRow
			return []int{pressRow}
		},
		onScroll: func(delta int) int {
			g.scrollResults(delta)
			return g.queueScroll
		},
		onDrop: func(indices []int, target, pressRow, insertAt int) {
			if g.ctrl == nil {
				return
			}
			g.ctrl.Send(playback.MoveTracks{Indices: []int{pressRow}, Target: target})
			g.queueSelected = insertAt
		},
	})
	if suppress || g.queueDrag.active != wasActive || g.queueDrag.target != wasTarget || g.queueScroll != wasScroll {
		g.markDirty(dirtyBrowser)
	}
	return suppress
}

type browserListKind int

const (
	browserListEmpty browserListKind = iota
	browserListTracks
	browserListCollections
	browserListDetailTracks
	browserListDetailAlbums
	browserListQueue
)

type browserListView struct {
	kind       browserListKind
	tracks     []model.Track
	cols       []catalog.Collection
	scroll     int
	selected   int
	playingIdx int
	detail     *detailFrame
}

func (v browserListView) len() int {
	if v.isCollections() {
		return len(v.cols)
	}
	return len(v.tracks)
}

func (v browserListView) isCollections() bool {
	return v.kind == browserListCollections || v.kind == browserListDetailAlbums
}

func (g *Game) activeBrowserList() browserListView {
	if len(g.detailStack) > 0 {
		cur := &g.detailStack[len(g.detailStack)-1]
		if cur.showAlbums {
			return browserListView{
				kind:       browserListDetailAlbums,
				cols:       cur.detail.Albums,
				scroll:     cur.scroll,
				selected:   cur.selected,
				playingIdx: -1,
				detail:     cur,
			}
		}
		return browserListView{
			kind:       browserListDetailTracks,
			tracks:     cur.detail.Tracks,
			scroll:     cur.scroll,
			selected:   cur.selected,
			playingIdx: -1,
			detail:     cur,
		}
	}
	if g.activeTab == browserTabQueue {
		return browserListView{
			kind:       browserListQueue,
			tracks:     g.snap.Queue,
			scroll:     g.queueScroll,
			selected:   g.queueSelected,
			playingIdx: g.snap.Index,
		}
	}
	if len(g.collections) > 0 {
		return browserListView{
			kind:       browserListCollections,
			cols:       g.collections,
			scroll:     g.scrollOffset,
			selected:   g.selectedResult,
			playingIdx: -1,
		}
	}
	if len(g.results) > 0 {
		return browserListView{
			kind:       browserListTracks,
			tracks:     g.results,
			scroll:     g.scrollOffset,
			selected:   g.selectedResult,
			playingIdx: -1,
		}
	}
	return browserListView{kind: browserListEmpty, playingIdx: -1}
}

func (g *Game) setBrowserSelection(v browserListView, scroll, selected int) {
	switch v.kind {
	case browserListDetailAlbums, browserListDetailTracks:
		if v.detail != nil {
			v.detail.scroll = scroll
			v.detail.selected = selected
		}
	case browserListQueue:
		g.queueScroll = scroll
		g.queueSelected = selected
	default:
		g.scrollOffset = scroll
		g.selectedResult = selected
	}
}

func (g *Game) onBrowserRowClick(rowIdx int) {
	v := g.activeBrowserList()
	idx := v.scroll + rowIdx
	if idx < 0 || idx >= v.len() {
		return
	}
	if v.selected != idx {
		g.setBrowserSelection(v, v.scroll, idx)
		return
	}
	switch {
	case v.isCollections():
		g.openCollection(v.cols[idx])
	case v.kind == browserListQueue:
		if g.ctrl != nil {
			g.clearError()
			g.ctrl.Send(playback.PlayIndex{Index: idx})
		}
	default:
		g.playTrack(v.tracks[idx])
	}
}

func (g *Game) enqueueTrack(tr model.Track) {
	if g.ctrl == nil {
		return
	}
	g.ctrl.Send(playback.Enqueue{Tracks: []model.Track{tr}})
	g.searchStatus = "Queued: " + truncateRunes(trackDisplayTitle(tr), 18)
}

func (g *Game) onBrowserRowRightClick(rowIdx int) {
	if g.ctrl == nil {
		return
	}
	v := g.activeBrowserList()
	if v.kind == browserListQueue || v.kind == browserListEmpty {
		return
	}
	idx := v.scroll + rowIdx
	if idx < 0 || idx >= v.len() {
		return
	}
	g.setBrowserSelection(v, v.scroll, idx)
	if v.isCollections() {
		g.queueCollection(v.cols[idx])
		return
	}
	g.enqueueTrack(v.tracks[idx])
}

func (g *Game) onBrowserPrimaryAction() {
	v := g.activeBrowserList()
	if v.selected < 0 || v.selected >= v.len() {
		if v.kind == browserListDetailTracks && len(v.tracks) > 0 {
			g.onBrowserImportAllAction()
		}
		return
	}
	switch {
	case v.isCollections():
		g.openCollection(v.cols[v.selected])
	case v.kind == browserListQueue:
		if g.ctrl != nil {
			g.clearError()
			g.ctrl.Send(playback.PlayIndex{Index: v.selected})
		}
	default:
		g.playTrack(v.tracks[v.selected])
	}
}

func (g *Game) drainQueueCollectionResults() {
	for {
		select {
		case res := <-g.queueColResults:
			if res.err != nil {
				g.searchStatus = fmt.Sprintf("Err: %v", res.err)
				continue
			}
			if len(res.tracks) == 0 {
				g.searchStatus = "No tracks in " + truncateRunes(res.col.Title, 14)
				continue
			}
			if g.ctrl != nil {
				g.ctrl.Send(playback.Enqueue{Tracks: res.tracks})
				g.searchStatus = fmt.Sprintf("Queued %d: %s", len(res.tracks), truncateRunes(res.col.Title, 12))
			}
		default:
			return
		}
	}
}

func (g *Game) queueCollection(col catalog.Collection) {
	tc, ok := g.cat.(catalog.TabCatalog)
	if !ok || col.ID == "" {
		return
	}
	g.searchStatus = "Queuing " + truncateRunes(col.Title, 16) + "..."
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		if g.sem != nil {
			select {
			case g.sem <- struct{}{}:
				defer func() { <-g.sem }()
			case <-g.ctx.Done():
				return
			}
		}
		ctx, cancel := context.WithTimeout(g.ctx, 15*time.Second)
		defer cancel()
		detail, err := tc.BrowseCollection(ctx, col)
		select {
		case g.queueColResults <- collectionQueueResult{col: col, tracks: detail.Tracks, err: err}:
		case <-g.ctx.Done():
		}
	}()
}

func (g *Game) removeSelectedBrowserQueueTrack() {
	if g.ctrl == nil || g.queueSelected < 0 || g.queueSelected >= len(g.snap.Queue) {
		return
	}
	g.ctrl.Send(playback.RemoveIndices{Indices: []int{g.queueSelected}})
	if g.queueSelected >= len(g.snap.Queue)-1 && g.queueSelected > 0 {
		g.queueSelected--
	}
}

func (g *Game) onBrowserQueueAction() {
	if g.ctrl == nil {
		return
	}
	v := g.activeBrowserList()
	if v.kind == browserListQueue {
		g.removeSelectedBrowserQueueTrack()
		return
	}
	if v.selected < 0 || v.selected >= v.len() {
		return
	}
	if v.isCollections() {
		g.queueCollection(v.cols[v.selected])
		return
	}
	g.enqueueTrack(v.tracks[v.selected])
}

func (g *Game) onBrowserImportAllAction() {
	if g.ctrl == nil {
		return
	}
	var tracks []model.Track
	if len(g.detailStack) > 0 {
		tracks = g.detailStack[len(g.detailStack)-1].detail.Tracks
	} else {
		tracks = g.results
	}
	if len(tracks) == 0 {
		return
	}
	g.ctrl.Send(playback.Enqueue{Tracks: tracks})
	g.clearError()
	g.searchStatus = fmt.Sprintf("Queued %d tracks", len(tracks))
}

func (g *Game) playTrack(tr model.Track) {
	if g.ctrl == nil {
		return
	}
	g.clearError()
	g.ctrl.Send(playback.SetQueue{
		Tracks:   []model.Track{tr},
		Index:    0,
		AutoPlay: true,
	})
}

func (g *Game) moveResultSelection(delta int) {
	v := g.activeBrowserList()
	count := v.len()
	if count == 0 {
		return
	}
	next, sc := stepSelection(v.selected, v.scroll, count, delta)
	g.setBrowserSelection(v, sc, next)
	g.requestVisibleArtwork()
}

func stepSelection(selected, scroll, count, delta int) (int, int) {
	next := selected + delta
	if next < 0 {
		next = 0
	} else if next >= count {
		next = count - 1
	}
	if next < scroll {
		scroll = next
	} else if next >= scroll+VisibleResultRows {
		scroll = next - VisibleResultRows + 1
	}
	return next, scroll
}

func (g *Game) scrollResults(delta int) {
	v := g.activeBrowserList()
	sc := clampScroll(v.scroll+delta, v.len())
	g.setBrowserSelection(v, sc, v.selected)
	g.requestVisibleArtwork()
}

func (g *Game) clampQueueBrowserScroll() {
	g.queueScroll = clampScroll(g.queueScroll, len(g.snap.Queue))
	if g.queueSelected >= len(g.snap.Queue) && len(g.snap.Queue) > 0 {
		g.queueSelected = len(g.snap.Queue) - 1
	}
}

func clampScroll(offset, count int) int {
	if count <= VisibleResultRows || offset < 0 {
		return 0
	}
	maxOffset := count - VisibleResultRows
	if offset > maxOffset {
		return maxOffset
	}
	return offset
}
