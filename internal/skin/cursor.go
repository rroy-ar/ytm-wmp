package skin

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"time"
)

const (
	// maxCursorBytes caps one cursor file; a 32x32 image is 1 to 5 KB.
	maxCursorBytes = 1 << 20
	// maxCursorSide is the largest side accepted for one cursor image.
	maxCursorSide = 128
	// maxCursorImages caps the size variants inspected in one file.
	maxCursorImages = 16
	// cursorSide is the size classic Windows drew cursors at.
	cursorSide = 32
)

// CursorRole identifies an area of the classic windows with its own cursor.
type CursorRole int

const (
	CursorMain CursorRole = iota
	CursorMainTitlebar
	CursorMainMinimize
	CursorMainShade
	CursorMainClose
	CursorMainSongName
	CursorMainVolumeBalance
	CursorMainPosition
	CursorMiniMain
	CursorMiniMainMinimize
	CursorMiniMainShade
	CursorMiniMainClose
	CursorMiniMainPosition
	CursorEQ
	CursorEQTitlebar
	CursorEQClose
	CursorEQSlider
	CursorPlaylist
	CursorPlaylistTitlebar
	CursorPlaylistShade
	CursorPlaylistClose
	CursorPlaylistScroll
	CursorMiniPlaylist
	numCursorRoles
)

// cursorDefs maps each role to its file and to the role used when the skin has
// no such file. A role that falls back to itself ends at the system cursor.
var cursorDefs = [numCursorRoles]struct {
	file     string
	fallback CursorRole
}{
	CursorMain:              {"normal.cur", CursorMain},
	CursorMainTitlebar:      {"titlebar.cur", CursorMain},
	CursorMainMinimize:      {"min.cur", CursorMain},
	CursorMainShade:         {"winbut.cur", CursorMain},
	CursorMainClose:         {"close.cur", CursorMain},
	CursorMainSongName:      {"songname.cur", CursorMain},
	CursorMainVolumeBalance: {"volbal.cur", CursorMain},
	CursorMainPosition:      {"posbar.cur", CursorMain},
	CursorMiniMain:          {"wsnormal.cur", CursorMain},
	CursorMiniMainMinimize:  {"wsmin.cur", CursorMiniMain},
	CursorMiniMainShade:     {"wswinbut.cur", CursorMiniMain},
	CursorMiniMainClose:     {"wsclose.cur", CursorMiniMain},
	CursorMiniMainPosition:  {"wsposbar.cur", CursorMiniMain},
	CursorEQ:                {"eqnormal.cur", CursorEQ},
	CursorEQTitlebar:        {"eqtitle.cur", CursorEQ},
	CursorEQClose:           {"eqclose.cur", CursorEQ},
	CursorEQSlider:          {"eqslid.cur", CursorEQ},
	CursorPlaylist:          {"pnormal.cur", CursorPlaylist},
	CursorPlaylistTitlebar:  {"ptbar.cur", CursorPlaylist},
	CursorPlaylistShade:     {"pwinbut.cur", CursorPlaylist},
	CursorPlaylistClose:     {"pclose.cur", CursorPlaylist},
	CursorPlaylistScroll:    {"pvscroll.cur", CursorPlaylist},
	CursorMiniPlaylist:      {"pwsnorm.cur", CursorPlaylist},
}

// Cursor is a decoded mouse cursor. It loops through its frames, of which there
// is at least one. Frames that repeat share their image.
type Cursor struct {
	Frames []CursorFrame
}

// CursorFrame is one step of a cursor. Hotspot is the pixel that points. Delay
// is zero unless the cursor is animated.
type CursorFrame struct {
	Image   *image.NRGBA
	Hotspot image.Point
	Delay   time.Duration
}

// Cursor returns the skin's cursor for role, or nil for the system cursor. The
// result is shared and must not be modified.
func (s *Skin) Cursor(role CursorRole) *Cursor {
	if s == nil || role < 0 || role >= numCursorRoles {
		return nil
	}
	for {
		if c := s.cursors[role]; c != nil {
			return c
		}
		next := cursorDefs[role].fallback
		if next == role {
			return nil
		}
		role = next
	}
}

func isCursorAsset(name string) bool {
	for _, def := range cursorDefs {
		if def.file == name {
			return true
		}
	}
	return false
}

// parseCursors decodes every known cursor file. A bad file only loses its own
// cursor and returns a warning.
func parseCursors(assets map[string][]byte) (cursors [numCursorRoles]*Cursor, warnings []string) {
	for role, def := range cursorDefs {
		data, ok := assets[def.file]
		if !ok {
			continue
		}
		c, err := decodeCursor(data)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", def.file, err))
			continue
		}
		cursors[role] = c
	}
	return cursors, warnings
}

// decodeCursor reads a still or animated Windows cursor, whatever its name.
func decodeCursor(data []byte) (*Cursor, error) {
	if len(data) > maxCursorBytes {
		return nil, fmt.Errorf("exceeds the %d-byte limit", maxCursorBytes)
	}
	if len(data) >= 4 && string(data[:4]) == "RIFF" {
		return decodeAnimation(data)
	}
	return decodeStill(data)
}

