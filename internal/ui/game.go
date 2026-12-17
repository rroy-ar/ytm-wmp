package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
	"github.com/hajimehoshi/ebiten/v2/text/v2"

	"github.com/rroy-ar/ytm-wmp/internal/artwork"
	"github.com/rroy-ar/ytm-wmp/internal/catalog"
	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/playback"
	"github.com/rroy-ar/ytm-wmp/internal/skin"
	"github.com/rroy-ar/ytm-wmp/internal/store"
	"github.com/rroy-ar/ytm-wmp/internal/ui/skinview"
)

const (
	seekStep   = 5 * time.Second
	volumeStep = 0.1
)

type panelKind int

const (
	panelMain panelKind = iota
	panelEQ
	panelPlaylist
)

type panelSlot struct {
	visible bool
	shaded  bool
}

func defaultPanels() [3]panelSlot {
	return [3]panelSlot{
		panelMain:     {visible: true},
		panelPlaylist: {visible: true},
	}
}

type bottomMode uint8

const (
	bottomPlaylist bottomMode = iota
	bottomBrowser
	bottomSettings
)

type activeModal uint8

const (
	modalNone activeModal = iota
	modalArt
)

type uiAction uint8

const (
	actionNone uiAction = iota
	actionPrev
	actionPlay
	actionPause
	actionTogglePlayPause
	actionStop
	actionNext
	actionToggleShuffle
	actionCycleRepeat
	actionToggleAutoplay
	actionToggleEQ
	actionTogglePL
	actionToggleMainShade
	actionToggleTimeMode
	actionCycleVis
	actionToggleDoubleSize
	actionToggleSettings
	actionFocusSearch
	actionOpenSkinPicker
	actionMinimize
	actionQuit
)

// PlaybackController drives playback via commands, events, and atomic snapshots.
type PlaybackController interface {
	Run(ctx context.Context)
	Send(cmd playback.Command) bool
	Events() <-chan playback.Event
	Snapshot() playback.Snapshot
}

// AudioLifecycle initializes and closes the audio device on UI lifecycle
// boundaries; playback control goes through PlaybackController.
type AudioLifecycle interface {
	Init() error
	Close()
}

// ArtworkSource fetches and caches resized track thumbnails off the UI thread.
type ArtworkSource interface {
	Get(ctx context.Context, videoID, thumbnailURL string) (artwork.Bundle, error)
	LookupMemory(videoID string) (artwork.Bundle, bool)
}

// GameOption customizes Game wiring for catalog search, artwork, and rack persistence.
type GameOption func(*Game)

// WithCatalog enables catalog search, playlist import, and track metadata enrichment.
func WithCatalog(cat catalog.Catalog) GameOption {
	return func(g *Game) { g.cat = cat }
}

// WithYouTubeCatalog sets the regular YouTube (yt-dlp) catalog used for `yt:`
// / `ytdlp:` prefixed searches in the browser panel.
func WithYouTubeCatalog(cat catalog.Catalog) GameOption {
	return func(g *Game) { g.ytCat = cat }
}

// WithArtwork enables asynchronous thumbnail fetching and display.
func WithArtwork(art ArtworkSource) GameOption {
	return func(g *Game) { g.art = art }
}

// WithInitialQuery seeds the browser search box and runs an initial lookup.
func WithInitialQuery(q string) GameOption {
	return func(g *Game) {
		g.searchQuery = strings.TrimSpace(q)
		if g.searchQuery != "" {
			g.bottom = bottomBrowser
		}
	}
}

// WithSearchDebounce overrides the typing debounce window used by the catalog searcher.
func WithSearchDebounce(d time.Duration) GameOption {
	return func(g *Game) {
		g.searchDebounce = d
		g.hasSearchDebounce = true
	}
}

// WithClipboard overrides the clipboard reader used for browser search and M3U paste.
func WithClipboard(fn ClipboardFunc) GameOption {
	return func(g *Game) { g.clipboard = fn }
}

// WithWindowResizer registers the OS window resize callback invoked when EQ/PL panels toggle.
func WithWindowResizer(fn func(w, h int)) GameOption {
	return func(g *Game) { g.windowResizer = fn }
}

