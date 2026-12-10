package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"time"
	"unicode/utf8"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
	"github.com/hajimehoshi/ebiten/v2/vector"
	"golang.org/x/image/font/gofont/goregular"

	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/playback"
	"github.com/rroy-ar/ytm-wmp/internal/skin"
	"github.com/rroy-ar/ytm-wmp/internal/ui/skinview"
)

var (
	colPanelBg       = color.RGBA{R: 0x0c, G: 0x13, B: 0x1b, A: 0xff}
	colHeaderBg      = color.RGBA{R: 0x15, G: 0x22, B: 0x30, A: 0xff}
	colSurfaceBg     = color.RGBA{R: 0x10, G: 0x1a, B: 0x24, A: 0xff}
	colRowAltBg      = color.RGBA{R: 0x0e, G: 0x17, B: 0x20, A: 0xff}
	colRowSelected   = color.RGBA{R: 0x1b, G: 0x3c, B: 0x59, A: 0xff}
	colRowPlaying    = color.RGBA{R: 0x16, G: 0x33, B: 0x29, A: 0xff}
	colButtonBg      = color.RGBA{R: 0x1a, G: 0x2a, B: 0x3a, A: 0xff}
	colButtonActive  = color.RGBA{R: 0x23, G: 0x45, B: 0x60, A: 0xff}
	colButtonMuted   = color.RGBA{R: 0x12, G: 0x1b, B: 0x24, A: 0xff}
	colBorder        = color.RGBA{R: 0x2d, G: 0x45, B: 0x5c, A: 0xff}
	colFocusBorder   = color.RGBA{R: 0x38, G: 0xc0, B: 0x70, A: 0xff}
	colPreeditAccent = color.RGBA{R: 0xe6, G: 0xb8, B: 0x4c, A: 0xff}
	colModalBg       = color.RGBA{R: 0x06, G: 0x0a, B: 0x10, A: 0xe8}
)

const (
	doubleClickWindow = 400 * time.Millisecond
	marqueeStepFrames = 3
	marqueeSeparator  = "  ***  "
	marqueeMaxChars   = 30
)

type doubleClickTracker struct {
	lastIdx  int
	lastTime time.Time
}

func (d *doubleClickTracker) Observe(idx int, now time.Time) bool {
	isDouble := idx == d.lastIdx && !d.lastTime.IsZero() && now.Sub(d.lastTime) <= doubleClickWindow
	if isDouble {
		d.lastIdx = -1
		d.lastTime = time.Time{}
		return true
	}
	d.lastIdx = idx
	d.lastTime = now
	return false
}

func buttonSprite(normal, depressed string, isPressed bool) string {
	if isPressed {
		return depressed
	}
	return normal
}

func toggleSprite(normal, depressed, selected, selectedDepressed string, isSelected, isPressed bool) string {
	switch {
	case isSelected && isPressed:
		return selectedDepressed
	case isSelected:
		return selected
	case isPressed:
		return depressed
	default:
		return normal
	}
}

func sliderRatioX(cursorX int, bounds image.Rectangle, thumbW int) float64 {
	travel := bounds.Dx() - thumbW
	if travel <= 0 {
		return 0
	}
	rel := float64(cursorX-bounds.Min.X-thumbW/2) / float64(travel)
	if rel < 0 {
		return 0
	}
	if rel > 1 {
		return 1
	}
	return rel
}

func sliderRatioY(cursorY int, bounds image.Rectangle, thumbH int) float64 {
	travel := bounds.Dy() - thumbH
	if travel <= 0 {
		return 0
	}
	rel := float64(cursorY-bounds.Min.Y-thumbH/2) / float64(travel)
	if rel < 0 {
		return 0
	}
	if rel > 1 {
		return 1
	}
	return rel
}

func initUITextFace() text.Face {
	src, err := text.NewGoTextFaceSource(bytes.NewReader(goregular.TTF))
	if err != nil {
		return nil
	}
	return &text.GoTextFace{
		Source: src,
		Size:   9,
	}
}

func drawTTFText(dst *ebiten.Image, face text.Face, s string, x, y int, col color.Color) {
	if face == nil || s == "" {
		return
	}
	var op text.DrawOptions
	op.GeoM.Translate(float64(x), float64(y))
	op.ColorScale.ScaleWithColor(col)
	text.Draw(dst, s, face, &op)
}

const maxTTFCacheEntries = 512

type ellipKey struct {
	s    string
	maxW int
}

