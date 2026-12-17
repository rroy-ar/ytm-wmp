package skin

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"strings"
	"testing"
)

// curImage is one image of a .cur fixture. Rows are top-down and already packed
// at the given depth; the encoder pads and flips them.
type curImage struct {
	w, h, bpp  int
	hotX, hotY int
	palette    []color.NRGBA
	rows       [][]byte
	mask       [][]byte
}

func encodeCur(images ...curImage) []byte {
	le := binary.LittleEndian
	dir := le.AppendUint16(nil, 0)
	dir = le.AppendUint16(dir, 2)
	dir = le.AppendUint16(dir, uint16(len(images)))
	var body []byte
	for _, im := range images {
		if im.bpp <= 8 && im.palette == nil {
			im.palette = []color.NRGBA{black}
		}
		dib := le.AppendUint32(nil, 40)
		dib = le.AppendUint32(dib, uint32(im.w))
		dib = le.AppendUint32(dib, uint32(im.h*2))
		dib = le.AppendUint16(dib, 1)
		dib = le.AppendUint16(dib, uint16(im.bpp))
		dib = append(dib, make([]byte, 16)...)
		dib = le.AppendUint32(dib, uint32(len(im.palette)))
		dib = append(dib, make([]byte, 4)...)
		for _, c := range im.palette {
			dib = append(dib, c.B, c.G, c.R, 0)
		}
		for _, plane := range []struct {
			rows   [][]byte
			stride int
		}{{im.rows, (im.w*im.bpp + 31) / 32 * 4}, {im.mask, (im.w + 31) / 32 * 4}} {
			for y := im.h - 1; y >= 0; y-- {
				row := make([]byte, plane.stride)
				if y < len(plane.rows) {
					copy(row, plane.rows[y])
				}
				dib = append(dib, row...)
			}
		}
		dir = append(dir, byte(im.w), byte(im.h), 0, 0)
		dir = le.AppendUint16(dir, uint16(im.hotX))
		dir = le.AppendUint16(dir, uint16(im.hotY))
		dir = le.AppendUint32(dir, uint32(len(dib)))
		dir = le.AppendUint32(dir, uint32(6+16*len(images)+len(body)))
		body = append(body, dib...)
	}
	return append(dir, body...)
}

var (
	black      = color.NRGBA{A: 0xff}
	white      = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	red        = color.NRGBA{R: 0xff, A: 0xff}
	seeThrough = color.NRGBA{}
)

func TestDecodeCursorDepths(t *testing.T) {
	pal := []color.NRGBA{black, red}
	tests := []struct {
		name string
		im   curImage
		want [2][2]color.NRGBA
	}{
		{"1bpp", curImage{bpp: 1, palette: pal, rows: [][]byte{{0b01 << 6}, {0}}, mask: [][]byte{{0}, {0b10 << 6}}},
			[2][2]color.NRGBA{{black, red}, {seeThrough, black}}},
		{"4bpp", curImage{bpp: 4, palette: pal, rows: [][]byte{{0x01}, {0x00}}, mask: [][]byte{{0}, {0b10 << 6}}},
			[2][2]color.NRGBA{{black, red}, {seeThrough, black}}},
		{"8bpp", curImage{bpp: 8, palette: pal, rows: [][]byte{{0, 1}, {0, 0}}, mask: [][]byte{{0}, {0b10 << 6}}},
			[2][2]color.NRGBA{{black, red}, {seeThrough, black}}},
		{"8bpp index past the palette", curImage{bpp: 8, palette: pal, rows: [][]byte{{0, 1}, {200, 0}}},
			[2][2]color.NRGBA{{black, red}, {black, black}}},
		{"24bpp", curImage{bpp: 24, rows: [][]byte{{0, 0, 0, 0, 0, 0xff}, {}}, mask: [][]byte{{0}, {0b10 << 6}}},
			[2][2]color.NRGBA{{black, red}, {seeThrough, black}}},
		{"32bpp without alpha uses the mask", curImage{bpp: 32, rows: [][]byte{{0, 0, 0, 0, 0, 0, 0xff, 0}, {}}, mask: [][]byte{{0}, {0b10 << 6}}},
			[2][2]color.NRGBA{{black, red}, {seeThrough, black}}},
		{"32bpp alpha wins over the mask", curImage{bpp: 32, rows: [][]byte{{0, 0, 0, 0xff, 0, 0, 0xff, 0x80}, {}}, mask: [][]byte{{0b11 << 6}, {0}}},
			[2][2]color.NRGBA{{black, {R: 0xff, A: 0x80}}, {seeThrough, seeThrough}}},
		{"inverting pixels stay visible", curImage{bpp: 1, palette: []color.NRGBA{black, white}, rows: [][]byte{{0b01 << 6}, {0}}, mask: [][]byte{{0b11 << 6}, {0b11 << 6}}},
			[2][2]color.NRGBA{{seeThrough, white}, {seeThrough, seeThrough}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.im.w, tc.im.h, tc.im.hotX, tc.im.hotY = 2, 2, 1, 9
			c, err := decodeCursor(encodeCur(tc.im))
			if err != nil {
				t.Fatal(err)
			}
			if c.Frames[0].Hotspot != image.Pt(1, 1) {
				t.Errorf("hotspot = %v, want it clamped to (1,1)", c.Frames[0].Hotspot)
			}
			for y := range 2 {
				for x := range 2 {
					if got := c.Frames[0].Image.NRGBAAt(x, y); got != tc.want[y][x] {
						t.Errorf("pixel (%d,%d) = %v, want %v", x, y, got, tc.want[y][x])
					}
				}
			}
		})
	}
}