// WithEQPath configures where EQ band/preamp state is atomically persisted.
func WithEQPath(path string) GameOption {
	return func(g *Game) { g.eqPath = path }
}

// WithPlaylistPath configures the default M3U save/load file path.
func WithPlaylistPath(path string) GameOption {
	return func(g *Game) { g.plM3UPath = path }
}

// WithSkinName records the loaded skin label for the debug overlay.
func WithSkinName(name string) GameOption {
	return func(g *Game) { g.skinName = name }
}

// WithSkinPath records the loaded skin path so the skin picker opens in its directory.
func WithSkinPath(path string) GameOption {
	return func(g *Game) {
		g.skinPath = path
		if g.skinName == "" && path != "" {
			g.skinName = filepath.Base(path)
		}
	}
}

// WithSkinPicker overrides the OS file chooser used by the main window skin button.
func WithSkinPicker(fn SkinPickerFunc) GameOption {
	return func(g *Game) { g.skinPicker = fn }
}

// WithIME enables Ebitengine's platform IME Composer (used when running inside
// ebiten.RunGame; disabled in headless unit tests).
func WithIME(enabled bool) GameOption {
	return func(g *Game) { g.imeEnabled = enabled }
}

// WithWindowStatePoller registers a callback that reports (focused, minimized)
// for the OS window. Game throttles polling to avoid per-frame GLFW round-trips.
func WithWindowStatePoller(fn func() (focused, minimized bool)) GameOption {
	return func(g *Game) { g.windowStatePoller = fn }
}

// WithToolStatus seeds initial yt-dlp and ffmpeg dependency statuses.
func WithToolStatus(ytdlp, ffmpeg ToolStatus) GameOption {
	return func(g *Game) {
		g.ytdlpStatus = ytdlp
		g.ffmpegStatus = ffmpeg
	}
}

// WithToolChecker registers the async dependency verification callback.
func WithToolChecker(fn ToolCheckFunc) GameOption {
	return func(g *Game) { g.toolChecker = fn }
}

// WithToolApplier registers the callback invoked when tool binary paths update.
func WithToolApplier(fn func(ytdlpPath, ffmpegPath string)) GameOption {
	return func(g *Game) { g.toolApplier = fn }
}

// WithBufferApplier registers the callback invoked when audio buffer size changes.
func WithBufferApplier(fn func(time.Duration)) GameOption {
	return func(g *Game) { g.bufferApplier = fn }
}

// WithDiscordSwitch registers the callback invoked when Discord Rich Presence
// is turned on or off. It runs on the UI thread and must not block.
func WithDiscordSwitch(fn func(enabled bool)) GameOption {
	return func(g *Game) { g.discordSwitch = fn }
}

// WithDefaultSkinPath sets the bundled dev-skin path used by Settings reset.
func WithDefaultSkinPath(path string) GameOption {
	return func(g *Game) { g.defaultSkinPath = path }
}

// WithDefaultSkinFS sets an embedded filesystem fallback for resetting to the
// built-in dev skin when defaultSkinPath is unavailable on disk.
func WithDefaultSkinFS(fsys fs.FS) GameOption {
	return func(g *Game) { g.defaultSkinFS = fsys }
}

// WithConfigPath configures where global application state is atomically persisted.
func WithConfigPath(path string) GameOption {
	return func(g *Game) { g.configPath = path }
}

