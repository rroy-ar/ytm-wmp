package ui

import (
	"image/color"
	"math"

	"github.com/hajimehoshi/ebiten/v2"

	"github.com/rroy-ar/ytm-wmp/internal/audio"
	"github.com/rroy-ar/ytm-wmp/internal/ui/skinview"
)

const (
	visWidth  = 76
	visHeight = 16
	visBars   = audio.VisBarCount
)

type visMode int

const (
	visModeSpectrum visMode = iota
	visModeOscilloscope
	visModeOff
	visModeCount
)

type visSource interface {
	ReadVisSamples(dst []float32) int
}

type visSeqSource interface {
	VisSeq() uint64
}

type visSeqSamplesSource interface {
	ReadVisSamplesWithSeq(dst []float32) (int, uint64)
}

type visState struct {
	visSrc           visSource
	visSeqSrc        visSeqSource
	visSeqSamplesSrc visSeqSamplesSource
	visMode          visMode
	visSampleBuf     [audio.VisFFTSize]float32
	visRawBars       [visBars]float64
	visBars          [visBars]float64
	visPeaks         [visBars]float64
	visPeakVel       [visBars]float64
	visScope         [visWidth]float64
	visImg           *ebiten.Image
	visPix           [visWidth * visHeight * 4]byte
	visDirty         bool
	visNonZero       bool
	visEpoch         uint64
	visTickCountdown int
	visLastSeq       uint64
	visLastView      *skinview.View
	visLastBarRows   [visBars]int8
	visLastPeakRows  [visBars]int8
	visLastScopeRows [visWidth]int8
	visRowsInit      bool
	visFFTCount      uint64
}

func (g *Game) initVisualizer() {
	if vs, ok := g.sink.(visSource); ok {
		g.visSrc = vs
	}
	if ss, ok := g.sink.(visSeqSource); ok {
		g.visSeqSrc = ss
	}
	if sss, ok := g.sink.(visSeqSamplesSource); ok {
		g.visSeqSamplesSrc = sss
	}
	g.resetVisRowCache()
}

func (g *Game) resetVisRowCache() {
	for i := range g.visLastBarRows {
		g.visLastBarRows[i] = -1
		g.visLastPeakRows[i] = -1
	}
	for i := range g.visLastScopeRows {
		g.visLastScopeRows[i] = -1
	}
	g.visRowsInit = true
}

func (g *Game) clearVisData() {
	clear(g.visRawBars[:])
	clear(g.visBars[:])
	clear(g.visPeaks[:])
	clear(g.visPeakVel[:])
	clear(g.visScope[:])
	g.visNonZero = false
	g.resetVisRowCache()
}

func (g *Game) cycleVisMode() {
	g.visMode = (g.visMode + 1) % visModeCount
	g.visTickCountdown = 0
	g.visLastSeq = 0
	g.resetVisRowCache()
	if g.visMode == visModeOff {
		g.clearVisData()
	}
	g.visDirty = true
	g.visEpoch++
	switch g.visMode {
	case visModeSpectrum:
		g.setTransientStatus("VIS: SPECTRUM")
	case visModeOscilloscope:
		g.setTransientStatus("VIS: OSCILLOSCOPE")
	case visModeOff:
		g.setTransientStatus("VIS: OFF")
	}
}

func (g *Game) stepVisualizer(playing bool) {
	if g.visImg == nil {
		g.visImg = ebiten.NewImage(visWidth, visHeight)
		g.resetVisRowCache()
		g.visDirty = true
	}
	if g.windowMinimized || g.mainShaded() {
		return
	}
	if g.visTickCountdown > 0 {
		g.visTickCountdown--
	} else {
		stepScale := 1.0
		if !g.windowFocused {
			stepScale = 2.0
		}
		g.updateVisualizerWithStep(playing, stepScale)
		if g.windowFocused {
			g.visTickCountdown = 0 // 60 Hz when focused
		} else {
			g.visTickCountdown = 1 // 30 Hz when unfocused
		}
	}
	if g.view != nil && (g.visDirty || g.visLastView != g.view) {
		g.rasterizeVisualizer()
		g.visImg.WritePixels(g.visPix[:])
		g.visDirty = false
		g.visLastView = g.view
	}
}

func (g *Game) updateVisualizer(playing bool) {
	g.updateVisualizerWithStep(playing, 1.0)
}

