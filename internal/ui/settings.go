package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/vector"

	"github.com/rroy-ar/ytm-wmp/internal/playback"
	"github.com/rroy-ar/ytm-wmp/internal/skin"
	"github.com/rroy-ar/ytm-wmp/internal/store"
	"github.com/rroy-ar/ytm-wmp/internal/ui/skinview"
)

// ToolStatus reports startup or re-checked external dependency state.
type ToolStatus struct {
	Name         string
	Configured   string
	ResolvedPath string
	Version      string
	OK           bool
	Error        string
	Hint         string
}

// ToolCheckFunc verifies a named tool (yt-dlp or ffmpeg) at overridePath or PATH.
type ToolCheckFunc func(ctx context.Context, name, overridePath string) ToolStatus

// ArtworkAdmin exposes runtime artwork disk cache inspection and management.
type ArtworkAdmin interface {
	CacheDir() string
	SetCacheDir(dir string)
	DiskStats() (files int, totalBytes int64, err error)
	PruneDisk(maxBytes int64) error
	ClearDisk() error
}

var (
	bufferPresetsMs = []int{0, 100, 200, 350, 500}
	cacheMaxPresets = []int{64, 128, 256, 512, 0}
)

type settingsEditTarget int

const (
	editTargetNone settingsEditTarget = iota
	editTargetCacheDir
	editTargetYTDLP
	editTargetFFmpeg
)

type cacheStatsResult struct {
	files int
	bytes int64
	msg   string
}

type settingsState struct {
	defaultSkinPath string
	defaultSkinFS   fs.FS
	configPath      string
	scale           float64
	bufferMs        int
	cacheDir        string
	cacheMaxMB      int
	cacheFiles      int
	cacheBytes      int64
	cacheStatsCh    chan cacheStatsResult

	ytdlpStatus      ToolStatus
	ffmpegStatus     ToolStatus
	toolChecker      ToolCheckFunc
	toolCheckCh      chan ToolStatus
	toolCheckPending int
	toolApplier      func(ytdlpPath, ffmpegPath string)

	bufferApplier func(time.Duration)

	editTarget settingsEditTarget
	editField  textField
}

func (g *Game) initSettings() {
	g.scale = store.SanitizeScale(g.scale)
	if g.cacheMaxMB == 0 && g.configPath == "" {
		g.cacheMaxMB = 256
	}
	if g.cacheDir == "" {
		if admin, ok := g.art.(ArtworkAdmin); ok {
			g.cacheDir = admin.CacheDir()
		}
	}
	if g.ytdlpStatus.Name == "" {
		g.ytdlpStatus = ToolStatus{Name: "yt-dlp", OK: true}
	}
	if g.ffmpegStatus.Name == "" {
		g.ffmpegStatus = ToolStatus{Name: "ffmpeg", OK: true}
	}
	g.cacheStatsCh = make(chan cacheStatsResult, 4)
	g.toolCheckCh = make(chan ToolStatus, 4)
	g.refreshCacheStatsAsync("")
	g.syncDependencyToasts()
}

func (g *Game) openSettings() {
	g.queueDrag.clear()
	g.plDrag.clear()
	g.panels[panelPlaylist] = panelSlot{visible: true, shaded: false}
	g.bottom = bottomSettings
	g.modal = modalNone
	g.plMenu = plMenuNone
	g.focusedPanel = panelPlaylist
	g.blurSearch()
	g.syncWindowSize()
	g.refreshCacheStatsAsync("")
}

func (g *Game) syncDependencyToasts() {
	var missing []string
	if !g.ytdlpStatus.OK {
		missing = append(missing, "yt-dlp")
	}
	if !g.ffmpegStatus.OK {
		missing = append(missing, "ffmpeg")
	}
	if len(missing) == 0 {
		g.clearToastSource("deps")
		return
	}
	msg := fmt.Sprintf("Missing tool: %s. Configure path in Settings or install on PATH.", strings.Join(missing, ", "))
	g.pushActionToast("deps", toastError, msg, "SETTINGS", "open_settings", 0)
}

