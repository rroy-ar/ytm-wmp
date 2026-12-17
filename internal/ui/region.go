package ui

import (
	"image"

	"github.com/hajimehoshi/ebiten/v2"

	"github.com/rroy-ar/ytm-wmp/internal/skin"
)

// WithWindowShaper enables region.txt masks. fn receives the visible pixels of
// the whole rack in 1x coordinates whenever they change, or nil for a plain
// rectangle. It runs inside Update, so it must not block, and it must not
// modify the mask.
func WithWindowShaper(fn func(mask *image.Alpha)) GameOption {
	return func(g *Game) {
		g.regionsEnabled = true
		g.windowShaper = fn
	}
}

// regionKey holds everything the rack outline depends on.
type regionKey struct {
	skin     *skin.Skin
	panels   [3]panelSlot
	overlays [2]image.Rectangle
}

type regionState struct {
	regionsEnabled bool
	windowShaper   func(mask *image.Alpha)
	regionKey      regionKey
	regionMask     *image.Alpha
	regionTex      *ebiten.Image
	// outsidePress ignores a press that began in a cut-away area until release.
	outsidePress bool
}

// syncRegion rebuilds the rack mask after a skin, panel layout, or overlay
// change. It uploads a texture, so it belongs in Update.
func (g *Game) syncRegion() {
	if !g.regionsEnabled {
		return
	}
	key := regionKey{skin: g.skin, panels: g.panels, overlays: g.overlayRects()}
	if key == g.regionKey {
		return
	}
	g.regionKey = key

	old := g.regionMask
	g.regionMask = g.buildRegionMask()
	if g.regionMask != nil {
		for _, r := range key.overlays {
			fillMask(g.regionMask, r)
		}
	}
	g.deallocateRegion()
	if g.regionMask != nil {
		g.regionTex = ebiten.NewImageFromImage(g.regionMask)
	}
	if old != nil || g.regionMask != nil {
		g.markDirty(dirtyCompositor)
		if g.windowShaper != nil {
			g.windowShaper(g.regionMask)
		}
	}
}

// buildRegionMask stacks the panel masks like the rack. It returns nil when
// every open panel is rectangular.
func (g *Game) buildRegionMask() *image.Alpha {
	mainPart, eqPart := skin.RegionMain, skin.RegionEQ
	if g.mainShaded() {
		mainPart = skin.RegionMainShade
	}
	if g.eqShaded() {
		eqPart = skin.RegionEQShade
	}
	mainMask := g.skin.RegionMask(mainPart)
	var eqMask *image.Alpha
	if g.showEQ() {
		eqMask = g.skin.RegionMask(eqPart)
	}
	if mainMask == nil && eqMask == nil {
		return nil
	}

	rack := image.NewAlpha(image.Rect(0, 0, WindowWidth, g.canvasHeight()))
	for i := range rack.Pix {
		rack.Pix[i] = 0xff
	}
	if mainMask != nil {
		copy(rack.Pix, mainMask.Pix)
	}
	if eqMask != nil {
		copy(rack.Pix[rack.PixOffset(0, g.eqTop()):], eqMask.Pix)
	}
	return rack
}

// overlayRects lists the popups drawn over the rack: the active toast and the
// context menu. They may cross a cut-away area, so the mask must keep them.
func (g *Game) overlayRects() (rects [2]image.Rectangle) {
	if t, ok := g.activeToast(); ok {
		rects[0], _, _, _ = g.toastLayout(t)
	}
	if g.ctxMenu.open {
		rects[1], _ = g.contextMenuLayout()
	}
	return rects
}

// fillMask makes r fully visible in mask.
func fillMask(mask *image.Alpha, r image.Rectangle) {
	r = r.Intersect(mask.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := mask.Pix[mask.PixOffset(r.Min.X, y):][:r.Dx()]
		for i := range row {
			row[i] = 0xff
		}
	}
}

// outsideRegion reports whether pt lies in a cut-away part of the window.
func (g *Game) outsideRegion(pt image.Point) bool {
	return g.regionMask != nil && pt.In(g.regionMask.Rect) && g.regionMask.AlphaAt(pt.X, pt.Y).A == 0
}

// filterRegionPointer hides the cursor from the widgets while it is over a
// cut-away area. A press that began on the skin keeps its real position, so
// sliders can still be dragged across a notch.
func (g *Game) filterRegionPointer(x, y int, pressed bool) (int, int, bool) {
	if !pressed {
		g.outsidePress = false
	}
	if g.pointer.Pressed() || !g.outsidePress && !g.outsideRegion(image.Pt(x, y)) {
		return x, y, pressed
	}
	g.outsidePress = pressed
	return -1, -1, false
}

func (g *Game) drawRegionMask(screen *ebiten.Image) {
	if g.regionTex == nil || g.regionTex.Bounds().Size() != screen.Bounds().Size() {
		return
	}
	screen.DrawImage(g.regionTex, &ebiten.DrawImageOptions{Blend: ebiten.BlendDestinationIn})
}

func (g *Game) deallocateRegion() {
	if g.regionTex != nil {
		g.regionTex.Deallocate()
		g.regionTex = nil
	}
}