func (g *Game) readVisSamples() (n int, seq uint64, sameSeq bool) {
	if g.visSeqSamplesSrc != nil {
		if g.visSeqSrc != nil {
			seq = g.visSeqSrc.VisSeq()
			if seq != 0 && seq == g.visLastSeq {
				return 0, seq, true
			}
		}
		n, seq = g.visSeqSamplesSrc.ReadVisSamplesWithSeq(g.visSampleBuf[:])
		return n, seq, false
	}
	if g.visSeqSrc != nil {
		seq = g.visSeqSrc.VisSeq()
		if seq != 0 && seq == g.visLastSeq {
			return 0, seq, true
		}
	}
	if g.visSrc != nil {
		n = g.visSrc.ReadVisSamples(g.visSampleBuf[:])
	}
	return n, seq, false
}

func (g *Game) updateVisualizerWithStep(playing bool, dt float64) {
	if !g.visRowsInit {
		g.resetVisRowCache()
	}
	if g.visMode == visModeOff {
		if g.visNonZero {
			g.clearVisData()
			g.visDirty = true
			g.visEpoch++
		}
		return
	}

	if !playing || g.visSrc == nil {
		if g.visNonZero && g.decayVisualizerStep(dt) {
			g.visDirty = true
			g.visEpoch++
		}
		return
	}

	switch g.visMode {
	case visModeSpectrum:
		n, seq, sameSeq := g.readVisSamples()
		if !sameSeq {
			if n <= 0 {
				if g.visNonZero && g.decayVisualizerStep(dt) {
					g.visDirty = true
					g.visEpoch++
				}
				return
			}
			if seq != 0 {
				g.visLastSeq = seq
			}
			g.visFFTCount++
			audio.ComputeSpectrum(g.visSampleBuf[:n], g.visRawBars[:])
		}

		if g.stepSpectrumBars(true, dt) {
			g.visDirty = true
			g.visEpoch++
		}
	case visModeOscilloscope:
		n, seq, sameSeq := g.readVisSamples()
		if sameSeq {
			return
		}
		if n <= 0 {
			if g.visNonZero && g.decayVisualizerStep(dt) {
				g.visDirty = true
				g.visEpoch++
			}
			return
		}
		if seq != 0 {
			g.visLastSeq = seq
		}
		samples := g.visSampleBuf[:n]
		window := len(samples)
		if window > visWidth*4 {
			samples = samples[window-visWidth*4:]
			window = len(samples)
		}
		changed := false
		nonZero := false
		for x := 0; x < visWidth; x++ {
			idx := (x * window) / visWidth
			if idx >= window {
				idx = window - 1
			}
			v := float64(samples[idx])
			if v > 1 {
				v = 1
			} else if v < -1 {
				v = -1
			}
			if v != 0 {
				nonZero = true
			}
			g.visScope[x] = v
			row := int8(scopeSampleRow(v))
			if row != g.visLastScopeRows[x] {
				g.visLastScopeRows[x] = row
				changed = true
			}
		}
		g.visNonZero = nonZero
		if changed {
			g.visDirty = true
			g.visEpoch++
		}
	}
}

func (g *Game) stepSpectrumBars(useTargets bool, dt float64) bool {
	rowsChanged := false
	nonZero := false
	attackAlpha := 1.0 - math.Pow(1.0-0.65, dt)
	decayStep := 0.032 * dt
	gravityStep := 0.0022 * dt

	for i := 0; i < visBars; i++ {
		prevBar := g.visBars[i]
		if useTargets && g.visRawBars[i] > prevBar {
			g.visBars[i] = prevBar + (g.visRawBars[i]-prevBar)*attackAlpha
		} else {
			decayed := prevBar - decayStep
			if useTargets && g.visRawBars[i] > decayed {
				g.visBars[i] = g.visRawBars[i]
			} else {
				g.visBars[i] = decayed
			}
		}
		if g.visBars[i] < 0.01 {
			g.visBars[i] = 0
		}
		if useTargets && g.visBars[i] >= g.visPeaks[i] {
			g.visPeaks[i] = g.visBars[i]
			g.visPeakVel[i] = 0
		} else if g.visPeaks[i] > 0 {
			// Verlet integration: v_mid * dt preserves quadratic fall across dt=1 vs dt=2.
			prevVel := g.visPeakVel[i]
			g.visPeakVel[i] += gravityStep
			g.visPeaks[i] -= (prevVel + 0.5*gravityStep) * dt
			if g.visPeaks[i] < 0 {
				g.visPeaks[i] = 0
			}
		}
		if g.visBars[i] > 0 || g.visPeaks[i] > 0 {
			nonZero = true
		}

		lit := int8(spectrumLitRows(g.visBars[i]))
		peakRow := int8(spectrumPeakRow(g.visPeaks[i]))
		if lit != g.visLastBarRows[i] || peakRow != g.visLastPeakRows[i] {
			g.visLastBarRows[i] = lit
			g.visLastPeakRows[i] = peakRow
			rowsChanged = true
		}
	}
	g.visNonZero = nonZero
	return rowsChanged
}