func (g *Game) toolChecking() bool {
	return g.toolCheckPending > 0
}

func (g *Game) runCacheOpAsync(toastMsg string, fn func(ArtworkAdmin) bool) {
	admin, ok := g.art.(ArtworkAdmin)
	if !ok || g.cacheStatsCh == nil {
		return
	}
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		msg := ""
		if fn == nil || fn(admin) {
			msg = toastMsg
		}
		files, bytes, _ := admin.DiskStats()
		select {
		case g.cacheStatsCh <- cacheStatsResult{files: files, bytes: bytes, msg: msg}:
		case <-g.ctx.Done():
		}
	}()
}

func (g *Game) refreshCacheStatsAsync(toastMsg string) {
	g.runCacheOpAsync(toastMsg, nil)
}

func (g *Game) drainSettingsResults() {
	if g.cacheStatsCh != nil {
		for {
			select {
			case res := <-g.cacheStatsCh:
				g.cacheFiles = res.files
				g.cacheBytes = res.bytes
				if res.msg != "" {
					g.pushToast(toastInfo, res.msg, defaultInfoToastTTL)
				}
			default:
				goto checkTools
			}
		}
	}
checkTools:
	if g.toolCheckCh != nil {
		for {
			select {
			case st := <-g.toolCheckCh:
				switch st.Name {
				case "yt-dlp":
					g.ytdlpStatus = st
				case "ffmpeg":
					g.ffmpegStatus = st
				}
				if g.toolCheckPending > 0 {
					g.toolCheckPending--
				}
				g.applyToolPaths()
				g.syncDependencyToasts()
				if st.OK {
					g.pushToast(toastInfo, fmt.Sprintf("%s ready (%s)", st.Name, st.Version), defaultInfoToastTTL)
				} else {
					g.pushActionToast("deps", toastError, st.Error, "SETTINGS", "open_settings", 0)
				}
			default:
				return
			}
		}
	}
}

func (g *Game) applyToolPaths() {
	if g.toolApplier == nil {
		return
	}
	yt := g.ytdlpStatus.ResolvedPath
	if yt == "" {
		yt = g.ytdlpStatus.Configured
	}
	ff := g.ffmpegStatus.ResolvedPath
	if ff == "" {
		ff = g.ffmpegStatus.Configured
	}
	g.toolApplier(yt, ff)
}

func (g *Game) startToolCheckAsync(name, overridePath string) {
	if g.toolChecker == nil || g.toolCheckCh == nil {
		return
	}
	g.toolCheckPending++
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		st := g.toolChecker(g.ctx, name, overridePath)
		st.Configured = overridePath
		select {
		case g.toolCheckCh <- st:
		case <-g.ctx.Done():
		}
	}()
}

func (g *Game) recheckAllTools() {
	if g.toolChecker == nil {
		return
	}
	g.startToolCheckAsync("yt-dlp", g.ytdlpStatus.Configured)
	g.startToolCheckAsync("ffmpeg", g.ffmpegStatus.Configured)
}

// ScaledWindowSize computes the pixel window dimensions for the given canvas
// size and UI scale factor.
func ScaledWindowSize(canvasW, canvasH int, scale float64) (int, int) {
	s := store.SanitizeScale(scale)
	return int(math.Round(float64(canvasW) * s)), int(math.Round(float64(canvasH) * s))
}

func formatScaleLabel(scale float64) string {
	tenths := int(math.Round(store.SanitizeScale(scale) * 10))
	if tenths%10 == 0 {
		return fmt.Sprintf("%dX", tenths/10)
	}
	return fmt.Sprintf("%.2fX", float64(tenths)/10.0)
}