// WithInitialConfig restores persisted UI, window, tool, and search state.
func WithInitialConfig(cfg store.Config) GameOption {
	return func(g *Game) {
		cfg = store.Sanitize(cfg)
		g.panels[panelMain] = panelSlot{visible: true, shaded: cfg.Windows[store.WindowMain].Shaded}
		g.panels[panelEQ] = panelSlot{visible: cfg.Windows[store.WindowEQ].Visible, shaded: cfg.Windows[store.WindowEQ].Shaded}
		g.panels[panelPlaylist] = panelSlot{visible: cfg.Windows[store.WindowPlaylist].Visible, shaded: cfg.Windows[store.WindowPlaylist].Shaded}
		if g.searchQuery == "" {
			if cfg.BrowserMode {
				g.bottom = bottomBrowser
			} else {
				g.bottom = bottomPlaylist
			}
			g.searchQuery = cfg.LastSearch
		}
		g.timeRemaining = cfg.TimeRemaining
		g.balance = cfg.Balance
		g.scale = cfg.Scale
		g.bufferMs = cfg.BufferMs
		g.discord = cfg.Discord
		g.cacheDir = cfg.CacheDir
		g.cacheMaxMB = cfg.CacheMaxMB
		g.ytdlpStatus.Configured = cfg.ToolPaths.YTDLP
		g.ffmpegStatus.Configured = cfg.ToolPaths.FFmpeg
	}
}

// WithStartupWarning displays a dismissible warning toast once the UI opens.
func WithStartupWarning(msg string) GameOption {
	return func(g *Game) { g.startupWarning = strings.TrimSpace(msg) }
}

type skinLoadResult struct {
	path string
	skin *skin.Skin
	err  error
}

// Game is the Ebitengine application: a docked Winamp rack (Main, EQ,
// Playlist/Browser) wired to the playback actor.
type Game struct {
	ctx    context.Context
	cancel context.CancelFunc

	skin           *skin.Skin
	skinName       string
	skinPath       string
	skinPicker     SkinPickerFunc
	skinPickActive bool
	skinLoadCh     chan skinLoadResult
	ctrl           PlaybackController
	sink           AudioLifecycle
	cat            catalog.Catalog
	ytCat          catalog.Catalog
	art            ArtworkSource

	view            *skinview.View
	textFace        text.Face
	pointer         Pointer
	snap            playback.Snapshot
	hasSnap         bool
	debug           bool
	audioInit       bool
	imeEnabled      bool
	quitRequested   bool
	windowFocused   bool
	windowMinimized bool

	windowResizer     func(w, h int)
	windowStatePoller func() (focused, minimized bool)
	lastCanvasHeight  int
	windowControls    WindowControls
	winDrag           windowDrag

	panels       [3]panelSlot
	bottom       bottomMode
	modal        activeModal
	focusedPanel panelKind
	titleClick   doubleClickTracker

	tick              uint64
	now               time.Time
	marqueeStep       uint64
	cachedMarqueeID   string
	cachedMarqueeTit  string
	cachedMarqueeArt  string
	cachedMarqueeDur  time.Duration
	cachedMarqueeLine string
	timeRemaining     bool
	balance           float64
	dragSlider        string
	seekPreviewFrac   float64
	transientMsg      string
	transientUntil    time.Time

	startupWarning string
	configSaver    *store.DebouncedSaver
	widgetBuf      []Widget

	panelCacheState
	regionState
	cursorState

	browserPanel
	playlistPanel
	eqPanel
	visState
	settingsState
	toastState
	ctxMenu ctxMenuState
	ttfCache

	wg        sync.WaitGroup
	closeOnce sync.Once
}

// NewGame wires the UI to a loaded skin, playback controller, audio sink, and
// optional catalog/artwork services. It starts the playback actor under a
// derived context canceled by Close.
func NewGame(parent context.Context, s *skin.Skin, ctrl PlaybackController, sink AudioLifecycle, opts ...GameOption) *Game {
	ctx, cancel := context.WithCancel(parent)
	g := &Game{
		ctx:           ctx,
		cancel:        cancel,
		skin:          s,
		ctrl:          ctrl,
		sink:          sink,
		skinLoadCh:    make(chan skinLoadResult, 1),
		windowFocused: true,
		panels:        defaultPanels(),
		widgetBuf:     make([]Widget, 0, 64),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(g)
		}
	}
	g.textFace = initUITextFace()
	g.initBrowser()
	g.initPlaylist()
	g.initEQ()
	g.initSettings()
	g.initVisualizer()
	if bs, ok := g.sink.(interface{ SetBalance(float64) }); ok {
		bs.SetBalance(g.balance)
	}
	if g.configPath != "" {
		g.configSaver = store.NewDebouncedSaver(g.configPath, store.DefaultSaveDebounce, nil)
	}
	if g.startupWarning != "" {
		g.pushToast(toastWarn, g.startupWarning, defaultWarnToastTTL)
	}
	g.lastCanvasHeight = g.canvasHeight()

	if ctrl != nil {
		g.wg.Add(1)
		go func() {
			defer g.wg.Done()
			ctrl.Run(ctx)
		}()
	}
	return g
}