// decodeStill reads a .cur file and picks the image Windows would have shown:
// the one closest to 32x32, then the one with the most colors.
func decodeStill(data []byte) (*Cursor, error) {
	const dirSize, entrySize, typeCursor = 6, 16, 2
	le := binary.LittleEndian
	if len(data) < dirSize || le.Uint16(data) != 0 || le.Uint16(data[2:]) != typeCursor {
		return nil, errors.New("not a cursor file")
	}
	count := min(int(le.Uint16(data[4:])), maxCursorImages)
	if count == 0 || len(data) < dirSize+count*entrySize {
		return nil, errors.New("truncated cursor directory")
	}

	var (
		best     CursorFrame
		bestBPP  int
		firstErr error
	)
	for i := range count {
		entry := data[dirSize+i*entrySize:][:entrySize]
		img, bpp, err := decodeCursorImage(data, le.Uint32(entry[12:]))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if best.Image != nil {
			d, bestD := sizeDistance(img), sizeDistance(best.Image)
			if d > bestD || d == bestD && bpp <= bestBPP {
				continue
			}
		}
		size := img.Rect.Size()
		best = CursorFrame{Image: img, Hotspot: image.Pt(
			min(int(le.Uint16(entry[4:])), size.X-1),
			min(int(le.Uint16(entry[6:])), size.Y-1),
		)}
		bestBPP = bpp
	}
	if best.Image == nil {
		return nil, firstErr
	}
	return &Cursor{Frames: []CursorFrame{best}}, nil
}

func sizeDistance(img *image.NRGBA) int {
	return max(img.Rect.Dx()-cursorSide, cursorSide-img.Rect.Dx())
}

// decodeCursorImage reads the headerless BMP at offset: a color image followed
// by a 1-bit AND mask, both bottom-up, with the header's height covering both.
func decodeCursorImage(data []byte, offset uint32) (*image.NRGBA, int, error) {
	const infoSize = 40
	if uint64(offset)+infoSize > uint64(len(data)) {
		return nil, 0, errors.New("truncated cursor image")
	}
	dib := data[offset:]
	le := binary.LittleEndian
	headerSize := le.Uint32(dib)
	if headerSize < infoSize || uint64(headerSize) > uint64(len(dib)) {
		return nil, 0, errors.New("unsupported cursor image header")
	}
	width, height := int(int32(le.Uint32(dib[4:]))), int(int32(le.Uint32(dib[8:])))/2
	if width <= 0 || height <= 0 || width > maxCursorSide || height > maxCursorSide {
		return nil, 0, fmt.Errorf("cursor image is %dx%d, limit is %dx%d", width, height, maxCursorSide, maxCursorSide)
	}
	bpp := int(le.Uint16(dib[14:]))
	if compression := le.Uint32(dib[16:]); compression != 0 {
		return nil, 0, fmt.Errorf("unsupported cursor compression %d", compression)
	}

	pixels := dib[headerSize:]
	var palette []byte
	switch bpp {
	case 1, 4, 8:
		colors := le.Uint32(dib[32:])
		if colors == 0 || colors > 1<<bpp {
			colors = 1 << bpp
		}
		if len(pixels) < int(colors)*4 {
			return nil, 0, errors.New("truncated cursor palette")
		}
		palette, pixels = pixels[:colors*4], pixels[colors*4:]
	case 24, 32:
	default:
		return nil, 0, fmt.Errorf("unsupported cursor depth %d", bpp)
	}

	stride, maskStride := (width*bpp+31)/32*4, (width+31)/32*4
	if len(pixels) < (stride+maskStride)*height {
		return nil, 0, errors.New("truncated cursor pixels")
	}
	mask := pixels[stride*height:]

	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	hasAlpha := false
	for y := range height {
		row := pixels[(height-1-y)*stride:][:stride]
		for x := range width {
			var c color.NRGBA
			switch bpp {
			case 24:
				c = color.NRGBA{R: row[x*3+2], G: row[x*3+1], B: row[x*3]}
			case 32:
				c = color.NRGBA{R: row[x*4+2], G: row[x*4+1], B: row[x*4], A: row[x*4+3]}
				hasAlpha = hasAlpha || c.A != 0
			default:
				shift := 8 - bpp - x*bpp%8
				// An index past a short palette is black, as on Windows.
				if i := int(row[x*bpp/8]>>shift) & (1<<bpp - 1) * 4; i < len(palette) {
					c = color.NRGBA{R: palette[i+2], G: palette[i+1], B: palette[i]}
				}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	if hasAlpha {
		return img, bpp, nil
	}

	// Without alpha the mask decides. A masked pixel that is not black inverts
	// the screen on Windows. No alpha image can express that, so it keeps its
	// own color, which is the result over black.
	for y := range height {
		row := mask[(height-1-y)*maskStride:][:maskStride]
		for x := range width {
			p := img.Pix[img.PixOffset(x, y):][:4]
			masked := row[x/8]>>(7-x%8)&1 != 0
			if !masked || p[0]|p[1]|p[2] != 0 {
				p[3] = 0xff
			}
		}
	}
	return img, bpp, nil
}