func (g *Game) toggleDoubleSize() {
	if store.SanitizeScale(g.scale) >= 2.0 {
		g.setScale(1.0)
		g.setTransientStatus("DOUBLE SIZE: OFF")
		return
	}
	g.setScale(2.0)
	g.setTransientStatus("DOUBLE SIZE: ON")
}

func (g *Game) cycleScale() {
	tenths := int(math.Round(store.SanitizeScale(g.scale) * 10))
	tenths++
	if tenths > 20 {
		tenths = 10
	}
	g.setScale(float64(tenths) / 10.0)
}

func (g *Game) setScale(scale float64) {
	scale = store.SanitizeScale(scale)
	if g.scale == scale {
		return
	}
	g.scale = scale
	if g.windowResizer != nil {
		w, h := ScaledWindowSize(WindowWidth, g.canvasHeight(), g.scale)
		g.windowResizer(w, h)
	}
	g.markConfigDirty()
	g.pushToast(toastInfo, "Display scale: "+formatScaleLabel(g.scale), defaultInfoToastTTL)
}

func cycleIntPreset(cur int, presets []int) int {
	for i, v := range presets {
		if v == cur {
			return presets[(i+1)%len(presets)]
		}
	}
	return presets[0]
}

func (g *Game) cycleBufferMs() {
	g.bufferMs = cycleIntPreset(g.bufferMs, bufferPresetsMs)
	if g.bufferApplier != nil {
		g.bufferApplier(time.Duration(g.bufferMs) * time.Millisecond)
	}
	g.markConfigDirty()
	if g.bufferMs == 0 {
		g.pushToast(toastInfo, "Audio buffer: Default", defaultInfoToastTTL)
	} else {
		g.pushToast(toastInfo, fmt.Sprintf("Audio buffer: %dms", g.bufferMs), defaultInfoToastTTL)
	}
}

func (g *Game) toggleGapless() {
	t := g.snap.Transitions
	t.Gapless = !t.Gapless
	g.setTransitions(t)
}

// stepCrossfade changes the crossfade by whole seconds. Choosing a longer one
// also turns gapless on, which it depends on.
func (g *Game) stepCrossfade(delta time.Duration) {
	t := g.snap.Transitions
	t.Crossfade = min(max(t.Crossfade+delta, 0), playback.MaxCrossfade)
	if delta > 0 {
		t.Gapless = true
	}
	g.setTransitions(t)
}

func (g *Game) setTransitions(t playback.Transitions) {
	if g.ctrl == nil || t == g.snap.Transitions {
		return
	}
	g.ctrl.Send(playback.SetTransitions{Transitions: t})
	g.markConfigDirty()
}

func crossfadeLabel(t playback.Transitions) string {
	if t.Crossfade == 0 {
		return "CROSSFADE: OFF"
	}
	return fmt.Sprintf("CROSSFADE: %ds", t.Crossfade/time.Second)
}

func (g *Game) cycleCacheMaxMB() {
	g.cacheMaxMB = cycleIntPreset(g.cacheMaxMB, cacheMaxPresets)
	g.markConfigDirty()
}

func (g *Game) pruneArtworkCacheAsync() {
	maxBytes := int64(g.cacheMaxMB) * 1024 * 1024
	if maxBytes <= 0 {
		g.pushToast(toastInfo, "Cache cap is unlimited", defaultInfoToastTTL)
		return
	}
	g.runCacheOpAsync("Artwork cache pruned", func(admin ArtworkAdmin) bool {
		_ = admin.PruneDisk(maxBytes)
		return true
	})
}

func (g *Game) clearArtworkCacheAsync() {
	g.runCacheOpAsync("Artwork cache cleared", func(admin ArtworkAdmin) bool {
		_ = admin.ClearDisk()
		return true
	})
}