func (g *Game) showEQ() bool       { return g.panels[panelEQ].visible }
func (g *Game) showPL() bool       { return g.panels[panelPlaylist].visible }
func (g *Game) mainShaded() bool   { return g.panels[panelMain].shaded }
func (g *Game) eqShaded() bool     { return g.panels[panelEQ].shaded }
func (g *Game) plShaded() bool     { return g.panels[panelPlaylist].shaded }
func (g *Game) inBrowser() bool    { return g.bottom != bottomPlaylist }
func (g *Game) inSettings() bool   { return g.bottom == bottomSettings }
func (g *Game) artModalOpen() bool { return g.modal == modalArt }

func (g *Game) mainHeight() int {
	if g.mainShaded() {
		return ShadeWindowHeight
	}
	return MainWindowHeight
}

func (g *Game) eqHeight() int {
	if !g.showEQ() {
		return 0
	}
	if g.eqShaded() {
		return ShadeWindowHeight
	}
	return EQWindowHeight
}

func (g *Game) plHeight() int {
	if !g.showPL() {
		return 0
	}
	if g.plShaded() {
		return ShadeWindowHeight
	}
	return PlaylistHeight
}

func (g *Game) canvasHeight() int {
	return g.mainHeight() + g.eqHeight() + g.plHeight()
}

func (g *Game) eqTop() int {
	return g.mainHeight()
}

func (g *Game) plTop() int {
	return g.mainHeight() + g.eqHeight()
}

func (g *Game) syncWindowSize() {
	h := g.canvasHeight()
	if h == g.lastCanvasHeight {
		return
	}
	g.lastCanvasHeight = h
	if g.windowResizer != nil {
		w, winH := ScaledWindowSize(WindowWidth, h, g.scale)
		g.windowResizer(w, winH)
	}
}

func (g *Game) currentTime() time.Time {
	if !g.now.IsZero() {
		return g.now
	}
	return time.Now()
}

func (g *Game) setTransientStatus(msg string) {
	g.transientMsg = msg
	g.transientUntil = g.currentTime().Add(1500 * time.Millisecond)
}

func (g *Game) activeWidgets() []Widget {
	widgets := g.widgetBuf[:0]
	if g.mainShaded() {
		widgets = append(widgets, mainShadeWidgets...)
	} else {
		widgets = append(widgets, mainWidgets...)
		widgets = append(widgets, mainControlWidgets...)
	}
	if g.showEQ() {
		if g.eqShaded() {
			widgets = appendEQShadeWidgets(widgets, g.eqTop())
		} else {
			widgets = appendEQWidgets(widgets, g.eqTop())
		}
	}
	if g.showPL() {
		switch {
		case g.plShaded():
			widgets = appendPlaylistShadeWidgets(widgets, g.plTop())
		case g.inBrowser():
			widgets = g.appendBrowserWidgets(widgets, g.plTop())
		default:
			widgets = appendPlaylistWidgets(widgets, g.plTop(), g.plMenu)
		}
	}
	widgets = g.appendToastWidgets(widgets)
	g.widgetBuf = widgets
	return widgets
}

