package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/vector"

	"github.com/rroy-ar/ytm-wmp/internal/playback"
	"github.com/rroy-ar/ytm-wmp/internal/skin"
	"github.com/rroy-ar/ytm-wmp/internal/store"
)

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

func (g *Game) drawMainWindow(screen *ebiten.Image) {
	snap := g.snap
	g.drawSprite(screen, skin.MainBackground, image.Pt(0, 0))

	titleName := skin.TitlebarIdle
	if g.focusedPanel == panelMain && g.windowFocused {
		titleName = skin.TitlebarActive
	}
	g.drawSprite(screen, titleName, image.Pt(0, 0))

	g.drawMinimizeButton(screen)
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

	g.drawClutterBar(screen)
	g.drawPlayPauseIndicator(screen, snap.State)

	// Time display (blinks at ~1Hz when paused).
	blinkOff := (g.tick/30)%2 == 1
	drawTimeDisplay(screen, g.view, snap.Position, snap.Duration, snap.State, g.timeRemaining, blinkOff)

	// Spectrum / oscilloscope visualizer.
	g.drawVisualizer(screen)

	// Marquee text.
	msg := g.marqueeText(snap)
	drawMarqueeAt(screen, g.view, g.textFace, msg, g.marqueeScrollPx(msg))

	g.drawBitrateAndStereo(screen, snap.State)
	g.drawVolumeSlider(screen, snap.Volume)
	g.drawBalanceSlider(screen)

	// EQ / PL toggles.
	eqName := toggleSprite(
		skin.MainEQButton, skin.MainEQButtonDepressed,
		skin.MainEQButtonSelected, skin.MainEQButtonDepressedSelected,
		g.showEQ(), g.pointer.Active() == WidgetMainEQ && g.pointer.Pressed(),
	)
	g.drawSprite(screen, eqName, MainEQToggleBounds.Min)

	plName := toggleSprite(
		skin.MainPlaylistButton, skin.MainPlaylistButtonDepressed,
		skin.MainPlaylistButtonSelected, skin.MainPlaylistButtonDepressedSelect,
		g.showPL(), g.pointer.Active() == WidgetMainPL && g.pointer.Pressed(),
	)
	g.drawSprite(screen, plName, MainPLToggleBounds.Min)

	g.drawPositionSlider(screen, snap)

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

func (g *Game) drawClutterBar(screen *ebiten.Image) {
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
}

func (g *Game) drawPlayPauseIndicator(screen *ebiten.Image, state playback.State) {
	switch state {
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
}

func (g *Game) drawBitrateAndStereo(screen *ebiten.Image, state playback.State) {
	if state != playback.StateIdle {
		drawBitmapString(screen, g.view, g.textFace, "128", image.Rect(111, 43, 126, 49), 0, color.RGBA{0x38, 0xc0, 0x70, 0xff})
		drawBitmapString(screen, g.view, g.textFace, "48", image.Rect(156, 43, 166, 49), 0, color.RGBA{0x38, 0xc0, 0x70, 0xff})
	}
	g.drawSprite(screen, skin.MainMono, image.Pt(212, 41))
	if state == playback.StatePlaying || state == playback.StatePaused || state == playback.StateSeeking {
		g.drawSprite(screen, skin.MainStereoSelected, image.Pt(239, 41))
	} else {
		g.drawSprite(screen, skin.MainStereo, image.Pt(239, 41))
	}
}

func (g *Game) drawVolumeSlider(screen *ebiten.Image, vol float64) {
	var opVol ebiten.DrawImageOptions
	opVol.Filter = ebiten.FilterNearest
	opVol.GeoM.Translate(float64(MainVolumeBounds.Min.X), float64(MainVolumeBounds.Min.Y))
	screen.DrawImage(g.view.VolumeFrame(vol), &opVol)
	volThumbX := MainVolumeBounds.Min.X + int(math.Round(clampUnit(vol)*float64(65-14)))
	g.drawOptionalThumb(screen, skin.MainVolumeThumb, skin.MainVolumeThumbSelected, g.dragSlider == WidgetMainVolume, image.Pt(volThumbX, MainVolumeBounds.Min.Y+1))
}

func (g *Game) drawBalanceSlider(screen *ebiten.Image) {
	var opBal ebiten.DrawImageOptions
	opBal.Filter = ebiten.FilterNearest
	opBal.GeoM.Translate(float64(MainBalanceBounds.Min.X), float64(MainBalanceBounds.Min.Y))
	screen.DrawImage(g.view.BalanceFrame(g.balance), &opBal)
	balRatio := (g.balance + 1.0) / 2.0
	balThumbX := MainBalanceBounds.Min.X + int(math.Round(clampUnit(balRatio)*float64(MainBalanceBounds.Dx()-14)))
	g.drawOptionalThumb(screen, skin.MainBalanceThumb, skin.MainBalanceThumbActive, g.dragSlider == WidgetMainBalance, image.Pt(balThumbX, MainBalanceBounds.Min.Y+1))
}

func (g *Game) drawPositionSlider(screen *ebiten.Image, snap playback.Snapshot) {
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

	g.drawMinimizeButton(screen)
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

func (g *Game) drawMinimizeButton(screen *ebiten.Image) {
	if g.pointer.Active() == WidgetMainMinimize && g.pointer.Pressed() && g.view.HasSprite(skin.MainMinimizeActive) {
		g.drawSprite(screen, skin.MainMinimizeActive, MainMinimizeBounds.Min)
	} else if g.view.HasSprite(skin.MainMinimizeButton) {
		g.drawSprite(screen, skin.MainMinimizeButton, MainMinimizeBounds.Min)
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

	if g.mainShaded() {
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
	fmt.Fprintf(&report, "FPS %.0f TPS %.0f state=%s eq=%v pl=%v\n", ebiten.ActualFPS(), ebiten.ActualTPS(), snap.State, g.showEQ(), g.showPL())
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
