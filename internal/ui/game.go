package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"log/slog"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
	"github.com/hajimehoshi/ebiten/v2/vector"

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
			g.browserMode = true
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
		g.showEQ = cfg.Windows[store.WindowEQ].Visible
		g.hidePL = !cfg.Windows[store.WindowPlaylist].Visible
		g.shadeMain = cfg.Windows[store.WindowMain].Shaded
		g.shadeEQ = cfg.Windows[store.WindowEQ].Shaded
		g.shadePL = cfg.Windows[store.WindowPlaylist].Shaded
		if g.searchQuery == "" {
			g.browserMode = cfg.BrowserMode
			g.searchQuery = cfg.LastSearch
		}
		g.timeRemaining = cfg.TimeRemaining
		g.balance = cfg.Balance
		g.scale = cfg.Scale
		g.bufferMs = cfg.BufferMs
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

	showEQ       bool
	hidePL       bool
	shadeMain    bool
	shadeEQ      bool
	shadePL      bool
	browserMode  bool
	showSettings bool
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

	lastScreen       *ebiten.Image
	lastScreenBounds image.Rectangle
	lastDrawnState   frameState
	hasDrawn         bool
	drawCount        uint64

	browserPanel
	playlistPanel
	eqPanel
	visState
	settingsState
	toastState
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

func (g *Game) mainHeight() int {
	if g.shadeMain {
		return ShadeWindowHeight
	}
	return MainWindowHeight
}

func (g *Game) eqHeight() int {
	if !g.showEQ {
		return 0
	}
	if g.shadeEQ {
		return ShadeWindowHeight
	}
	return EQWindowHeight
}