type ttfCache struct {
	widths map[string]int
	ellip  map[ellipKey]string
}

func (c *ttfCache) measure(face text.Face, s string) int {
	if face == nil || s == "" {
		return measureTTFWidth(face, s)
	}
	if w, ok := c.widths[s]; ok {
		return w
	}
	w := measureTTFWidth(face, s)
	if c.widths == nil {
		c.widths = make(map[string]int, 64)
	} else if len(c.widths) >= maxTTFCacheEntries {
		clear(c.widths)
	}
	c.widths[s] = w
	return w
}

func (c *ttfCache) ellipsize(face text.Face, s string, maxWidth float64) string {
	if face == nil || s == "" || maxWidth <= 0 {
		return ""
	}
	key := ellipKey{s: s, maxW: int(math.Floor(maxWidth))}
	if out, ok := c.ellip[key]; ok {
		return out
	}
	out := ellipsizeTTF(face, s, maxWidth)
	if c.ellip == nil {
		c.ellip = make(map[ellipKey]string, 64)
	} else if len(c.ellip) >= maxTTFCacheEntries {
		clear(c.ellip)
	}
	c.ellip[key] = out
	return out
}

const (
	fnvOffset64 uint64 = 14695981039346656037
	fnvPrime64  uint64 = 1099511628211
)

func hashUint64(h, v uint64) uint64 {
	for i := 0; i < 8; i++ {
		h ^= v & 0xff
		h *= fnvPrime64
		v >>= 8
	}
	return h
}

func hashInt(h uint64, v int) uint64 {
	return hashUint64(h, uint64(v))
}

func hashStr(h uint64, s string) uint64 {
	h = hashInt(h, len(s))
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= fnvPrime64
	}
	return h
}

func measureTTFWidth(face text.Face, s string) int {
	if face == nil || s == "" {
		return len(s) * 5
	}
	w, _ := text.Measure(s, face, 0)
	return int(math.Ceil(w))
}

