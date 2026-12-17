// Package skinview turns decoded skin sheets into Ebitengine textures.
//
// This is the only layer that knows both skin and Ebitengine types. It uploads
// every sheet once and caches SubImage results, so Draw never allocates images
// or decodes BMPs. Missing sprites become magenta placeholders instead of
// silently disappearing.
package skinview

import (
	"image"
	"image/color"
	"sort"
	"unicode"

	"github.com/hajimehoshi/ebiten/v2"

	"github.com/rroy-ar/ytm-wmp/internal/skin"
)

// View is a GPU-backed view of one skin.
type View struct {
	sheets             map[string]*ebiten.Image
	sprites            map[string]*ebiten.Image
	placeholders       map[string]*ebiten.Image
	sizedPlaceholders  map[image.Point]*ebiten.Image
	unknownPlaceholder *ebiten.Image
	volFallback        *ebiten.Image
	balFallback        *ebiten.Image
	eqFallback         *ebiten.Image
	missing            map[string]bool
	volFrames          [28]*ebiten.Image
	balFrames          [28]*ebiten.Image
	eqFrames           [28]*ebiten.Image
	eqGraphColors      [19]color.RGBA
	hasNumbersEx       bool
	playlistStyle      skin.PlaylistStyle
	visColors          [24]color.RGBA
}

// New uploads all decoded sheets and caches all known sprite rectangles.
// It must be called after Ebitengine has started (for example, in the first
// Update tick), never from main before RunGame.
func New(s *skin.Skin) *View {
	v := &View{
		sheets:            make(map[string]*ebiten.Image),
		sprites:           make(map[string]*ebiten.Image),
		placeholders:      make(map[string]*ebiten.Image),
		sizedPlaceholders: make(map[image.Point]*ebiten.Image),
		missing:           make(map[string]bool),
		playlistStyle:     s.PlaylistStyle(),
		visColors:         s.VisColors(),
	}
	v.unknownPlaceholder = v.placeholderForSize(image.Pt(16, 16))
	v.volFallback = v.placeholderForSize(image.Pt(68, 13))
	v.balFallback = v.placeholderForSize(image.Pt(38, 13))
	v.eqFallback = v.placeholderForSize(image.Pt(14, 63))

	for _, name := range s.SheetNames() {
		img, ok := s.Sheet(name)
		if !ok {
			continue
		}
		v.sheets[name] = ebiten.NewImageFromImage(img)
	}

	for name, def := range skin.Definitions() {
		sheet, ok := v.sheets[def.Sheet]
		if !ok && def.Sheet == "balance.bmp" {
			sheet, ok = v.sheets["volume.bmp"]
		}
		if !ok {
			v.markMissing(name)
			continue
		}
		src := def.Src
		if !src.In(sheet.Bounds()) {
			switch name {
			case skin.MainVolumeBackground, skin.MainBalanceBackground,
				skin.MainPositionBackground, skin.MainPositionThumb, skin.MainPositionThumbSelected:
				// Many skins ship slim 4-5px seek bars: draw what is there.
				src = src.Intersect(sheet.Bounds())
			}
		}
		if src.Empty() || !src.In(sheet.Bounds()) {
			v.markMissing(name)
			continue
		}
		sub, ok := sheet.SubImage(src).(*ebiten.Image)
		if !ok {
			v.markMissing(name)
			continue
		}
		v.sprites[name] = sub
	}

	v.hasNumbersEx = true
	for d := 0; d <= 9; d++ {
		if !v.HasSprite(skin.NumberSpriteName(d, true)) {
			v.hasNumbersEx = false
			break
		}
	}

	v.cacheSliderFrames()
	v.cacheEQGraphColors(s)
	return v
}