// Update advances input, drains playback/catalog events, and enforces the fixed
// timestep. It returns ebiten.Termination when the parent context is canceled or
// the close button is clicked.
func (g *Game) Update() error {
	if g.ctx != nil && g.ctx.Err() != nil {
		return ebiten.Termination
	}
	if g.quitRequested {
		return ebiten.Termination
	}

	g.tick++
	now := time.Now()
	g.now = now

	// The audio context and GPU textures must be created after Ebitengine has
	// started, so both happen on the first tick rather than in main.
	if !g.audioInit {
		g.audioInit = true
		if g.sink != nil {
			if err := g.sink.Init(); err != nil {
				g.setError(fmt.Sprintf("opening audio device: %v", err))
			}
		}
	}
	if g.view == nil && g.skin != nil {
		g.view = skinview.New(g.skin)
	}
	if g.textFace == nil {
		g.textFace = initUITextFace()
	}

	g.drainEvents()
	g.drainSkinLoads()
	g.drainSettingsResults()
	g.expireToasts(now)
	if g.ctrl != nil {
		g.snap = g.ctrl.Snapshot()
		g.hasSnap = true
	}
	g.updateBrowser()

	cursorX, cursorY := ebiten.CursorPosition()
	mousePressed := ebiten.IsMouseButtonPressed(ebiten.MouseButtonLeft)
	cursorX, cursorY, mousePressed = g.filterRegionPointer(cursorX, cursorY, mousePressed)
	cursorX, cursorY, mousePressed = g.filterContextMenuPointer(cursorX, cursorY, mousePressed)
	wasMousePressed := g.pointer.Pressed()
	justPressed := mousePressed && !wasMousePressed
	if g.windowStatePoller != nil && (g.tick == 1 || g.tick%6 == 1 || justPressed) {
		g.windowFocused, g.windowMinimized = g.windowStatePoller()
	}
	rightPressed := inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonRight)
	if rightPressed && g.onContextMenuRightClick(image.Pt(cursorX, cursorY)) {
		rightPressed = false
	}
	if g.ctxMenu.open {
		g.updateContextMenuPointer(cursorX, cursorY, mousePressed)
	} else {
		g.updatePanelPointer(now, cursorX, cursorY, mousePressed, wasMousePressed, justPressed, rightPressed)
	}

	g.updateTextIME()
	g.handleKeys()
	marqueeDiv := uint64(marqueeStepFrames)
	if !g.windowFocused {
		marqueeDiv = marqueeStepFrames * 2
	}
	if !g.windowMinimized && !g.mainShaded() && g.tick%marqueeDiv == 0 {
		g.marqueeStep++
	}
	g.stepVisualizer(g.snap.State == playback.StatePlaying)
	g.maybeSaveEQ()
	g.maybeSaveConfig()

	if inpututil.IsKeyJustPressed(ebiten.KeyF1) {
		g.toggleDebug()
	}
	g.syncRegion()
	g.syncCursor()
	g.syncUIDigest(now)
	return nil
}

// updatePanelPointer routes the mouse to the panels: focus, window drag,
// sliders, list drags, and widget clicks. rightPressed is a right-button press
// the context menu did not take.
func (g *Game) updatePanelPointer(now time.Time, cursorX, cursorY int, mousePressed, wasMousePressed, justPressed, rightPressed bool) {
	plTop := g.plTop()
	if justPressed {
		pt := image.Pt(cursorX, cursorY)
		g.updatePanelFocus(pt)
		if !g.handleTitlebarDoubleClick(pt, now) {
			g.beginWindowDrag(ebiten.CursorPositionF())
		}
		if g.searchFocused && !pt.In(offsetRect(SearchInputBounds, plTop)) && !pt.In(EjectButtonBounds) {
			g.searchFocused = false
		}
		if g.artModalOpen() && !pt.In(offsetRect(NowPlayingArtBounds, plTop)) {
			g.modal = modalNone
		}
	}
	if !g.artModalOpen() && !g.inSettings() && g.inBrowser() && g.showPL() && !g.plShaded() {
		pt := image.Pt(cursorX, cursorY)
		if len(g.detailStack) == 0 && g.activeTab != browserTabQueue &&
			(inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonMiddle) || rightPressed) &&
			pt.In(offsetRect(SearchInputBounds, plTop)) {
			g.pasteSearch()
		} else if rightPressed && pt.In(offsetRect(ResultListBounds, plTop)) {
			rowIdx := (cursorY - (ResultListBounds.Min.Y + plTop)) / ResultRowHeight
			if rowIdx >= 0 && rowIdx < len(resultRowWidgets) {
				g.onBrowserRowRightClick(rowIdx)
			}
		}
	}

	if g.winDrag.armed {
		x, y := ebiten.CursorPositionF()
		g.updateWindowDrag(x, y, mousePressed)
	}

	widgets := g.activeWidgets()
	clicked := g.pointer.Update(cursorX, cursorY, mousePressed, widgets)

	g.updateMainSliders(cursorX, mousePressed)
	if g.showEQ() {
		if g.eqShaded() {
			g.updateEQShadeDrag(cursorX, mousePressed)
		} else {
			g.ensureEQCache()
			g.updateEQDrag(g.eqTop(), cursorY, mousePressed)
		}
	}
	suppressClick := false
	if g.showPL() && !g.plShaded() {
		if g.inBrowser() {
			g.plDrag.clear()
			g.plDrag.canceled = false
			g.ensureBrowserCache()
			suppressClick = g.updateBrowserQueueDrag(plTop, cursorY, mousePressed, justPressed)
		} else {
			g.queueDrag.clear()
			g.queueDrag.canceled = false
			g.ensurePlaylistCache()
			suppressClick = g.updatePlaylist(plTop, cursorX, cursorY, mousePressed, justPressed)
		}
	} else {
		g.plDrag.clear()
		g.plDrag.canceled = false
		g.queueDrag.clear()
		g.queueDrag.canceled = false
	}

	if clicked != "" && !suppressClick {
		g.onClick(clicked)
	} else if !mousePressed && wasMousePressed && g.plMenu != plMenuNone {
		g.plMenu = plMenuNone
	}
}