func TestDecodeCursorPicksTheClassicSize(t *testing.T) {
	c, err := decodeCursor(encodeCur(
		curImage{w: 16, h: 16, bpp: 32},
		curImage{w: 32, h: 32, bpp: 1, hotX: 1},
		curImage{w: 32, h: 32, bpp: 8, hotX: 2},
		curImage{w: 32, h: 32, bpp: 4, hotX: 3},
		curImage{w: 48, h: 48, bpp: 32},
		curImage{w: 200, h: 200, bpp: 1},
	))
	if err != nil {
		t.Fatal(err)
	}
	if c.Frames[0].Image.Rect.Dx() != 32 || c.Frames[0].Hotspot.X != 2 {
		t.Errorf("picked %v with hotspot %v, want the 8-bit 32x32 image", c.Frames[0].Image.Rect, c.Frames[0].Hotspot)
	}
}

func TestDecodeCursorRejectsBadFiles(t *testing.T) {
	good := encodeCur(curImage{w: 8, h: 8, bpp: 8})
	patch := func(at int, b byte) []byte {
		out := bytes.Clone(good)
		out[at] = b
		return out
	}
	tests := map[string][]byte{
		"empty":            nil,
		"icon":             patch(2, 1),
		"no images":        patch(4, 0),
		"offset past end":  patch(6+12+3, 0xff),
		"short directory":  good[:10],
		"missing mask":     good[:len(good)-1],
		"compressed":       patch(22+16, 1),
		"odd depth":        patch(22+14, 7),
		"huge width":       patch(22+4+2, 1),
		"negative height":  patch(22+8+3, 0xff),
		"file over budget": make([]byte, maxCursorBytes+1),
	}
	for name, data := range tests {
		if c, err := decodeCursor(data); err == nil {
			t.Errorf("%s: decoded %v, want an error", name, c.Frames[0].Image.Rect)
		}
	}
}

func TestSkinCursorFallbacks(t *testing.T) {
	dir := t.TempDir()
	writeSheet(t, dir, "main.bmp", 275, 116)
	cur := func(hot int) []byte { return encodeCur(curImage{w: 32, h: 32, bpp: 1, hotX: hot}) }
	writeTextBytes(t, dir, "Normal.CUR", cur(1))
	writeTextBytes(t, dir, "cursors/volbal.cur", cur(2))
	writeTextBytes(t, dir, "wsnormal.cur", cur(3))
	writeTextBytes(t, dir, "eqslid.cur", cur(4))
	writeText(t, dir, "posbar.cur", "garbage")
	writeText(t, dir, "unrelated.cur", "garbage")

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for role, want := range map[CursorRole]int{
		CursorMain:              1,
		CursorMainVolumeBalance: 2,
		CursorMainClose:         1,
		CursorMainPosition:      1, // damaged file
		CursorMiniMainClose:     3,
		CursorEQSlider:          4,
	} {
		if c := s.Cursor(role); c == nil || c.Frames[0].Hotspot.X != want {
			t.Errorf("role %d = %+v, want hotspot %d", role, c, want)
		}
	}
	for _, role := range []CursorRole{CursorEQ, CursorEQTitlebar, CursorPlaylist, CursorMiniPlaylist, -1, numCursorRoles} {
		if c := s.Cursor(role); c != nil {
			t.Errorf("role %d = %+v, want the system cursor", role, c)
		}
	}
	if (*Skin)(nil).Cursor(CursorMain) != nil {
		t.Error("a nil skin has no cursors")
	}
	if w := s.Warnings(); len(w) != 1 || !strings.HasPrefix(w[0], "posbar.cur: ") {
		t.Errorf("warnings = %q, want only posbar.cur", w)
	}
}

// TestDamagedCursorsDoNotRejectTheSkin covers a repeated file and an entry whose
// checksum does not match.
func TestDamagedCursorsDoNotRejectTheSkin(t *testing.T) {
	cur := encodeCur(curImage{w: 32, h: 32, bpp: 1, hotX: 5})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, data []byte) {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	add("main.bmp", bmpBytes(t, 275, 116))
	add("normal.cur", cur)
	add("copy/normal.cur", []byte("garbage"))
	add("close.cur", []byte("CHECKSUM-ME"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	data := bytes.Replace(buf.Bytes(), []byte("CHECKSUM-ME"), []byte("CHECKSUM-NO"), 1)

	s, err := OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if c := s.Cursor(CursorMainClose); c == nil || c.Frames[0].Hotspot.X != 5 {
		t.Errorf("close cursor = %+v, want the first normal.cur", c)
	}
	if w := s.Warnings(); len(w) != 1 || !strings.HasPrefix(w[0], "close.cur: ") {
		t.Errorf("warnings = %q, want only close.cur", w)
	}
}

func FuzzDecodeCursor(f *testing.F) {
	for _, bpp := range []int{1, 4, 8, 24, 32} {
		f.Add(encodeCur(curImage{w: 9, h: 5, bpp: bpp, hotX: 3}))
	}
	still := encodeCur(curImage{w: 9, h: 5, bpp: 1})
	f.Add(encodeAni(4, []uint32{1, 2, 3}, []uint32{0, 1, 0}, still, still))
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := decodeCursor(data)
		if err != nil {
			return
		}
		if len(c.Frames) == 0 {
			t.Fatal("a cursor needs a frame")
		}
		for _, f := range c.Frames {
			if !f.Hotspot.In(f.Image.Rect) {
				t.Errorf("hotspot %v outside %v", f.Hotspot, f.Image.Rect)
			}
		}
	})
}