func (g *Game) resetToDevSkin() {
	var (
		loaded   *skin.Skin
		err      error
		usedPath string
		usedName string
	)
	if g.defaultSkinPath != "" {
		loaded, err = skin.Open(g.defaultSkinPath)
		if err == nil {
			usedPath = g.defaultSkinPath
			usedName = filepath.Base(usedPath)
		}
	}
	if loaded == nil && g.defaultSkinFS != nil {
		loaded, err = skin.OpenFS(g.defaultSkinFS)
		if err == nil {
			usedPath = ""
			usedName = "dev-skin"
		}
	}
	if loaded == nil && g.defaultSkinPath == "" {
		fallback := filepath.Join("assets", "dev-skin")
		loaded, err = skin.Open(fallback)
		if err == nil {
			usedPath = fallback
			usedName = filepath.Base(fallback)
		}
	}
	if err != nil {
		g.setError(err.Error())
		return
	}
	if g.view != nil {
		g.view.Deallocate()
	}
	g.skin = loaded
	g.skinPath = usedPath
	g.skinName = usedName
	g.view = skinview.New(loaded)
	g.invalidatePanelCaches()
	g.clearError()
	g.markConfigDirty()
	g.setTransientStatus("SKIN: " + strings.ToUpper(g.skinName))
	g.pushToast(toastInfo, "Restored default dev skin", defaultInfoToastTTL)
}

func (g *Game) startSettingsEdit(target settingsEditTarget, initial string) {
	g.editTarget = target
	g.editField.SetText(initial)
}

func (g *Game) applySettingsEdit() {
	val := strings.TrimSpace(g.editField.Text())
	switch g.editTarget {
	case editTargetCacheDir:
		g.cacheDir = val
		if admin, ok := g.art.(ArtworkAdmin); ok {
			admin.SetCacheDir(val)
		}
		g.markConfigDirty()
		g.refreshCacheStatsAsync("Updated artwork cache dir")
	case editTargetYTDLP:
		g.ytdlpStatus.Configured = val
		g.markConfigDirty()
		g.startToolCheckAsync("yt-dlp", val)
	case editTargetFFmpeg:
		g.ffmpegStatus.Configured = val
		g.markConfigDirty()
		g.startToolCheckAsync("ffmpeg", val)
	}
	g.editTarget = editTargetNone
}

func (g *Game) pasteSettingsEdit() {
	if g.clipboard == nil {
		return
	}
	raw, err := g.clipboard(g.ctx)
	if err != nil {
		return
	}
	clean := sanitizePasteText(raw)
	if clean != "" {
		g.editField.SetText(clean)
	}
}

func (g *Game) handleSettingsKeys() bool {
	if !g.inSettings() || g.editTarget == editTargetNone {
		return false
	}
	g.editField.HandleKeys(textKeyCallbacks{
		OnCancel: func() {
			g.editField.ConfirmIME()
			g.editTarget = editTargetNone
		},
		OnSubmit: g.applySettingsEdit,
		OnPaste:  g.pasteSettingsEdit,
	})
	return true
}