func (g *Game) plHeight() int {
	if g.hidePL {
		return 0
	}
	if g.shadePL {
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

func (g *Game) browserDeltaY() int {
	return g.plTop() - MainWindowHeight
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
	if g.shadeMain {
		widgets = append(widgets, mainShadeWidgets...)
	} else {
		widgets = append(widgets, mainWidgets...)
		widgets = append(widgets, mainControlWidgets...)
	}
	if g.showEQ {
		if g.shadeEQ {
			widgets = appendEQShadeWidgets(widgets, g.eqTop())
		} else {
			widgets = appendEQWidgets(widgets, g.eqTop())
		}
	}
	if !g.hidePL {
		switch {
		case g.shadePL:
			widgets = appendPlaylistShadeWidgets(widgets, g.plTop())
		case g.browserMode:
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
	wasMousePressed := g.pointer.Pressed()
	justPressed := mousePressed && !wasMousePressed
	if g.windowStatePoller != nil && (g.tick == 1 || g.tick%6 == 1 || justPressed) {
		g.windowFocused, g.windowMinimized = g.windowStatePoller()
	}
	dy := g.browserDeltaY()
	if justPressed {
		pt := image.Pt(cursorX, cursorY)
		g.updatePanelFocus(pt)
		g.handleTitlebarDoubleClick(pt, now)
		if g.searchFocused && !pt.In(offsetRect(SearchInputBounds, dy)) && !pt.In(EjectButtonBounds) {
			g.searchFocused = false
		}
		if g.showArtModal && !pt.In(offsetRect(NowPlayingArtBounds, dy)) {
			g.showArtModal = false
		}
	}
	if !g.showArtModal && !g.showSettings && g.browserMode && !g.hidePL && !g.shadePL {
		pt := image.Pt(cursorX, cursorY)
		if len(g.detailStack) == 0 && g.activeTab != browserTabQueue &&
			(inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonMiddle) || inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonRight)) &&
			pt.In(offsetRect(SearchInputBounds, dy)) {
			g.pasteSearch()
		} else if inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonRight) && pt.In(offsetRect(ResultListBounds, dy)) {
			rowIdx := (cursorY - (ResultListBounds.Min.Y + dy)) / ResultRowHeight
			if rowIdx >= 0 && rowIdx < len(resultRowWidgets) {
				g.onBrowserRowRightClick(rowIdx)
			}
		}
	}

	widgets := g.activeWidgets()
	clicked := g.pointer.Update(cursorX, cursorY, mousePressed, widgets)

	g.updateMainSliders(cursorX, mousePressed)
	if g.showEQ {
		if g.shadeEQ {
			g.updateEQShadeDrag(cursorX, mousePressed)
		} else {
			g.ensureEQCache()
			g.updateEQDrag(g.eqTop(), cursorY, mousePressed)
		}
	}
	suppressClick := false
	if !g.hidePL && !g.shadePL {
		if g.browserMode {
			g.clearPlaylistDrag()
			g.plDragCanceled = false
			g.ensureBrowserCache()
			suppressClick = g.updateBrowserQueueDrag(dy, cursorY, mousePressed, justPressed)
		} else {
			g.clearBrowserQueueDrag()
			g.queueDragCanceled = false
			g.ensurePlaylistCache()
			suppressClick = g.updatePlaylist(g.plTop(), cursorX, cursorY, mousePressed, justPressed)
		}
	} else {
		g.clearPlaylistDrag()
		g.plDragCanceled = false
		g.clearBrowserQueueDrag()
		g.queueDragCanceled = false
	}

	if clicked != "" && !suppressClick {
		g.onClick(clicked)
	} else if !mousePressed && wasMousePressed && g.plMenu != plMenuNone {
		g.plMenu = plMenuNone
	}

	g.updateSearchIME()
	g.handleKeys()
	marqueeDiv := uint64(marqueeStepFrames)
	if !g.windowFocused {
		marqueeDiv = marqueeStepFrames * 2
	}
	if !g.windowMinimized && !g.shadeMain && g.tick%marqueeDiv == 0 {
		g.marqueeStep++
	}
	g.stepVisualizer(g.snap.State == playback.StatePlaying)
	g.maybeSaveEQ()
	g.maybeSaveConfig()

	if inpututil.IsKeyJustPressed(ebiten.KeyF1) {
		g.toggleDebug()
	}
	return nil
}

func (g *Game) handleTitlebarDoubleClick(pt image.Point, now time.Time) {
	panel := -1
	switch {
	case pt.Y >= 0 && pt.Y < ShadeWindowHeight:
		if (!g.shadeMain && pt.X >= 0 && pt.X < 254) || (g.shadeMain && pt.X >= 0 && pt.X < 168) {
			panel = int(panelMain)
		}
	case g.showEQ && pt.Y >= g.eqTop() && pt.Y < g.eqTop()+ShadeWindowHeight:
		if !g.shadeEQ && pt.X >= 0 && pt.X < 254 {
			panel = int(panelEQ)
		} else if g.shadeEQ && ((pt.X >= 0 && pt.X < 61) || (pt.X > 158 && pt.X < 164) || (pt.X > 206 && pt.X < 254)) {
			panel = int(panelEQ)
		}
	case !g.hidePL && (!g.browserMode || g.shadePL) && pt.Y >= g.plTop() && pt.Y < g.plTop()+ShadeWindowHeight:
		if pt.X >= 0 && pt.X < 254 {
			panel = int(panelPlaylist)
		}
	}
	if panel < 0 {
		return
	}
	if !g.titleClick.Observe(panel, now) {
		return
	}
	switch panelKind(panel) {
	case panelMain:
		g.shadeMain = !g.shadeMain
		g.dragSlider = ""
	case panelEQ:
		g.shadeEQ = !g.shadeEQ
		g.eqDragBand = -1
		g.eqShadeDrag = ""
	case panelPlaylist:
		g.shadePL = !g.shadePL
		g.plMenu = plMenuNone
	}
	g.syncWindowSize()
	g.markConfigDirty()
}

func (g *Game) updatePanelFocus(pt image.Point) {
	switch {
	case pt.Y < g.mainHeight():
		g.focusedPanel = panelMain
	case g.showEQ && pt.Y < g.plTop():
		g.focusedPanel = panelEQ
	case !g.hidePL:
		g.focusedPanel = panelPlaylist
	default:
		g.focusedPanel = panelMain
	}
}

func (g *Game) updateMainSliders(cursorX int, pressed bool) {
	if !pressed {
		if (g.dragSlider == WidgetMainPosition || g.dragSlider == WidgetMainShadePos) && g.ctrl != nil && g.snap.Duration > 0 && g.snap.State != playback.StateIdle {
			target := time.Duration(g.seekPreviewFrac * float64(g.snap.Duration))
			g.ctrl.Send(playback.Seek{Position: target})
		}
		g.dragSlider = ""
		return
	}

	if g.dragSlider == "" {
		switch g.pointer.Active() {
		case WidgetMainVolume, WidgetMainBalance, WidgetMainPosition, WidgetMainShadePos:
			g.dragSlider = g.pointer.Active()
		}
	}

	switch g.dragSlider {
	case WidgetMainVolume:
		vol := sliderRatioX(cursorX, MainVolumeBounds, 14)
		g.setTransientStatus(fmt.Sprintf("VOLUME: %d%%", int(math.Round(vol*100))))
		if g.ctrl != nil && math.Abs(vol-g.snap.Volume) > 0.005 {
			g.ctrl.Send(playback.SetVolume{Volume: vol})
			g.markConfigDirty()
		}
	case WidgetMainBalance:
		g.applyBalanceRatio(sliderRatioX(cursorX, MainBalanceBounds, 14))
	case WidgetMainPosition:
		if g.snap.Duration > 0 && g.snap.State != playback.StateIdle {
			g.seekPreviewFrac = sliderRatioX(cursorX, MainPositionBounds, 29)
			target := time.Duration(g.seekPreviewFrac * float64(g.snap.Duration))
			g.setTransientStatus(fmt.Sprintf("SEEK TO: %s / %s", formatClock(target), formatClock(g.snap.Duration)))
		}
	case WidgetMainShadePos:
		if g.snap.Duration > 0 && g.snap.State != playback.StateIdle {
			g.seekPreviewFrac = sliderRatioX(cursorX, MainShadePosBounds, 3)
			target := time.Duration(g.seekPreviewFrac * float64(g.snap.Duration))
			g.setTransientStatus(fmt.Sprintf("SEEK TO: %s / %s", formatClock(target), formatClock(g.snap.Duration)))
		}
	}
}

type frameState struct {
	view           *skinview.View
	canvasH        int
	scale          float64
	windowFocused  bool
	focusedPanel   panelKind
	shadeMain      bool
	shadeEQ        bool
	shadePL        bool
	showEQ         bool
	hidePL         bool
	browserMode    bool
	showSettings   bool
	showArtModal   bool
	debug          bool
	debugTick      uint64
	debugCur       image.Point
	pointerHot     string
	pointerActive  string
	pointerPressed bool
	dragSlider     string
	state          playback.State
	trackID        string
	trackTitle     string
	trackArtist    string
	displaySec     int
	durSec         int
	posThumbX      int
	volThumbX      int
	volFrameIdx    int
	balThumbX      int
	balFrameIdx    int
	eqShadeVolX    int
	eqShadeBalX    int
	shuffle        bool
	repeat         playback.RepeatMode
	autoplay       bool
	timeRemaining  bool
	blinkOff       bool
	marqueeMsg     string
	marqueeScroll  int
	visMode        visMode
	visEpoch       uint64
	visImgReady    bool
	eqKey          eqRenderKey
	plKey          playlistRenderKey
	browserKey     browserRenderKey
	toastMsg       string
	toastKind      toastKind
	toastAction    string
}

func (g *Game) computeFrameState() frameState {
	snap := g.snap
	now := g.currentTime()
	st := frameState{
		view:           g.view,
		canvasH:        g.canvasHeight(),
		scale:          store.SanitizeScale(g.scale),
		windowFocused:  g.windowFocused,
		focusedPanel:   g.focusedPanel,
		shadeMain:      g.shadeMain,
		shadeEQ:        g.shadeEQ,
		shadePL:        g.shadePL,
		showEQ:         g.showEQ,
		hidePL:         g.hidePL,
		browserMode:    g.browserMode,
		showSettings:   g.showSettings,
		showArtModal:   g.showArtModal,
		debug:          g.debug,
		pointerActive:  g.pointer.Active(),
		pointerPressed: g.pointer.Pressed(),
		dragSlider:     g.dragSlider,
		state:          snap.State,
		trackID:        snap.Track.ID,
		trackTitle:     snap.Track.Title,
		trackArtist:    snap.Track.Artist,
		durSec:         int(snap.Duration.Round(time.Second).Seconds()),
		shuffle:        snap.Shuffle,
		repeat:         snap.Repeat,
		autoplay:       snap.Autoplay,
		timeRemaining:  g.timeRemaining,
		posThumbX:      -1,
	}
	if g.debug {
		st.debugTick = g.tick / 6
		st.debugCur = g.pointer.Position()
		st.pointerHot = g.pointer.Hot()
	} else if g.plMenu != plMenuNone {
		st.pointerHot = g.pointer.Hot()
	}

	if snap.State != playback.StateIdle {
		display := snap.Position
		if g.timeRemaining && snap.Duration > 0 {
			display = snap.Duration - snap.Position
			if display < 0 {
				display = 0
			}
		}
		if display < 0 {
			display = 0
		}
		st.displaySec = int(math.Floor(display.Seconds()))
		if snap.State == playback.StatePaused {
			st.blinkOff = (g.tick/30)%2 == 1
		}
		if snap.Duration > 0 {
			frac := float64(snap.Position) / float64(snap.Duration)
			if g.dragSlider == WidgetMainPosition || g.dragSlider == WidgetMainShadePos {
				frac = g.seekPreviewFrac
			}
			frac = clampUnit(frac)
			if g.shadeMain {
				st.posThumbX = MainShadePosBounds.Min.X + int(math.Round(frac*float64(MainShadePosBounds.Dx()-3)))
			} else {
				st.posThumbX = MainPositionBounds.Min.X + int(math.Round(frac*float64(MainPositionBounds.Dx()-29)))
			}
		}
	}

	if !g.shadeMain {
		vol := clampUnit(snap.Volume)
		st.volThumbX = MainVolumeBounds.Min.X + int(math.Round(vol*float64(65-14)))
		st.volFrameIdx = skin.VolumeFrameRect(vol).Min.Y / 15
		balRatio := clampUnit((g.balance + 1.0) / 2.0)
		st.balThumbX = MainBalanceBounds.Min.X + int(math.Round(balRatio*float64(MainBalanceBounds.Dx()-14)))
		st.balFrameIdx = skin.BalanceFrameRect(g.balance).Min.Y / 15

		msg := g.marqueeText(snap)
		st.marqueeMsg = msg
		st.marqueeScroll = g.marqueeScrollPx(msg)
		st.visMode = g.visMode
		st.visEpoch = g.visEpoch
		st.visImgReady = g.visImg != nil
	}

	if g.view != nil && g.showEQ {
		if g.shadeEQ {
			volFrac := clampUnit(snap.Volume)
			st.eqShadeVolX = 61 + int(math.Round(volFrac*float64(97-3)))
			balFrac := clampUnit((g.balance + 1.0) / 2.0)
			st.eqShadeBalX = 164 + int(math.Round(balFrac*float64(42-3)))
		} else {
			st.eqKey = g.computeEQRenderKey(g.focusedPanel == panelEQ && g.windowFocused)
		}
	}

	if !g.hidePL && !g.shadePL {
		if g.browserMode || g.view == nil {
			st.browserKey = g.computeBrowserRenderKey()
		} else {
			st.plKey, _, _ = g.computePlaylistRenderKey(g.focusedPanel == panelPlaylist && g.windowFocused, now)
		}
	}

	if t, ok := g.activeToast(); ok {
		st.toastMsg = t.message
		st.toastKind = t.kind
		st.toastAction = t.actionID
	}
	return st
}

// Draw renders the main window, optional EQ window, and Playlist/Browser panel.
// It never does I/O, resolves URLs, or allocates textures.
func (g *Game) Draw(screen *ebiten.Image) {
	if !g.hasSnap && g.ctrl != nil {
		g.snap = g.ctrl.Snapshot()
		g.hasSnap = true
	}
	if g.windowMinimized && g.hasDrawn && screen == g.lastScreen {
		return
	}
	bounds := screen.Bounds()
	cur := g.computeFrameState()
	if g.hasDrawn && screen == g.lastScreen && bounds == g.lastScreenBounds && cur == g.lastDrawnState {
		return
	}

	screen.Fill(color.RGBA{R: 0x0c, G: 0x0f, B: 0x14, A: 0xff})

	if g.view == nil {
		ebitenutil.DebugPrintAt(screen, "skin view not ready", 8, 8)
	} else {
		if g.shadeMain {
			g.drawMainShade(screen)
		} else {
			g.drawMainWindow(screen)
		}
		if g.showEQ {
			if g.shadeEQ {
				g.drawEQShade(screen, g.eqTop())
			} else {
				g.drawEQ(screen, g.eqTop())
			}
		}
	}

	if !g.hidePL {
		switch {
		case g.shadePL && g.view != nil:
			g.drawPlaylistShade(screen, g.plTop())
		case g.browserMode || g.view == nil:
			g.drawBrowser(screen)
		default:
			g.drawPlaylist(screen, g.plTop())
		}
	}

	if _, ok := g.activeToast(); ok {
		g.drawToast(screen)
	}
	if g.debug {
		g.drawDebug(screen)
	}

	g.lastScreen = screen
	g.lastScreenBounds = bounds
	g.lastDrawnState = cur
	g.hasDrawn = true
	g.drawCount++
}

func (g *Game) drawMainWindow(screen *ebiten.Image) {
	snap := g.snap
	g.drawSprite(screen, skin.MainBackground, image.Pt(0, 0))

	titleName := skin.TitlebarIdle
	if g.focusedPanel == panelMain && g.windowFocused {
		titleName = skin.TitlebarActive
	}
	g.drawSprite(screen, titleName, image.Pt(0, 0))

	if g.pointer.Active() == WidgetMainShade && g.pointer.Pressed() && g.view.HasSprite(skin.MainShadeActive) {
		g.drawSprite(screen, skin.MainShadeActive, MainShadeBounds.Min)
	} else if g.view.HasSprite(skin.MainShadeButton) {
		g.drawSprite(screen, skin.MainShadeButton, MainShadeBounds.Min)
	}

	if g.pointer.Active() == WidgetMainClose && g.pointer.Pressed() && g.view.HasSprite(skin.MainCloseActive) {
		g.drawSprite(screen, skin.MainCloseActive, MainCloseBounds.Min)
	} else if g.view.HasSprite(skin.MainCloseButton) {
		g.drawSprite(screen, skin.MainCloseButton, MainCloseBounds.Min)
	}

	if g.view.HasSprite(skin.MainClutterBar) {
		g.drawSprite(screen, skin.MainClutterBar, image.Pt(10, 22))
	}
	doublePressed := g.pointer.Active() == WidgetMainDoubleSize && g.pointer.Pressed()
	if store.SanitizeScale(g.scale) >= 2.0 || doublePressed {
		if g.view.HasSprite(skin.MainClutterDSelected) {
			g.drawSprite(screen, skin.MainClutterDSelected, MainDoubleSizeBounds.Min)
		} else {
			vector.DrawFilledRect(
				screen,
				float32(MainDoubleSizeBounds.Min.X),
				float32(MainDoubleSizeBounds.Min.Y),
				float32(MainDoubleSizeBounds.Dx()),
				float32(MainDoubleSizeBounds.Dy()),
				color.RGBA{R: 0x38, G: 0xc0, B: 0x70, A: 0x80},
				false,
			)
		}
	}

	// Play/pause/stop & working indicators.
	switch snap.State {
	case playback.StatePlaying, playback.StateResolving, playback.StateSeeking:
		g.drawSprite(screen, skin.MainPlayingIndicator, image.Pt(26, 28))
		if g.view.HasSprite(skin.MainWorkingIndicator) {
			g.drawSprite(screen, skin.MainWorkingIndicator, image.Pt(24, 28))
		}
	case playback.StatePaused:
		g.drawSprite(screen, skin.MainPausedIndicator, image.Pt(26, 28))
	default:
		g.drawSprite(screen, skin.MainStoppedIndicator, image.Pt(26, 28))
	}

	// Time display (blinks at ~1Hz when paused).
	blinkOff := (g.tick/30)%2 == 1
	drawTimeDisplay(screen, g.view, snap.Position, snap.Duration, snap.State, g.timeRemaining, blinkOff)

	// Spectrum / oscilloscope visualizer.
	g.drawVisualizer(screen)

	// Marquee text.
	msg := g.marqueeText(snap)
	drawMarqueeAt(screen, g.view, g.textFace, msg, g.marqueeScrollPx(msg))

	// Bitrate / sample rate + stereo/mono indicators.
	if snap.State != playback.StateIdle {
		drawBitmapString(screen, g.view, g.textFace, "128", image.Rect(111, 43, 126, 49), 0, color.RGBA{0x38, 0xc0, 0x70, 0xff})
		drawBitmapString(screen, g.view, g.textFace, "48", image.Rect(156, 43, 166, 49), 0, color.RGBA{0x38, 0xc0, 0x70, 0xff})
	}
	g.drawSprite(screen, skin.MainMono, image.Pt(212, 41))
	if snap.State == playback.StatePlaying || snap.State == playback.StatePaused || snap.State == playback.StateSeeking {
		g.drawSprite(screen, skin.MainStereoSelected, image.Pt(239, 41))
	} else {
		g.drawSprite(screen, skin.MainStereo, image.Pt(239, 41))
	}

	// Volume slider (107, 57).
	var opVol ebiten.DrawImageOptions
	opVol.Filter = ebiten.FilterNearest
	opVol.GeoM.Translate(float64(MainVolumeBounds.Min.X), float64(MainVolumeBounds.Min.Y))
	screen.DrawImage(g.view.VolumeFrame(snap.Volume), &opVol)
	volThumbX := MainVolumeBounds.Min.X + int(math.Round(clampUnit(snap.Volume)*float64(65-14)))
	g.drawOptionalThumb(screen, skin.MainVolumeThumb, skin.MainVolumeThumbSelected, g.dragSlider == WidgetMainVolume, image.Pt(volThumbX, MainVolumeBounds.Min.Y+1))

	// Balance slider (177, 57).
	var opBal ebiten.DrawImageOptions
	opBal.Filter = ebiten.FilterNearest
	opBal.GeoM.Translate(float64(MainBalanceBounds.Min.X), float64(MainBalanceBounds.Min.Y))
	screen.DrawImage(g.view.BalanceFrame(g.balance), &opBal)
	balRatio := (g.balance + 1.0) / 2.0
	balThumbX := MainBalanceBounds.Min.X + int(math.Round(clampUnit(balRatio)*float64(MainBalanceBounds.Dx()-14)))
	g.drawOptionalThumb(screen, skin.MainBalanceThumb, skin.MainBalanceThumbActive, g.dragSlider == WidgetMainBalance, image.Pt(balThumbX, MainBalanceBounds.Min.Y+1))

	// EQ / PL toggles.
	eqName := toggleSprite(
		skin.MainEQButton, skin.MainEQButtonDepressed,
		skin.MainEQButtonSelected, skin.MainEQButtonDepressedSelected,
		g.showEQ, g.pointer.Active() == WidgetMainEQ && g.pointer.Pressed(),
	)
	g.drawSprite(screen, eqName, MainEQToggleBounds.Min)

	plName := toggleSprite(
		skin.MainPlaylistButton, skin.MainPlaylistButtonDepressed,
		skin.MainPlaylistButtonSelected, skin.MainPlaylistButtonDepressedSelect,
		!g.hidePL, g.pointer.Active() == WidgetMainPL && g.pointer.Pressed(),
	)
	g.drawSprite(screen, plName, MainPLToggleBounds.Min)

	// Position / seek bar (16, 72).
	g.drawSprite(screen, skin.MainPositionBackground, MainPositionBounds.Min)
	if snap.State != playback.StateIdle && snap.Duration > 0 {
		frac := float64(snap.Position) / float64(snap.Duration)
		if g.dragSlider == WidgetMainPosition {
			frac = g.seekPreviewFrac
		}
		frac = clampUnit(frac)
		posX := MainPositionBounds.Min.X + int(math.Round(frac*float64(MainPositionBounds.Dx()-29)))
		g.drawOptionalThumb(screen, skin.MainPositionThumb, skin.MainPositionThumbSelected, g.dragSlider == WidgetMainPosition, image.Pt(posX, MainPositionBounds.Min.Y))
	}

	// Transport buttons + Eject.
	for _, p := range mainPlacements[2:] {
		name := g.spriteName(p.Sprite)
		g.drawSprite(screen, name, p.At)
	}

	// Shuffle & Repeat toggles.
	shufName := toggleSprite(
		skin.MainShuffleButton, skin.MainShuffleButtonDepressed,
		skin.MainShuffleButtonSelected, skin.MainShuffleButtonSelectedDepress,
		snap.Shuffle, g.pointer.Active() == WidgetMainShuffle && g.pointer.Pressed(),
	)
	g.drawSprite(screen, shufName, MainShuffleBounds.Min)

	repName := toggleSprite(
		skin.MainRepeatButton, skin.MainRepeatButtonDepressed,
		skin.MainRepeatButtonSelected, skin.MainRepeatButtonSelectedDepressed,
		snap.Repeat != playback.RepeatOff, g.pointer.Active() == WidgetMainRepeat && g.pointer.Pressed(),
	)
	g.drawSprite(screen, repName, MainRepeatBounds.Min)

	if g.pointer.Active() == WidgetMainSkin && g.pointer.Pressed() {
		vector.DrawFilledRect(
			screen,
			float32(MainSkinBounds.Min.X),
			float32(MainSkinBounds.Min.Y),
			float32(MainSkinBounds.Dx()),
			float32(MainSkinBounds.Dy()),
			color.RGBA{A: 0x48},
			false,
		)
	}
}

func (g *Game) drawMainShade(screen *ebiten.Image) {
	snap := g.snap
	bgName := skin.MainShadeBg
	if g.focusedPanel == panelMain && g.windowFocused {
		bgName = skin.MainShadeBgSelected
	}
	if g.view.HasSprite(bgName) {
		g.drawSprite(screen, bgName, image.Pt(0, 0))
	} else {
		titleName := skin.TitlebarIdle
		if g.focusedPanel == panelMain && g.windowFocused {
			titleName = skin.TitlebarActive
		}
		g.drawSprite(screen, titleName, image.Pt(0, 0))
	}

	// Shade time display (blinks at ~1Hz when paused).
	blinkOff := (g.tick/30)%2 == 1
	if clock := shadeClockText(snap.Position, snap.Duration, snap.State, g.timeRemaining, blinkOff); clock != "" {
		drawBitmapString(screen, g.view, g.textFace, clock, image.Rect(126, 4, 161, 10), 0, color.RGBA{0x38, 0xc0, 0x70, 0xff})
	}

	// Mini seek bar (226, 4, 17x7).
	if g.view.HasSprite(skin.MainShadePosBg) {
		g.drawSprite(screen, skin.MainShadePosBg, MainShadePosBounds.Min)
	}
	if snap.State != playback.StateIdle && snap.Duration > 0 {
		frac := float64(snap.Position) / float64(snap.Duration)
		if g.dragSlider == WidgetMainShadePos {
			frac = g.seekPreviewFrac
		}
		frac = clampUnit(frac)
		thumbX := MainShadePosBounds.Min.X + int(math.Round(frac*float64(MainShadePosBounds.Dx()-3)))
		thumbSprite := skin.MainShadePosThumb
		switch {
		case frac < 0.33 && g.view.HasSprite(skin.MainShadePosThumbL):
			thumbSprite = skin.MainShadePosThumbL
		case frac > 0.67 && g.view.HasSprite(skin.MainShadePosThumbR):
			thumbSprite = skin.MainShadePosThumbR
		}
		if g.view.HasSprite(thumbSprite) {
			g.drawSprite(screen, thumbSprite, image.Pt(thumbX, MainShadePosBounds.Min.Y))
		} else {
			vector.DrawFilledRect(screen, float32(thumbX), float32(MainShadePosBounds.Min.Y), 3, 7, color.RGBA{R: 0x38, G: 0xc0, B: 0x70, A: 0xff}, false)
		}
	}

	// Highlight pressed mini transport button.
	if g.pointer.Pressed() {
		var pressedRect image.Rectangle
		switch g.pointer.Active() {
		case WidgetMainShadePrev:
			pressedRect = MainShadePrevBounds
		case WidgetMainShadePlay:
			pressedRect = MainShadePlayBounds
		case WidgetMainShadePause:
			pressedRect = MainShadePauseBounds
		case WidgetMainShadeStop:
			pressedRect = MainShadeStopBounds
		case WidgetMainShadeNext:
			pressedRect = MainShadeNextBounds
		case WidgetMainShadeEject:
			pressedRect = MainShadeEjectBounds
		}
		if !pressedRect.Empty() {
			vector.DrawFilledRect(
				screen,
				float32(pressedRect.Min.X),
				float32(pressedRect.Min.Y),
				float32(pressedRect.Dx()),
				float32(pressedRect.Dy()),
				color.RGBA{A: 0x48},
				false,
			)
		}
	}

	shadePressed := g.pointer.Active() == WidgetMainShade && g.pointer.Pressed()
	if shadePressed && g.view.HasSprite(skin.MainShadeBtnDepressed) {
		g.drawSprite(screen, skin.MainShadeBtnDepressed, MainShadeBounds.Min)
	} else if !shadePressed && g.view.HasSprite(skin.MainShadeBtnSelected) {
		g.drawSprite(screen, skin.MainShadeBtnSelected, MainShadeBounds.Min)
	} else if shadePressed && g.view.HasSprite(skin.MainShadeActive) {
		g.drawSprite(screen, skin.MainShadeActive, MainShadeBounds.Min)
	} else if g.view.HasSprite(skin.MainShadeButton) {
		g.drawSprite(screen, skin.MainShadeButton, MainShadeBounds.Min)
	}

	if g.pointer.Active() == WidgetMainClose && g.pointer.Pressed() && g.view.HasSprite(skin.MainCloseActive) {
		g.drawSprite(screen, skin.MainCloseActive, MainCloseBounds.Min)
	} else if g.view.HasSprite(skin.MainCloseButton) {
		g.drawSprite(screen, skin.MainCloseButton, MainCloseBounds.Min)
	}
}

func shadeClockText(pos, dur time.Duration, state playback.State, remaining, blinkOff bool) string {
	if state == playback.StateIdle {
		return "--:--"
	}
	if state == playback.StatePaused && blinkOff {
		return ""
	}
	display := pos
	prefix := " "
	if remaining && dur > 0 {
		rem := dur - pos
		if rem < 0 {
			rem = 0
		}
		display = rem
		prefix = "-"
	}
	if display < 0 {
		display = 0
	}
	totalSecs := int(math.Floor(display.Seconds()))
	mins := (totalSecs / 60) % 100
	secs := totalSecs % 60
	return fmt.Sprintf("%s%02d:%02d", prefix, mins, secs)
}

func (g *Game) marqueeScrollPx(msg string) int {
	step := g.marqueeStep
	if step == 0 && g.tick > 0 {
		step = g.tick / marqueeStepFrames
	}
	return marqueeScrollPxForStep(msg, step)
}

func (g *Game) marqueeText(snap playback.Snapshot) string {
	if g.transientMsg != "" && g.currentTime().Before(g.transientUntil) {
		return g.transientMsg
	}
	if snap.Track.ID == g.cachedMarqueeID &&
		snap.Track.Title == g.cachedMarqueeTit &&
		snap.Track.Artist == g.cachedMarqueeArt &&
		snap.Duration == g.cachedMarqueeDur &&
		g.cachedMarqueeLine != "" {
		return g.cachedMarqueeLine
	}
	title := trackDisplayTitle(snap.Track)
	var line string
	if title == "" {
		line = "YTM-WMP CLASSIC PLAYER"
	} else {
		if snap.Track.Artist != "" && snap.Track.Title != "" {
			title = snap.Track.Artist + " - " + snap.Track.Title
		}
		if snap.Duration > 0 {
			line = fmt.Sprintf("%s (%s)", title, formatClock(snap.Duration))
		} else {
			line = title
		}
	}
	g.cachedMarqueeID = snap.Track.ID
	g.cachedMarqueeTit = snap.Track.Title
	g.cachedMarqueeArt = snap.Track.Artist
	g.cachedMarqueeDur = snap.Duration
	g.cachedMarqueeLine = line
	return line
}

func clampUnit(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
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
		g.saveEQNow()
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
		if g.plCacheImg != nil {
			g.plCacheImg.Deallocate()
			g.plCacheImg = nil
		}
		if g.eqCacheImg != nil {
			g.eqCacheImg.Deallocate()
			g.eqCacheImg = nil
		}
		if g.browserCacheImg != nil {
			g.browserCacheImg.Deallocate()
			g.browserCacheImg = nil
		}
		if g.view != nil {
			g.view.Deallocate()
			g.view = nil
		}
	})
}