func (v *View) cacheSliderFrames() {
	if sheet, ok := v.sheets["volume.bmp"]; ok {
		bounds := sheet.Bounds()
		for i := range v.volFrames {
			rect := skin.VolumeFrameRect(float64(i) / 27.0).Intersect(bounds)
			if !rect.Empty() {
				if sub, ok := sheet.SubImage(rect).(*ebiten.Image); ok {
					v.volFrames[i] = sub
				}
			}
		}
	}
	balSheet, ok := v.sheets["balance.bmp"]
	if !ok {
		balSheet, ok = v.sheets["volume.bmp"]
	}
	if ok {
		bounds := balSheet.Bounds()
		for i := range v.balFrames {
			rect := skin.BalanceFrameRect(float64(i) / 27.0)
			if bounds.Dx() < rect.Max.X && bounds.Dx() >= rect.Dx() {
				w := rect.Dx()
				rect.Min.X = 0
				rect.Max.X = w
			}
			rect = rect.Intersect(bounds)
			if !rect.Empty() {
				if sub, ok := balSheet.SubImage(rect).(*ebiten.Image); ok {
					v.balFrames[i] = sub
				}
			}
		}
	}
	if sheet, ok := v.sheets["eqmain.bmp"]; ok {
		for i := range v.eqFrames {
			rect := skin.EQSliderFrameRect(float64(i) * 100.0 / 27.0)
			if rect.In(sheet.Bounds()) {
				if sub, ok := sheet.SubImage(rect).(*ebiten.Image); ok {
					v.eqFrames[i] = sub
				}
			}
		}
	}
}

func (v *View) cacheEQGraphColors(s *skin.Skin) {
	def, ok := skin.Definition(skin.EQGraphLineColors)
	sheet, hasSheet := s.Sheet(def.Sheet)
	if ok && hasSheet && def.Src.In(sheet.Bounds()) {
		for row := 0; row < 19; row++ {
			c := color.RGBAModel.Convert(sheet.At(def.Src.Min.X, def.Src.Min.Y+row)).(color.RGBA)
			c.A = 0xff
			v.eqGraphColors[row] = c
		}
		return
	}
	// Fallback gradient from red (+12dB) through yellow to green (-12dB).
	for row := 0; row < 19; row++ {
		t := float64(row) / 18.0
		var r, g uint8
		if t < 0.5 {
			r = 0xff
			g = uint8(t * 2 * 0xff)
		} else {
			r = uint8((1 - (t-0.5)*2) * 0xff)
			g = 0xff
		}
		v.eqGraphColors[row] = color.RGBA{R: r, G: g, B: 0x20, A: 0xff}
	}
}

// Sprite returns the cached texture for name. Unknown or missing sprites get a
// pre-allocated magenta placeholder without allocating GPU images during Draw.
func (v *View) Sprite(name string) *ebiten.Image {
	if img, ok := v.sprites[name]; ok {
		return img
	}
	if img, ok := v.placeholders[name]; ok {
		return img
	}
	// New resolved every sprite in the table, so this name is not in it.
	v.missing[name] = true
	return v.unknownPlaceholder
}

// HasSprite reports whether name resolved cleanly from a loaded skin sheet.
func (v *View) HasSprite(name string) bool {
	_, ok := v.sprites[name]
	return ok
}

// Omitted reports whether the skin ships the sheet of sprite name but crops it
// before the sprite starts. Skins do that on purpose to hide a control, so it
// calls for drawing nothing instead of a placeholder.
func (v *View) Omitted(name string) bool {
	def, ok := skin.Definition(name)
	if !ok {
		return false
	}
	sheet, ok := v.sheets[def.Sheet]
	return ok && !def.Src.Overlaps(sheet.Bounds())
}

// Glyph returns the cached 5x6 bitmap glyph for r from text.bmp, falling back
// to '?' if r is unmapped. Returns false when text.bmp itself is missing.
func (v *View) Glyph(r rune) (*ebiten.Image, bool) {
	if r >= 'A' && r <= 'Z' {
		r = unicode.ToLower(r)
	}
	if img, ok := v.sprites[skin.CharacterSpriteName(r)]; ok {
		return img, true
	}
	if img, ok := v.sprites[skin.CharacterSpriteName('?')]; ok {
		return img, true
	}
	return nil, false
}

// HasNumbersEx reports whether nums_ex.bmp digits are available.
func (v *View) HasNumbersEx() bool { return v.hasNumbersEx }