func (g *Game) decayVisualizerStep(dt float64) bool {
	if !g.visRowsInit {
		g.resetVisRowCache()
	}
	rowsChanged := g.stepSpectrumBars(false, dt)
	nonZero := g.visNonZero
	scopeDecay := math.Pow(0.85, dt)
	scopeChanged := false
	for x := 0; x < visWidth; x++ {
		g.visScope[x] *= scopeDecay
		if math.Abs(g.visScope[x]) < 0.01 {
			g.visScope[x] = 0
		}
		if g.visScope[x] != 0 {
			nonZero = true
		}
		row := int8(scopeSampleRow(g.visScope[x]))
		if row != g.visLastScopeRows[x] {
			g.visLastScopeRows[x] = row
			scopeChanged = true
		}
	}
	g.visNonZero = nonZero
	if g.visMode == visModeSpectrum {
		return rowsChanged
	}
	if g.visMode == visModeOscilloscope {
		return scopeChanged
	}
	return false
}

func scopeSampleRow(v float64) int {
	return clampVisRow(int(math.Round(float64(visHeight)*0.5 - v*7.0)))
}

func spectrumLitRows(bar float64) int {
	lit := int(math.Round(bar * float64(visHeight)))
	if lit < 0 {
		return 0
	}
	if lit > visHeight {
		return visHeight
	}
	return lit
}

func spectrumPeakRow(peak float64) int {
	if peak <= 0.02 {
		return -1
	}
	peakRow := int(math.Round(peak * float64(visHeight-1)))
	if peakRow >= visHeight {
		return visHeight - 1
	}
	if peakRow < 0 {
		return 0
	}
	return peakRow
}

func (g *Game) rasterizeVisualizer() {
	if g.view == nil {
		return
	}
	colors := g.view.VisColors()
	bg := colors[0]
	for off := 0; off < len(g.visPix); off += 4 {
		g.visPix[off] = bg.R
		g.visPix[off+1] = bg.G
		g.visPix[off+2] = bg.B
		g.visPix[off+3] = 0xff
	}

	switch g.visMode {
	case visModeSpectrum:
		peakCol := colors[23]
		for i := 0; i < visBars; i++ {
			bx := i * 4
			lit := spectrumLitRows(g.visBars[i])
			for r := 0; r < lit; r++ {
				y := visHeight - 1 - r
				c := colors[17-r]
				g.setVisSpan(bx, bx+3, y, c)
			}
			if peakRow := spectrumPeakRow(g.visPeaks[i]); peakRow >= 0 {
				y := visHeight - 1 - peakRow
				g.setVisSpan(bx, bx+3, y, peakCol)
			}
		}
	case visModeOscilloscope:
		prevY := scopeSampleRow(g.visScope[0])
		for x := 0; x < visWidth; x++ {
			cy := scopeSampleRow(g.visScope[x])
			amp := math.Abs(g.visScope[x])
			cIdx := 18 + int(math.Min(4, amp*4.5))
			c := colors[cIdx]
			y0, y1 := prevY, cy
			if y0 > y1 {
				y0, y1 = y1, y0
			}
			for y := y0; y <= y1; y++ {
				g.setVisPixel(x, y, c)
			}
			prevY = cy
		}
	}
}

func (g *Game) setVisPixel(x, y int, c color.RGBA) {
	off := (y*visWidth + x) * 4
	g.visPix[off] = c.R
	g.visPix[off+1] = c.G
	g.visPix[off+2] = c.B
	g.visPix[off+3] = 0xff
}

func (g *Game) setVisSpan(x0, x1, y int, c color.RGBA) {
	base := (y*visWidth + x0) * 4
	for x := x0; x < x1; x++ {
		g.visPix[base] = c.R
		g.visPix[base+1] = c.G
		g.visPix[base+2] = c.B
		g.visPix[base+3] = 0xff
		base += 4
	}
}

func clampVisRow(y int) int {
	if y < 0 {
		return 0
	}
	if y >= visHeight {
		return visHeight - 1
	}
	return y
}

func (g *Game) drawVisualizer(screen *ebiten.Image) {
	if g.view == nil || g.visImg == nil {
		return
	}
	var op ebiten.DrawImageOptions
	op.Filter = ebiten.FilterNearest
	op.GeoM.Translate(float64(MainVisBounds.Min.X), float64(MainVisBounds.Min.Y))
	screen.DrawImage(g.visImg, &op)
}