func (g *Game) onClick(id string) {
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
	switch id {
	case WidgetMainShade:
		g.shadeMain = !g.shadeMain
		g.dragSlider = ""
		g.syncWindowSize()
		g.markConfigDirty()
		return
	case WidgetMainDoubleSize:
		g.toggleDoubleSize()
		return
	case WidgetMainClose:
		g.quitRequested = true
		return
	case WidgetMainTime:
		g.timeRemaining = !g.timeRemaining
		g.markConfigDirty()
		return
	case WidgetMainVis:
		g.cycleVisMode()
		return
	case WidgetMainEQ:
		g.showEQ = !g.showEQ
		g.syncWindowSize()
		g.markConfigDirty()
		return
	case WidgetMainPL:
		g.hidePL = !g.hidePL
		g.plMenu = plMenuNone
		g.syncWindowSize()
		g.markConfigDirty()
		return
	case WidgetMainSkin:
		g.clearError()
		g.openSkinPicker()
		return
	case WidgetMainShadeEject:
		g.focusSearch()
		return
	}

	if g.ctrl == nil {
		return
	}
	slog.Debug("ui button clicked", "widget", id)
	switch id {
	case WidgetPrevious, WidgetMainShadePrev:
		g.clearError()
		g.ctrl.Send(playback.Prev{})
	case WidgetPlay, WidgetMainShadePlay:
		g.clearError()
		g.ctrl.Send(playback.Play{})
	case WidgetPause, WidgetMainShadePause:
		g.ctrl.Send(playback.Pause{})
	case WidgetStop, WidgetMainShadeStop:
		g.clearError()
		g.ctrl.Send(playback.Stop{})
	case WidgetNext, WidgetMainShadeNext:
		g.clearError()
		g.ctrl.Send(playback.Next{})
	case WidgetMainShuffle:
		next := !g.snap.Shuffle
		g.ctrl.Send(playback.SetShuffle{Enabled: next})
		g.markConfigDirty()
		if next {
			g.setTransientStatus("SHUFFLE: ON")
		} else {
			g.setTransientStatus("SHUFFLE: OFF")
		}
	case WidgetMainRepeat:
		next := (g.snap.Repeat + 1) % 3
		g.ctrl.Send(playback.SetRepeat{Mode: next})
		g.markConfigDirty()
		g.setTransientStatus("REPEAT: " + strings.ToUpper(next.String()))
	}
}