func appendSettingsWidgets(dst []Widget, dy int, editing bool) []Widget {
	dst = append(dst,
		Widget{ID: WidgetSettingsSkinPick, Bounds: offsetRect(SettingsSkinPickBounds, dy)},
		Widget{ID: WidgetSettingsSkinDev, Bounds: offsetRect(SettingsSkinDevBounds, dy)},
		Widget{ID: WidgetSettingsScale, Bounds: offsetRect(SettingsScaleBounds, dy)},
		Widget{ID: WidgetSettingsBuffer, Bounds: offsetRect(SettingsBufferBounds, dy)},
		Widget{ID: WidgetSettingsGapless, Bounds: offsetRect(SettingsGaplessBounds, dy)},
		Widget{ID: WidgetSettingsFadeDown, Bounds: offsetRect(SettingsCrossfadeDownBounds, dy)},
		Widget{ID: WidgetSettingsFadeUp, Bounds: offsetRect(SettingsCrossfadeUpBounds, dy)},
		Widget{ID: WidgetSettingsCacheEdit, Bounds: offsetRect(SettingsCacheEditBounds, dy)},
		Widget{ID: WidgetSettingsCacheMax, Bounds: offsetRect(SettingsCacheMaxBounds, dy)},
		Widget{ID: WidgetSettingsCachePrune, Bounds: offsetRect(SettingsCachePruneBounds, dy)},
		Widget{ID: WidgetSettingsCacheClear, Bounds: offsetRect(SettingsCacheClearBounds, dy)},
		Widget{ID: WidgetSettingsYTDLPEdit, Bounds: offsetRect(SettingsYTDLPEditBounds, dy)},
		Widget{ID: WidgetSettingsYTDLPClr, Bounds: offsetRect(SettingsYTDLPClrBounds, dy)},
		Widget{ID: WidgetSettingsFFmpegEdit, Bounds: offsetRect(SettingsFFmpegEditBounds, dy)},
		Widget{ID: WidgetSettingsFFmpegClr, Bounds: offsetRect(SettingsFFmpegClrBounds, dy)},
		Widget{ID: WidgetSettingsRecheck, Bounds: offsetRect(SettingsRecheckBounds, dy)},
		Widget{ID: WidgetSettingsClose, Bounds: offsetRect(SettingsCloseBounds, dy)},
	)
	if editing {
		dst = append(dst,
			Widget{ID: WidgetSettingsInlineInput, Bounds: offsetRect(SettingsInlineInputBounds, dy)},
			Widget{ID: WidgetSettingsInlineApply, Bounds: offsetRect(SettingsInlineApplyBounds, dy)},
			Widget{ID: WidgetSettingsInlinePaste, Bounds: offsetRect(SettingsInlinePasteBounds, dy)},
			Widget{ID: WidgetSettingsInlineCancel, Bounds: offsetRect(SettingsInlineCancelBounds, dy)},
		)
	}
	return dst
}

func settingsWidgetsAt(dy int, editing bool) []Widget {
	return appendSettingsWidgets(make([]Widget, 0, 21), dy, editing)
}

func (g *Game) onSettingsClick(id string) bool {
	switch id {
	case WidgetSettingsSkinPick:
		g.clearError()
		g.openSkinPicker()
		return true
	case WidgetSettingsSkinDev:
		g.resetToDevSkin()
		return true
	case WidgetSettingsScale:
		g.cycleScale()
		return true
	case WidgetSettingsBuffer:
		g.cycleBufferMs()
		return true
	case WidgetSettingsGapless:
		g.toggleGapless()
		return true
	case WidgetSettingsFadeDown:
		g.stepCrossfade(-time.Second)
		return true
	case WidgetSettingsFadeUp:
		g.stepCrossfade(time.Second)
		return true
	case WidgetSettingsCacheEdit:
		g.startSettingsEdit(editTargetCacheDir, g.cacheDir)
		return true
	case WidgetSettingsCacheMax:
		g.cycleCacheMaxMB()
		return true
	case WidgetSettingsCachePrune:
		g.pruneArtworkCacheAsync()
		return true
	case WidgetSettingsCacheClear:
		g.clearArtworkCacheAsync()
		return true
	case WidgetSettingsYTDLPEdit:
		g.startSettingsEdit(editTargetYTDLP, g.ytdlpStatus.Configured)
		return true
	case WidgetSettingsYTDLPClr:
		g.ytdlpStatus.Configured = ""
		g.markConfigDirty()
		g.startToolCheckAsync("yt-dlp", "")
		return true
	case WidgetSettingsFFmpegEdit:
		g.startSettingsEdit(editTargetFFmpeg, g.ffmpegStatus.Configured)
		return true
	case WidgetSettingsFFmpegClr:
		g.ffmpegStatus.Configured = ""
		g.markConfigDirty()
		g.startToolCheckAsync("ffmpeg", "")
		return true
	case WidgetSettingsInlineApply:
		g.applySettingsEdit()
		return true
	case WidgetSettingsInlinePaste:
		g.pasteSettingsEdit()
		return true
	case WidgetSettingsInlineCancel:
		g.editTarget = editTargetNone
		return true
	case WidgetSettingsRecheck:
		g.recheckAllTools()
		return true
	case WidgetSettingsClose:
		g.bottom = bottomBrowser
		g.editTarget = editTargetNone
		return true
	}
	return false
}

