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

type visState struct {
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
	visFFTCount      uint64
}

func (g *Game) cycleVisMode() {
	g.visMode = (g.visMode + 1) % visModeCount
	g.visTickCountdown = 0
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
		g.visDirty = true
	}
	if g.windowMinimized || g.shadeMain {
		return
	}
	if g.visTickCountdown > 0 {
		g.visTickCountdown--
	} else {
		g.updateVisualizer(playing)
		if g.windowFocused {
			g.visTickCountdown = 2 // ~20 Hz at 60 TPS
		} else {
			g.visTickCountdown = 5 // ~10 Hz at 60 TPS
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
	if g.visMode == visModeOff {
		if !g.visNonZero {
			return
		}
		if g.decayVisualizer() {
			g.visDirty = true
			g.visEpoch++
		}
		return
	}

	if !playing {
		if !g.visNonZero {
			return
		}
		if g.decayVisualizer() {
			g.visDirty = true
			g.visEpoch++
		}
		return
	}

	vs, ok := g.sink.(visSource)
	if !ok || vs == nil {
		if g.visNonZero && g.decayVisualizer() {
			g.visDirty = true
			g.visEpoch++
		}
		return
	}

	var seq uint64
	if g.visMode == visModeSpectrum {
		if ss, ok := g.sink.(visSeqSource); ok && ss != nil {
			seq = ss.VisSeq()
			if seq != 0 && seq == g.visLastSeq {
				if g.visNonZero && g.decayVisualizer() {
					g.visDirty = true
					g.visEpoch++
				}
				return
			}
		}
	}

	var samples []float32
	if n := vs.ReadVisSamples(g.visSampleBuf[:]); n > 0 {
		samples = g.visSampleBuf[:n]
	}
	if len(samples) == 0 {
		if g.visNonZero && g.decayVisualizer() {
			g.visDirty = true
			g.visEpoch++
		}
		return
	}

	switch g.visMode {
	case visModeSpectrum:
		if seq != 0 {
			g.visLastSeq = seq
		}
		g.visFFTCount++
		audio.ComputeSpectrum(samples, g.visRawBars[:])
		changed := false
		nonZero := false
		for i := 0; i < visBars; i++ {
			prevBar := g.visBars[i]
			prevPeak := g.visPeaks[i]

			target := g.visRawBars[i]
			decayed := prevBar * 0.68
			if target > decayed {
				g.visBars[i] = target
			} else {
				g.visBars[i] = decayed
			}
			if g.visBars[i] < 0.01 {
				g.visBars[i] = 0
			}
			if g.visBars[i] >= prevPeak {
				g.visPeaks[i] = g.visBars[i]
				g.visPeakVel[i] = 0
			} else {
				g.visPeakVel[i] += 0.018
				g.visPeaks[i] -= g.visPeakVel[i]
				if g.visPeaks[i] < 0 {
					g.visPeaks[i] = 0
				}
			}
			if g.visBars[i] != prevBar || g.visPeaks[i] != prevPeak {
				changed = true
			}
			if g.visBars[i] > 0 || g.visPeaks[i] > 0 {
				nonZero = true
			}
		}
		g.visNonZero = nonZero
		if changed {
			g.visDirty = true
			g.visEpoch++
		}
	case visModeOscilloscope:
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
			if v != g.visScope[x] {
				changed = true
			}
			if v != 0 {
				nonZero = true
			}
			g.visScope[x] = v
		}
		g.visNonZero = nonZero
		if changed {
			g.visDirty = true
			g.visEpoch++
		}
	}
}

func (g *Game) decayVisualizer() bool {
	changed := false
	nonZero := false
	for i := 0; i < visBars; i++ {
		prevBar := g.visBars[i]
		prevPeak := g.visPeaks[i]
		g.visBars[i] *= 0.68
		if g.visBars[i] < 0.01 {
			g.visBars[i] = 0
		}
		if g.visPeaks[i] > 0 {
			g.visPeakVel[i] += 0.018
			g.visPeaks[i] -= g.visPeakVel[i]
			if g.visPeaks[i] < 0 {
				g.visPeaks[i] = 0
			}
		}
		if g.visBars[i] != prevBar || g.visPeaks[i] != prevPeak {
			changed = true
		}
		if g.visBars[i] > 0 || g.visPeaks[i] > 0 {
			nonZero = true
		}
	}
	for x := 0; x < visWidth; x++ {
		prev := g.visScope[x]
		g.visScope[x] *= 0.65
		if math.Abs(g.visScope[x]) < 0.01 {
			g.visScope[x] = 0
		}
		if g.visScope[x] != prev {
			changed = true
		}
		if g.visScope[x] != 0 {
			nonZero = true
		}
	}
	g.visNonZero = nonZero
	return changed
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
			lit := int(math.Round(g.visBars[i] * float64(visHeight)))
			if lit > visHeight {
				lit = visHeight
			}
			for r := 0; r < lit; r++ {
				y := visHeight - 1 - r
				c := colors[17-r]
				g.setVisSpan(bx, bx+3, y, c)
			}
			if g.visPeaks[i] > 0.02 {
				peakRow := int(math.Round(g.visPeaks[i] * float64(visHeight-1)))
				if peakRow >= visHeight {
					peakRow = visHeight - 1
				}
				y := visHeight - 1 - peakRow
				g.setVisSpan(bx, bx+3, y, peakCol)
			}
		}
	case visModeOscilloscope:
		prevY := clampVisRow(int(math.Round(float64(visHeight)*0.5 - g.visScope[0]*7.0)))
		for x := 0; x < visWidth; x++ {
			cy := clampVisRow(int(math.Round(float64(visHeight)*0.5 - g.visScope[x]*7.0)))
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