func (g *Game) handleKeys() {
	if g.handleSettingsKeys() {
		return
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyF2) {
		if g.showSettings {
			g.showSettings = false
		} else {
			g.openSettings()
		}
		return
	}
	if !g.showArtModal && isPasteJustPressed() {
		if g.focusedPanel == panelPlaylist && !g.browserMode && !g.hidePL && !g.shadePL && !g.searchFocused {
			g.importM3UFromClipboard()
			return
		}
		g.pasteSearch()
		return
	}
	if !g.searchFocused && inpututil.IsKeyJustPressed(ebiten.KeySlash) {
		g.focusSearch()
		return
	}
	if g.searchFocused {
		g.handleSearchKeys()
		return
	}
	if isCtrlOrMetaPressed() && inpututil.IsKeyJustPressed(ebiten.KeyD) {
		g.toggleDoubleSize()
		return
	}
	if g.showArtModal && inpututil.IsKeyJustPressed(ebiten.KeyEscape) {
		g.showArtModal = false
		return
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyEscape) && g.dismissActiveToast() {
		return
	}
	if g.browserMode && !g.hidePL && inpututil.IsKeyJustPressed(ebiten.KeyEscape) {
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
		slog.Debug("ui key", "key", "space", "state", snap.State.String())
		switch snap.State {
		case playback.StatePlaying:
			g.ctrl.Send(playback.Pause{})
		case playback.StatePaused:
			g.ctrl.Send(playback.Resume{})
		default:
			g.clearError()
			g.ctrl.Send(playback.Play{})
		}
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyS) {
		slog.Debug("ui key", "key", "s")
		g.clearError()
		g.ctrl.Send(playback.Stop{})
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyZ) {
		slog.Debug("ui key", "key", "z")
		g.clearError()
		g.ctrl.Send(playback.Prev{})
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyB) {
		slog.Debug("ui key", "key", "b")
		g.clearError()
		g.ctrl.Send(playback.Next{})
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyLeft) {
		target := snap.Position - seekStep
		if target < 0 {
			target = 0
		}
		slog.Debug("ui key", "key", "left", "seek", target)
		g.ctrl.Send(playback.Seek{Position: target})
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyRight) {
		target := snap.Position + seekStep
		slog.Debug("ui key", "key", "right", "seek", target)
		g.ctrl.Send(playback.Seek{Position: target})
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyUp) {
		g.ctrl.Send(playback.SetVolume{Volume: snap.Volume + volumeStep})
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyDown) {
		g.ctrl.Send(playback.SetVolume{Volume: snap.Volume - volumeStep})
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyR) {
		next := (snap.Repeat + 1) % 3
		g.ctrl.Send(playback.SetRepeat{Mode: next})
		g.markConfigDirty()
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyH) {
		g.ctrl.Send(playback.SetShuffle{Enabled: !snap.Shuffle})
		g.markConfigDirty()
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyA) {
		g.ctrl.Send(playback.SetAutoplay{Enabled: !snap.Autoplay})
		g.markConfigDirty()
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyE) {
		g.showEQ = !g.showEQ
		g.syncWindowSize()
		g.markConfigDirty()
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyP) {
		g.hidePL = !g.hidePL
		g.syncWindowSize()
		g.markConfigDirty()
	}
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

func (g *Game) applyBalanceRatio(ratio float64) {
	bal := ratio*2.0 - 1.0
	if math.Abs(bal) < 0.06 {
		bal = 0
	}
	if math.Abs(g.balance-bal) > 0.005 {
		g.markConfigDirty()
	}
	g.balance = bal
	if bs, ok := g.sink.(interface{ SetBalance(float64) }); ok {
		bs.SetBalance(bal)
	}
	switch {
	case bal == 0:
		g.setTransientStatus("BALANCE: CENTER")
	case bal < 0:
		g.setTransientStatus(fmt.Sprintf("BALANCE: %d%% LEFT", int(math.Round(-bal*100))))
	default:
		g.setTransientStatus(fmt.Sprintf("BALANCE: %d%% RIGHT", int(math.Round(bal*100))))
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
		BrowserMode:   g.browserMode,
		TimeRemaining: g.timeRemaining,
		Windows: map[string]store.WindowState{
			store.WindowMain:     {Visible: true, Shaded: g.shadeMain},
			store.WindowEQ:       {Visible: g.showEQ, Shaded: g.shadeEQ},
			store.WindowPlaylist: {Visible: !g.hidePL, Shaded: g.shadePL},
		},
		Queue:      store.TrackRefsFromModel(snap.Queue),
		QueueIndex: snap.Index,
		Shuffle:    snap.Shuffle,
		Repeat:     snap.Repeat.String(),
		Autoplay:   snap.Autoplay,
		LastSearch: g.searchQuery,
		ToolPaths: store.ToolPaths{
			YTDLP:  g.ytdlpStatus.Configured,
			FFmpeg: g.ffmpegStatus.Configured,
		},
	}
	return store.Sanitize(cfg)
}

func (g *Game) openSkinPicker() {
	if g.skinPickActive {
		return
	}
	picker := g.skinPicker
	if picker == nil {
		picker = pickSkinFile
	}
	startDir := defaultSkinStartDir(g.skinPath)
	g.skinPickActive = true
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		path, err := picker(g.ctx, startDir)
		if g.ctx.Err() != nil {
			return
		}
		if err != nil {
			g.sendSkinLoad(skinLoadResult{err: err})
			return
		}
		path = strings.TrimSpace(path)
		if path == "" {
			g.sendSkinLoad(skinLoadResult{})
			return
		}
		loaded, err := skin.Open(path)
		if g.ctx.Err() != nil {
			return
		}
		g.sendSkinLoad(skinLoadResult{path: path, skin: loaded, err: err})
	}()
}