// Draw renders the main window, optional EQ window, and Playlist/Browser panel.
// It never does I/O, resolves URLs, mutates UI state, or allocates textures.
func (g *Game) Draw(screen *ebiten.Image) {
	if !g.hasSnap && g.ctrl != nil {
		g.snap = g.ctrl.Snapshot()
		g.hasSnap = true
		g.markDirty(dirtyAll)
	}
	bounds := screen.Bounds()
	if !g.prepareDraw(screen, bounds) {
		return
	}

	screen.Fill(color.RGBA{R: 0x0c, G: 0x0f, B: 0x14, A: 0xff})

	if g.view == nil {
		ebitenutil.DebugPrintAt(screen, "skin view not ready", 8, 8)
	} else {
		if g.mainShaded() {
			g.drawMainShade(screen)
		} else {
			g.drawMainWindow(screen)
		}
		if g.showEQ() {
			if g.eqShaded() {
				g.drawEQShade(screen, g.eqTop())
			} else {
				g.drawEQ(screen, g.eqTop())
			}
		}
	}

	if g.showPL() {
		switch {
		case g.plShaded() && g.view != nil:
			g.drawPlaylistShade(screen, g.plTop())
		case g.inBrowser() || g.view == nil:
			g.drawBrowser(screen)
		default:
			g.drawPlaylist(screen, g.plTop())
		}
	}

	if _, ok := g.activeToast(); ok {
		g.drawToast(screen)
	}
	if g.ctxMenu.open {
		g.drawContextMenu(screen)
	}
	if g.debug {
		g.drawDebug(screen)
	}
	g.drawRegionMask(screen)

	g.lastStamp = g.currentDrawStamp(screen, bounds)
	g.screenDirty = 0
	g.hasDrawn = true
	g.drawCount++
}

// Layout keeps a fixed 275px logical width and adapts logical height to the
// open rack panels (Main, optional EQ, optional Playlist/Browser).
func (g *Game) Layout(_, _ int) (int, int) {
	return WindowWidth, g.canvasHeight()
}