func (g *Game) drawSettings(screen *ebiten.Image, topY int) {
	// 1. Skin section.
	vector.DrawFilledRect(screen, 4, float32(14+topY), 267, 32, colSurfaceBg, false)
	skinLabel := g.skinName
	if skinLabel == "" {
		skinLabel = "dev-skin"
	}
	ebitenutil.DebugPrintAt(screen, "SKIN: "+truncateRunes(skinLabel, 22), 8, 16+topY)
	ebitenutil.DebugPrintAt(screen, truncateRunes(g.skinPath, 42), 8, 30+topY)
	g.drawButtonRect(screen, offsetRect(SettingsSkinPickBounds, topY), WidgetSettingsSkinPick, "PICK")
	g.drawButtonRect(screen, offsetRect(SettingsSkinDevBounds, topY), WidgetSettingsSkinDev, "DEV")

	// 2. Scale & Audio Buffer.
	scaleLabel := "SCALE: " + formatScaleLabel(g.scale)
	g.drawToggleButtonRect(screen, offsetRect(SettingsScaleBounds, topY), WidgetSettingsScale, scaleLabel, g.scale > 1.0)
	bufLabel := "BUFFER: DEFAULT"
	if g.bufferMs > 0 {
		bufLabel = fmt.Sprintf("BUFFER: %dms", g.bufferMs)
	}
	g.drawToggleButtonRect(screen, offsetRect(SettingsBufferBounds, topY), WidgetSettingsBuffer, bufLabel, g.bufferMs > 0)

	// 3. Track transitions.
	trans := g.snap.Transitions
	gaplessLabel := "GAPLESS: OFF"
	if trans.Gapless {
		gaplessLabel = "GAPLESS: ON"
	}
	g.drawToggleButtonRect(screen, offsetRect(SettingsGaplessBounds, topY), WidgetSettingsGapless, gaplessLabel, trans.Gapless)
	down, up := offsetRect(SettingsCrossfadeDownBounds, topY), offsetRect(SettingsCrossfadeUpBounds, topY)
	fadeRect := image.Rect(down.Max.X+1, down.Min.Y, up.Min.X-1, down.Max.Y)
	g.drawButtonRect(screen, down, WidgetSettingsFadeDown, "-")
	g.drawToggleButtonRect(screen, fadeRect, "", crossfadeLabel(trans), trans.Gapless && trans.Crossfade > 0)
	g.drawButtonRect(screen, up, WidgetSettingsFadeUp, "+")

	// 4. Artwork Cache.
	vector.DrawFilledRect(screen, 4, float32(86+topY), 267, 51, colSurfaceBg, false)
	dirText := g.cacheDir
	if dirText == "" {
		dirText = "(disabled)"
	}
	ebitenutil.DebugPrintAt(screen, "CACHE: "+truncateRunes(dirText, 27), 8, 88+topY)
	usedMB := float64(g.cacheBytes) / (1024 * 1024)
	ebitenutil.DebugPrintAt(screen, fmt.Sprintf("USED: %d files (%.1f MB)", g.cacheFiles, usedMB), 8, 102+topY)
	g.drawButtonRect(screen, offsetRect(SettingsCacheEditBounds, topY), WidgetSettingsCacheEdit, "EDIT")
	maxLabel := "MAX: UNLIM"
	if g.cacheMaxMB > 0 {
		maxLabel = fmt.Sprintf("MAX: %dMB", g.cacheMaxMB)
	}
	g.drawButtonRect(screen, offsetRect(SettingsCacheMaxBounds, topY), WidgetSettingsCacheMax, maxLabel)
	g.drawButtonRect(screen, offsetRect(SettingsCachePruneBounds, topY), WidgetSettingsCachePrune, "PRUNE")
	g.drawButtonRect(screen, offsetRect(SettingsCacheClearBounds, topY), WidgetSettingsCacheClear, "CLEAR")

	// 5. Dependencies (yt-dlp & ffmpeg).
	g.drawToolStatusRow(screen, 138+topY, g.ytdlpStatus, offsetRect(SettingsYTDLPEditBounds, topY), WidgetSettingsYTDLPEdit, offsetRect(SettingsYTDLPClrBounds, topY), WidgetSettingsYTDLPClr)
	g.drawToolStatusRow(screen, 175+topY, g.ffmpegStatus, offsetRect(SettingsFFmpegEditBounds, topY), WidgetSettingsFFmpegEdit, offsetRect(SettingsFFmpegClrBounds, topY), WidgetSettingsFFmpegClr)

	// Inline path editor overlay when editing cache/yt-dlp/ffmpeg.
	if g.editTarget != editTargetNone {
		inRect := offsetRect(SettingsInlineInputBounds, topY)
		vector.DrawFilledRect(screen, 4, float32(inRect.Min.Y-2), 267, 21, colHeaderBg, false)
		g.editField.Draw(screen, inRect, true, "", 24, (g.tick/20)%2 == 0)
		g.drawButtonRect(screen, offsetRect(SettingsInlineApplyBounds, topY), WidgetSettingsInlineApply, "OK")
		g.drawButtonRect(screen, offsetRect(SettingsInlinePasteBounds, topY), WidgetSettingsInlinePaste, "PST")
		g.drawButtonRect(screen, offsetRect(SettingsInlineCancelBounds, topY), WidgetSettingsInlineCancel, "ESC")
	}

	// 6. Bottom actions.
	recheckLabel := "RECHECK TOOLS"
	if g.toolChecking() {
		recheckLabel = "CHECKING..."
	}
	g.drawButtonRect(screen, offsetRect(SettingsRecheckBounds, topY), WidgetSettingsRecheck, recheckLabel)
	g.drawButtonRect(screen, offsetRect(SettingsCloseBounds, topY), WidgetSettingsClose, "DONE")
}