// VolumeFrame returns the 68x13 background frame for volume in [0, 1].
func (v *View) VolumeFrame(volume float64) *ebiten.Image {
	idx := skin.VolumeFrameIndex(volume)
	for j := idx; j >= 0; j-- {
		if v.volFrames[j] != nil {
			return v.volFrames[j]
		}
	}
	v.missing["VOLUME_FRAME"] = true
	return v.volFallback
}

// BalanceFrame returns the 38x13 background frame for balance in [-1, 1].
func (v *View) BalanceFrame(balance float64) *ebiten.Image {
	idx := skin.BalanceFrameIndex(balance)
	for j := idx; j >= 0; j-- {
		if v.balFrames[j] != nil {
			return v.balFrames[j]
		}
	}
	v.missing["BALANCE_FRAME"] = true
	return v.balFallback
}

// EQFrame returns the 14x63 background frame for an EQ slider in [0, 100].
func (v *View) EQFrame(value float64) *ebiten.Image {
	idx := skin.EQSliderFrameIndex(value)
	if idx >= 0 && idx < len(v.eqFrames) && v.eqFrames[idx] != nil {
		return v.eqFrames[idx]
	}
	v.missing["EQ_SLIDER_FRAME"] = true
	return v.eqFallback
}

// EQGraphColor returns the graph spline color for row 0..18.
func (v *View) EQGraphColor(row int) color.RGBA {
	if row < 0 {
		row = 0
	} else if row >= len(v.eqGraphColors) {
		row = len(v.eqGraphColors) - 1
	}
	return v.eqGraphColors[row]
}

// PlaylistStyle returns the parsed pledit.txt colors.
func (v *View) PlaylistStyle() skin.PlaylistStyle { return v.playlistStyle }

// VisColors returns the parsed 24-entry viscolor.txt palette.
func (v *View) VisColors() [24]color.RGBA { return v.visColors }

// MissingNames returns the sorted list of missing sprite and frame names.
func (v *View) MissingNames() []string {
	var out []string
	for name := range v.missing {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func (v *View) markMissing(name string) *ebiten.Image {
	if img, ok := v.placeholders[name]; ok {
		return img
	}
	img := v.unknownPlaceholder
	if def, ok := skin.Definition(name); ok {
		img = v.placeholderForSize(def.Src.Size())
	}
	v.placeholders[name] = img
	v.missing[name] = true
	return img
}

func (v *View) placeholderForSize(size image.Point) *ebiten.Image {
	if size.X <= 0 || size.Y <= 0 {
		size = image.Pt(16, 16)
	}
	if img, ok := v.sizedPlaceholders[size]; ok {
		return img
	}
	img := ebiten.NewImage(size.X, size.Y)
	img.Fill(color.RGBA{R: 0xff, G: 0x00, B: 0xff, A: 0xff})
	v.sizedPlaceholders[size] = img
	return img
}

// Missing reports whether name had no usable sheet rectangle.
func (v *View) Missing(name string) bool { return v.missing[name] }

// SheetSize exposes the uploaded sheet dimensions for debug overlays.
func (v *View) SheetSize(name string) (image.Point, bool) {
	img, ok := v.sheets[name]
	if !ok {
		return image.Point{}, false
	}
	return img.Bounds().Size(), true
}

// Deallocate releases all GPU sheet and placeholder textures held by the view.
func (v *View) Deallocate() {
	if v == nil {
		return
	}
	for k, img := range v.sheets {
		if img != nil {
			img.Deallocate()
		}
		delete(v.sheets, k)
	}
	clear(v.sprites)
	clear(v.placeholders)
	for size, img := range v.sizedPlaceholders {
		if img != nil {
			img.Deallocate()
		}
		delete(v.sizedPlaceholders, size)
	}
	v.unknownPlaceholder = nil
	v.volFallback = nil
	v.balFallback = nil
	v.eqFallback = nil
	clear(v.missing)
	v.volFrames = [28]*ebiten.Image{}
	v.balFrames = [28]*ebiten.Image{}
	v.eqFrames = [28]*ebiten.Image{}
}
