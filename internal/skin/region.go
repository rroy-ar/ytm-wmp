package skin

import (
	"errors"
	"fmt"
	"image"
	"math"
	"sort"
	"strconv"
	"strings"
)

const regionAsset = "region.txt"

const (
	// maxRegionBytes caps region.txt; hand-traced outlines are a few KB.
	maxRegionBytes = 256 << 10
	// maxRegionPoints caps the vertices of one window outline.
	maxRegionPoints = 8192
	// maxRegionCoord keeps absurd coordinates inside exact float64 range.
	maxRegionCoord = 1 << 16
)

// Region identifies a classic window that region.txt can reshape. The playlist
// has no section in the format, so it is always rectangular.
type Region int

const (
	RegionMain Region = iota
	RegionMainShade
	RegionEQ
	RegionEQShade
	numRegions
)

var regionDefs = [numRegions]struct {
	section string
	size    image.Point
}{
	RegionMain:      {"normal", image.Pt(275, 116)},
	RegionMainShade: {"windowshade", image.Pt(275, 14)},
	RegionEQ:        {"equalizer", image.Pt(275, 116)},
	RegionEQShade:   {"equalizerws", image.Pt(275, 14)},
}

// RegionMask returns the visible pixels of a window (0xff visible, 0 cut away)
// in 1x coordinates, or nil when the skin leaves that window rectangular. The
// returned image is shared and must not be modified.
func (s *Skin) RegionMask(r Region) *image.Alpha {
	if s == nil || r < 0 || r >= numRegions {
		return nil
	}
	return s.regions[r]
}

// parseRegionTxt decodes every known section. A bad section only loses its own
// mask: the window falls back to a rectangle and a warning is returned.
func parseRegionTxt(data []byte) (masks [numRegions]*image.Alpha, warnings []string) {
	if len(data) == 0 {
		return masks, nil
	}
	if len(data) > maxRegionBytes {
		return masks, []string{fmt.Sprintf("%s: exceeds the %d-byte limit", regionAsset, maxRegionBytes)}
	}

	sections := parseRegionSections(string(data))
	for i, def := range regionDefs {
		keys, ok := sections[def.section]
		if !ok {
			continue
		}
		polys, err := parsePolygons(keys["numpoints"], keys["pointlist"])
		if err == nil {
			masks[i], err = rasterizeRegion(polys, def.size)
		}
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s [%s]: %v", regionAsset, def.section, err))
		}
	}
	return masks, warnings
}

// parseRegionSections reads the INI layout with the Windows profile API's
// rules: names are case-insensitive and the first duplicate key wins.
func parseRegionSections(text string) map[string]map[string]string {
	sections := make(map[string]map[string]string)
	var current map[string]string
	for _, raw := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		line := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
		if line == "" || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			name, _, _ := strings.Cut(line[1:], "]")
			name = strings.ToLower(strings.TrimSpace(name))
			if sections[name] == nil {
				sections[name] = make(map[string]string)
			}
			current = sections[name]
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok || current == nil {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		if _, dup := current[key]; !dup {
			current[key] = val
		}
	}
	return sections
}

// parsePolygons splits the flat PointList by the per-polygon NumPoints counts.
// Skins in the wild separate numbers with any mix of commas and blanks.
func parsePolygons(numPoints, pointList string) ([][]image.Point, error) {
	if strings.TrimSpace(numPoints) == "" && strings.TrimSpace(pointList) == "" {
		return nil, nil
	}
	counts, err := parseInts(numPoints)
	if err != nil {
		return nil, fmt.Errorf("NumPoints: %w", err)
	}
	coords, err := parseInts(pointList)
	if err != nil {
		return nil, fmt.Errorf("PointList: %w", err)
	}

	var polys [][]image.Point
	for _, n := range counts {
		if n < 0 || n > len(coords)/2 {
			return nil, errors.New("NumPoints does not match PointList")
		}
		poly := make([]image.Point, n)
		for i := range poly {
			poly[i] = image.Pt(coords[2*i], coords[2*i+1])
		}
		coords = coords[2*n:]
		if n >= 3 {
			polys = append(polys, poly)
		}
	}
	return polys, nil
}

func parseInts(s string) ([]int, error) {
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	if len(fields) > 2*maxRegionPoints {
		return nil, fmt.Errorf("more than %d points", maxRegionPoints)
	}
	out := make([]int, len(fields))
	for i, f := range fields {
		v, err := strconv.Atoi(f)
		if err != nil {
			return nil, fmt.Errorf("invalid number %q", f)
		}
		if v < -maxRegionCoord || v > maxRegionCoord {
			return nil, fmt.Errorf("number %d out of range", v)
		}
		out[i] = v
	}
	return out, nil
}

// rasterizeRegion fills the union of polys. It returns nil without an error
// when the outline covers the whole window and so changes nothing.
func rasterizeRegion(polys [][]image.Point, size image.Point) (*image.Alpha, error) {
	if len(polys) == 0 {
		return nil, nil
	}
	mask := image.NewAlpha(image.Rectangle{Max: size})
	for _, poly := range polys {
		fillPolygon(mask, poly)
	}

	visible := 0
	for _, a := range mask.Pix {
		if a != 0 {
			visible++
		}
	}
	switch visible {
	case 0:
		return nil, errors.New("outline hides the whole window")
	case len(mask.Pix):
		return nil, nil
	}
	return mask, nil
}

// fillPolygon sets the pixels whose centers lie inside poly under the nonzero
// winding rule. Vertices sit on pixel corners, as in GDI regions, so the
// polygon 0,0 275,0 275,116 0,116 covers exactly 275x116 pixels.
func fillPolygon(mask *image.Alpha, poly []image.Point) {
	type crossing struct {
		x   float64
		dir int
	}
	var crossings []crossing
	b := mask.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		cy := float64(y) + 0.5
		crossings = crossings[:0]
		for i, p := range poly {
			q := poly[(i+1)%len(poly)]
			dir := 1
			if p.Y > q.Y {
				p, q, dir = q, p, -1
			}
			if y < p.Y || y >= q.Y {
				continue
			}
			t := (cy - float64(p.Y)) / float64(q.Y-p.Y)
			crossings = append(crossings, crossing{x: float64(p.X) + t*float64(q.X-p.X), dir: dir})
		}
		sort.Slice(crossings, func(i, j int) bool { return crossings[i].x < crossings[j].x })

		winding := 0
		for i := 0; i+1 < len(crossings); i++ {
			winding += crossings[i].dir
			if winding == 0 {
				continue
			}
			from := max(int(math.Ceil(crossings[i].x-0.5)), b.Min.X)
			to := min(int(math.Ceil(crossings[i+1].x-0.5)), b.Max.X)
			for x := from; x < to; x++ {
				mask.Pix[mask.PixOffset(x, y)] = 0xff
			}
		}
	}
}
