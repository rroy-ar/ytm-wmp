// Package winshape gives the application's OS window what Ebitengine cannot: a
// non-rectangular outline and the mouse cursors of a skin.
//
// For the outline on X11 it uses the SHAPE extension, the counterpart of the SetWindowRgn call
// classic Winamp relied on: the server clips both drawing and input, so clicks
// in a cut-away area reach the window behind and no compositor is needed. Other
// platforms get a no-op and depend on a transparent framebuffer instead.
//
// Cursors go through the RENDER extension, which keeps their colors and
// alpha and animates them.
// Other platforms keep the system cursor.
package winshape

import (
	"image"
	"math"
)

// maskRects covers the visible pixels of mask with rectangles in window pixels.
// The mask is scaled the way Ebitengine fits its canvas: uniformly and centered.
func maskRects(mask *image.Alpha, winW, winH int) []image.Rectangle {
	size := mask.Rect.Size()
	if size.X <= 0 || size.Y <= 0 || winW <= 0 || winH <= 0 {
		return nil
	}
	scale := min(float64(winW)/float64(size.X), float64(winH)/float64(size.Y))
	offX := (float64(winW) - float64(size.X)*scale) / 2
	offY := (float64(winH) - float64(size.Y)*scale) / 2

	rects := maskRuns(mask)
	for i, r := range rects {
		rects[i] = image.Rect(
			int(math.Round(offX+float64(r.Min.X)*scale)), int(math.Round(offY+float64(r.Min.Y)*scale)),
			int(math.Round(offX+float64(r.Max.X)*scale)), int(math.Round(offY+float64(r.Max.Y)*scale)),
		)
	}
	return rects
}

// maskRuns covers the visible pixels with disjoint rectangles in mask pixels,
// merging identical horizontal runs on consecutive rows.
func maskRuns(mask *image.Alpha) []image.Rectangle {
	var rects []image.Rectangle
	width, height := mask.Rect.Dx(), mask.Rect.Dy()
	open := make(map[[2]int]int) // run that reached the previous row -> index in rects
	for y := 0; y < height; y++ {
		row := mask.Pix[y*mask.Stride:][:width]
		next := make(map[[2]int]int, len(open))
		for x := 0; x < width; {
			if row[x] == 0 {
				x++
				continue
			}
			start := x
			for x < width && row[x] != 0 {
				x++
			}
			run := [2]int{start, x}
			i, ok := open[run]
			if ok {
				rects[i].Max.Y = y + 1
			} else {
				i = len(rects)
				rects = append(rects, image.Rect(start, y, x, y+1))
			}
			next[run] = i
		}
		open = next
	}
	return rects
}

// argbPixels packs img as premultiplied 32-bit ARGB words in the given byte
// order.
func argbPixels(img *image.NRGBA, msbFirst bool) []byte {
	size := img.Rect.Size()
	out := make([]byte, 0, size.X*size.Y*4)
	for y := range size.Y {
		row := img.Pix[y*img.Stride:][:size.X*4]
		for x := 0; x < len(row); x += 4 {
			a := uint32(row[x+3])
			premultiply := func(c byte) byte { return byte((uint32(c)*a + 127) / 255) }
			r, g, b := premultiply(row[x]), premultiply(row[x+1]), premultiply(row[x+2])
			if msbFirst {
				out = append(out, byte(a), r, g, b)
			} else {
				out = append(out, b, g, r, byte(a))
			}
		}
	}
	return out
}