func (g *Game) drawToolStatusRow(screen *ebiten.Image, y int, st ToolStatus, editRect image.Rectangle, editID string, clrRect image.Rectangle, clrID string) {
	vector.DrawFilledRect(screen, 4, float32(y), 267, 35, colSurfaceBg, false)
	accent := colFocusBorder
	statusText := "OK"
	if st.Version != "" {
		statusText = "OK " + truncateRunes(st.Version, 16)
	}
	if !st.OK {
		accent = color.RGBA{R: 0xff, G: 0x70, B: 0x70, A: 0xff}
		statusText = "MISSING"
	}
	vector.DrawFilledRect(screen, 4, float32(y), 2, 35, accent, false)
	ebitenutil.DebugPrintAt(screen, fmt.Sprintf("%s: %s", st.Name, statusText), 9, y+1)

	pathInfo := st.Configured
	if pathInfo == "" {
		pathInfo = st.ResolvedPath
	}
	if pathInfo == "" {
		if st.Hint != "" {
			pathInfo = st.Hint
		} else {
			pathInfo = "(PATH lookup)"
		}
	}
	ebitenutil.DebugPrintAt(screen, truncateRunes(pathInfo, 42), 9, y+16)
	g.drawButtonRect(screen, editRect, editID, "EDIT")
	g.drawButtonRect(screen, clrRect, clrID, "CLR")
}