func (g *Game) sendSkinLoad(res skinLoadResult) {
	if g.skinLoadCh == nil {
		return
	}
	select {
	case g.skinLoadCh <- res:
	case <-g.ctx.Done():
	}
}

func (g *Game) drainSkinLoads() {
	if g.skinLoadCh == nil {
		return
	}
	for {
		select {
		case res := <-g.skinLoadCh:
			g.skinPickActive = false
			if res.err != nil {
				g.setError(res.err.Error())
				continue
			}
			if res.skin == nil {
				continue
			}
			if g.view != nil {
				g.view.Deallocate()
			}
			g.skin = res.skin
			g.skinPath = res.path
			g.skinName = filepath.Base(res.path)
			g.view = skinview.New(res.skin)
			g.invalidatePanelCaches()
			g.clearError()
			g.markConfigDirty()
			g.setTransientStatus("SKIN: " + strings.ToUpper(g.skinName))
			g.pushToast(toastInfo, "Skin: "+g.skinName, defaultInfoToastTTL)
			slog.Info("skin reloaded", "path", res.path, "sheets", res.skin.SheetNames())
		default:
			return
		}
	}
}

func (g *Game) toggleDebug() {
	g.debug = !g.debug
}

func (g *Game) spriteName(name string) string {
	switch name {
	case skin.TitlebarActive:
		if g.focusedPanel != panelMain || !g.windowFocused {
			return skin.TitlebarIdle
		}
	case skin.PreviousButton:
		if g.pointer.Active() == WidgetPrevious && g.pointer.Pressed() {
			return skin.PreviousButtonActive
		}
	case skin.PlayButton:
		if g.pointer.Active() == WidgetPlay && g.pointer.Pressed() {
			return skin.PlayButtonActive
		}
	case skin.PauseButton:
		if g.pointer.Active() == WidgetPause && g.pointer.Pressed() {
			return skin.PauseButtonActive
		}
	case skin.StopButton:
		if g.pointer.Active() == WidgetStop && g.pointer.Pressed() {
			return skin.StopButtonActive
		}
	case skin.NextButton:
		if g.pointer.Active() == WidgetNext && g.pointer.Pressed() {
			return skin.NextButtonActive
		}
	case skin.EjectButton:
		if g.pointer.Active() == WidgetEject && g.pointer.Pressed() {
			return skin.EjectButtonActive
		}
	}
	return name
}