// Close cancels the playback actor, searcher, and background workers, waits for
// them to stop, flushes EQ state, then releases the audio device.
func (g *Game) Close() {
	g.closeOnce.Do(func() {
		g.flushEQNow()
		g.flushConfigNow()
		if g.searcher != nil {
			g.searcher.Close()
		}
		if g.cancel != nil {
			g.cancel()
		}
		g.wg.Wait()
		if g.sink != nil {
			g.sink.Close()
		}
		for k, tex := range g.artTex {
			deallocateArtTextures(tex)
			delete(g.artTex, k)
		}
		g.artOrder = nil
		if g.artPlaceholder != nil {
			g.artPlaceholder.Deallocate()
			g.artPlaceholder = nil
		}
		if g.visImg != nil {
			g.visImg.Deallocate()
			g.visImg = nil
		}
		g.deallocateRegion()
		g.plCache.deallocate()
		g.eqCache.deallocate()
		g.browserCache.deallocate()
		if g.view != nil {
			g.view.Deallocate()
			g.view = nil
		}
	})
}

func (g *Game) drainEvents() {
	if g.ctrl == nil {
		return
	}
	events := g.ctrl.Events()
	if events == nil {
		return
	}
	for {
		select {
		case ev := <-events:
			switch e := ev.(type) {
			case playback.PlaybackError:
				g.setError(e.Message)
			case playback.StateChanged:
				if e.To == playback.StateResolving || e.To == playback.StatePlaying || e.To == playback.StateIdle {
					g.clearError()
				}
			case playback.TrackChanged:
				if vid := model.NormalizeTrackID(e.Track.ID); vid != "" {
					delete(g.enrichFailed, vid)
				}
				g.enrichDirty = true
				g.maybeEnrichTrack(e.Track)
				g.requestArtwork(e.Track)
				g.markConfigDirty()
			case playback.QueueChanged:
				clear(g.enrichFailed)
				g.enrichDirty = true
				g.markConfigDirty()
			case playback.VolumeChanged:
				g.markConfigDirty()
			}
		default:
			return
		}
	}
}

func (g *Game) setError(msg string) {
	g.pushActionToast("error", toastError, msg, "", "", 0)
	slog.Error("playback failed", "err", msg)
}

func (g *Game) clearError() {
	g.clearToastSource("error")
}

func (g *Game) markConfigDirty() {
	if g.configSaver != nil {
		g.configSaver.MarkDirty()
	}
}

func (g *Game) maybeSaveConfig() {
	if g.configSaver == nil {
		return
	}
	if err := g.configSaver.MaybeFlush(g.currentConfig); err != nil {
		slog.Debug("config save failed", "err", err)
	}
}

func (g *Game) flushConfigNow() {
	if g.configSaver == nil {
		return
	}
	if err := g.configSaver.Flush(g.currentConfig); err != nil {
		slog.Debug("config flush failed", "err", err)
	}
}

func (g *Game) currentConfig() store.Config {
	snap := g.snap
	if g.ctrl != nil {
		snap = g.ctrl.Snapshot()
	}
	scale := store.SanitizeScale(g.scale)
	cfg := store.Config{
		Version:       store.CurrentVersion,
		Skin:          g.skinPath,
		Volume:        snap.Volume,
		Balance:       g.balance,
		Scale:         scale,
		BufferMs:      g.bufferMs,
		CacheDir:      g.cacheDir,
		CacheMaxMB:    g.cacheMaxMB,
		BrowserMode:   g.inBrowser(),
		TimeRemaining: g.timeRemaining,
		Windows: map[string]store.WindowState{
			store.WindowMain:     {Visible: true, Shaded: g.mainShaded()},
			store.WindowEQ:       {Visible: g.showEQ(), Shaded: g.eqShaded()},
			store.WindowPlaylist: {Visible: g.showPL(), Shaded: g.plShaded()},
		},
		Queue:      store.TrackRefsFromModel(snap.Queue),
		QueueIndex: snap.Index,
		Shuffle:    snap.Shuffle,
		Repeat:     snap.Repeat.String(),
		Autoplay:   snap.Autoplay,
		LastSearch: g.searchQuery,

		CrossfadeSec: int(snap.Crossfade / time.Second),
		Discord:      g.discord,
		ToolPaths: store.ToolPaths{
			YTDLP:  g.ytdlpStatus.Configured,
			FFmpeg: g.ffmpegStatus.Configured,
		},
	}
	return store.Sanitize(cfg)
}

func (g *Game) toggleDebug() {
	g.debug = !g.debug
	g.markDirty(dirtyCompositor)
}