func ellipsizeTTF(face text.Face, s string, maxWidth float64) string {
	if face == nil || s == "" || maxWidth <= 0 {
		return ""
	}
	w, _ := text.Measure(s, face, 0)
	if w <= maxWidth {
		return s
	}
	ellipsis := "..."
	ew, _ := text.Measure(ellipsis, face, 0)
	if ew >= maxWidth {
		return ""
	}
	runes := []rune(s)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cw, _ := text.Measure(string(runes[:mid]), face, 0)
		if cw+ew <= maxWidth {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(runes[:lo]) + ellipsis
}

// drawBitmapString draws 5x6 text.bmp glyphs clipped to dstRect, shifted left by scrollPx.
func drawBitmapString(dst *ebiten.Image, view *skinview.View, face text.Face, s string, dstRect image.Rectangle, scrollPx int, fallbackCol color.Color) {
	if dst == nil || s == "" {
		return
	}
	clipped, ok := dst.SubImage(dstRect).(*ebiten.Image)
	if !ok {
		return
	}
	if view == nil || !view.HasSprite(skin.CharacterSpriteName('a')) {
		drawTTFText(clipped, face, s, dstRect.Min.X-scrollPx, dstRect.Min.Y-2, fallbackCol)
		return
	}

	x := dstRect.Min.X - scrollPx
	y := dstRect.Min.Y
	for _, r := range s {
		if x >= dstRect.Max.X {
			break
		}
		if x+5 > dstRect.Min.X {
			glyph, ok := view.Glyph(r)
			if ok {
				var op ebiten.DrawImageOptions
				op.Filter = ebiten.FilterNearest
				op.GeoM.Translate(float64(x), float64(y))
				clipped.DrawImage(glyph, &op)
			}
		}
		x += 5
	}
}

func marqueeScrollPxForStep(msg string, step uint64) int {
	if msg == "" {
		return 0
	}
	runes := utf8.RuneCountInString(msg)
	if runes <= marqueeMaxChars {
		return 0
	}
	loopWidth := (runes + utf8.RuneCountInString(marqueeSeparator)) * 5
	if loopWidth <= 0 {
		return 0
	}
	return int(step) % loopWidth
}

func drawMarqueeAt(dst *ebiten.Image, view *skinview.View, face text.Face, msg string, scrollPx int) {
	if msg == "" {
		return
	}
	clipRect := image.Rect(111, 27, 265, 33)
	if utf8.RuneCountInString(msg) <= marqueeMaxChars {
		drawBitmapString(dst, view, face, msg, clipRect, 0, color.RGBA{0xc4, 0xcf, 0xde, 0xff})
		return
	}
	looped := msg + marqueeSeparator + msg
	drawBitmapString(dst, view, face, looped, clipRect, scrollPx, color.RGBA{0xc4, 0xcf, 0xde, 0xff})
}

func drawMarquee(dst *ebiten.Image, view *skinview.View, face text.Face, msg string, tick uint64) {
	scrollPx := marqueeScrollPxForStep(msg, tick/marqueeStepFrames)
	drawMarqueeAt(dst, view, face, msg, scrollPx)
}

func drawTimeDisplay(dst *ebiten.Image, view *skinview.View, pos, dur time.Duration, state playback.State, remaining bool, blinkOff bool) {
	if view == nil || state == playback.StateIdle {
		return
	}
	if state == playback.StatePaused && blinkOff {
		return
	}

	display := pos
	showMinus := false
	if remaining && dur > 0 {
		rem := dur - pos
		if rem < 0 {
			rem = 0
		}
		display = rem
		showMinus = true
	}
	if display < 0 {
		display = 0
	}

	totalSecs := int(math.Floor(display.Seconds()))
	mins := (totalSecs / 60) % 100
	secs := totalSecs % 60
	useEx := view.HasNumbersEx()

	if showMinus {
		minusName := skin.MinusSpriteName(useEx)
		if view.HasSprite(minusName) {
			var op ebiten.DrawImageOptions
			op.Filter = ebiten.FilterNearest
			if useEx {
				op.GeoM.Translate(39, 26)
			} else {
				op.GeoM.Translate(38, 32)
			}
			dst.DrawImage(view.Sprite(minusName), &op)
		}
	}

	digits := [4]struct {
		val int
		x   int
	}{
		{mins / 10, 48},
		{mins % 10, 60},
		{secs / 10, 78},
		{secs % 10, 90},
	}
	for _, d := range digits {
		name := skin.NumberSpriteName(d.val, useEx)
		var op ebiten.DrawImageOptions
		op.Filter = ebiten.FilterNearest
		op.GeoM.Translate(float64(d.x), 26)
		dst.DrawImage(view.Sprite(name), &op)
	}
}

func (g *Game) drawButtonRect(screen *ebiten.Image, rect image.Rectangle, widgetID, label string) {
	g.drawToggleButtonRect(screen, rect, widgetID, label, false)
}

func (g *Game) drawToggleButtonRect(screen *ebiten.Image, rect image.Rectangle, widgetID, label string, active bool) {
	bg := colButtonBg
	border := colBorder
	if active {
		bg = colButtonActive
		border = colFocusBorder
	}
	if g.pointer.Active() == widgetID && g.pointer.Pressed() {
		bg = colButtonActive
	}
	vector.DrawFilledRect(screen, float32(rect.Min.X), float32(rect.Min.Y), float32(rect.Dx()), float32(rect.Dy()), bg, false)
	vector.StrokeRect(screen, float32(rect.Min.X)+0.5, float32(rect.Min.Y)+0.5, float32(rect.Dx()-1), float32(rect.Dy()-1), 1, border, false)
	ebitenutil.DebugPrintAt(screen, label, rect.Min.X+4, rect.Min.Y)
}

func drawScaledImage(dst, src *ebiten.Image, rect image.Rectangle) {
	if src == nil {
		vector.DrawFilledRect(dst, float32(rect.Min.X), float32(rect.Min.Y), float32(rect.Dx()), float32(rect.Dy()), colHeaderBg, false)
		return
	}
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
	var op ebiten.DrawImageOptions
	op.Filter = ebiten.FilterLinear
	op.GeoM.Scale(float64(rect.Dx())/float64(sw), float64(rect.Dy())/float64(sh))
	op.GeoM.Translate(float64(rect.Min.X), float64(rect.Min.Y))
	dst.DrawImage(src, &op)
}

func trackDisplayTitle(tr model.Track) string {
	if tr.Title != "" {
		return tr.Title
	}
	return tr.ID
}

func formatClock(d time.Duration) string {
	if d <= 0 {
		return "--:--"
	}
	total := int(d.Round(time.Second).Seconds())
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

func truncateRunes(s string, max int) string {
	if max <= 0 || s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 3 {
		return string(r[:max])
	}
	return string(r[:max-3]) + "..."
}

func tailRunes(s string, max int) string {
	if max <= 0 || s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[len(r)-max:])
}