func (g *Game) invalidatePanelCaches() {
	g.visDirty = true
	g.visTickCountdown = 0
	g.resetVisRowCache()
	g.plCacheValid = false
	g.eqCacheValid = false
	g.browserCacheValid = false
}

func (g *Game) drawSprite(dst *ebiten.Image, name string, at image.Point) {
	img := g.view.Sprite(name)
	var op ebiten.DrawImageOptions
	op.Filter = ebiten.FilterNearest
	op.GeoM.Translate(float64(at.X), float64(at.Y))
	dst.DrawImage(img, &op)

	if g.view.Missing(name) {
		// A silent skip makes coordinate bugs nearly impossible to find.
		ebitenutil.DebugPrintAt(dst, name, at.X+1, at.Y+1)
	}
}

// drawOptionalThumb draws an active or normal slider thumb when present in the
// skin; classic skins that omit slider thumbs rely on the animated track alone.
func (g *Game) drawOptionalThumb(dst *ebiten.Image, normal, active string, isActive bool, at image.Point) {
	if isActive && g.view.HasSprite(active) {
		g.drawSprite(dst, active, at)
		return
	}
	if g.view.HasSprite(normal) {
		g.drawSprite(dst, normal, at)
	}
}

func (g *Game) drawDebug(screen *ebiten.Image) {
	cyan := color.RGBA{R: 0x00, G: 0xff, B: 0xff, A: 0xff}
	magenta := color.RGBA{R: 0xff, G: 0x00, B: 0xff, A: 0xff}

	if g.shadeMain {
		vector.StrokeRect(screen, 0.5, 0.5, MainWindowWidth-1, ShadeWindowHeight-1, 1, cyan, false)
	} else {
		for _, p := range mainPlacements {
			name := g.spriteName(p.Sprite)
			def, ok := skin.Definition(name)
			if !ok {
				continue
			}
			width, height := def.Src.Dx(), def.Src.Dy()
			vector.StrokeRect(screen, float32(p.At.X)+0.5, float32(p.At.Y)+0.5, float32(width), float32(height), 1, cyan, false)
		}
	}
	for _, widget := range g.activeWidgets() {
		b := widget.Bounds
		vector.StrokeRect(screen, float32(b.Min.X)+0.5, float32(b.Min.Y)+0.5, float32(b.Dx()), float32(b.Dy()), 1, magenta, false)
	}

	snap := g.snap
	missingCount := 0
	if g.view != nil {
		missingCount = len(g.view.MissingNames())
	}

	// Keep the report to six short lines: the built-in debug font does not
	// wrap, and the window is only 275 logical pixels wide.
	var report strings.Builder
	fmt.Fprintf(&report, "FPS %.0f TPS %.0f state=%s eq=%v pl=%v\n", ebiten.ActualFPS(), ebiten.ActualTPS(), snap.State, g.showEQ, !g.hidePL)
	fmt.Fprintf(&report, "q=%d/%d pos=%s/%s vol=%.0f%%\n", snap.Index+1, len(snap.Queue), snap.Position.Round(time.Second), snap.Duration.Round(time.Second), snap.Volume*100)
	fmt.Fprintf(&report, "shuf=%v rep=%s auto=%v id=%s\n", snap.Shuffle, snap.Repeat, snap.Autoplay, snap.Track.ID)
	fmt.Fprintf(&report, "skin=%s miss=%d\n", truncateRunes(g.skinName, 18), missingCount)
	fmt.Fprintf(&report, "hot=%q active=%q cur=%v\n", g.pointer.Hot(), g.pointer.Active(), g.pointer.Position())

	lines := wrapText(report.String(), 43)
	if len(lines) > 6 {
		lines = lines[:6]
	}
	height := float32(10 + len(lines)*14)
	vector.DrawFilledRect(screen, 3, 3, 269, height, color.RGBA{A: 0xe0}, false)
	for i, line := range lines {
		ebitenutil.DebugPrintAt(screen, line, 5, 5+i*14)
	}
}

func wrapText(text string, limit int) []string {
	if limit <= 0 {
		limit = 1
	}

	var lines []string
	for _, paragraph := range strings.Split(text, "\n") {
		if paragraph == "" {
			lines = append(lines, "")
			continue
		}
		var line []rune
		for _, r := range paragraph {
			if len(line) == limit {
				lines = append(lines, string(line))
				line = line[:0]
			}
			line = append(line, r)
		}
		if len(line) > 0 {
			lines = append(lines, string(line))
		}
	}
	return lines
}
