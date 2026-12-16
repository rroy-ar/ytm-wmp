package skin

import (
	"image"
	"strings"
	"testing"
)

func visiblePixels(m *image.Alpha) int {
	n := 0
	for _, a := range m.Pix {
		if a != 0 {
			n++
		}
	}
	return n
}

func TestRegionUnionOfPolygonsCutsCorners(t *testing.T) {
	masks, warnings := parseRegionTxt([]byte("; comment\r\n[Normal]\r\nNumPoints=4,4\r\n" +
		"PointList=1,0 274,0 274,116 1,116 0,1 275,1 275,116 0,116\r\n"))
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	m := masks[RegionMain]
	if m == nil {
		t.Fatal("main mask is nil")
	}
	if got, want := visiblePixels(m), 275*116-2; got != want {
		t.Errorf("visible pixels = %d, want %d", got, want)
	}
	if m.AlphaAt(0, 0).A != 0 || m.AlphaAt(274, 0).A != 0 {
		t.Error("top corners should be cut away")
	}
	if m.AlphaAt(1, 0).A == 0 || m.AlphaAt(0, 1).A == 0 || m.AlphaAt(274, 115).A == 0 {
		t.Error("pixels next to the corners should stay visible")
	}
	if masks[RegionEQ] != nil || masks[RegionMainShade] != nil {
		t.Error("windows without a section should stay rectangular")
	}
}

func TestRegionToleratesRealWorldFormatting(t *testing.T) {
	// Commas between points, spaces around '=', mixed case, a duplicate key,
	// a two-point polygon, and opposite winding directions.
	text := "\ufeff[ NORMAL ]\n\nnumpoints = 4, 2, 4\n" +
		"pointlist = 0,0, 10,0, 10,10, 0,10, 50,50, 60,60, 5,5, 5,15, 15,15, 15,5\n" +
		"PointList = 0,0\n" +
		"[EqualizerWS]\nNumPoints=3\nPointList=0,0 20,0 0,14\n"
	masks, warnings := parseRegionTxt([]byte(text))
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if got, want := visiblePixels(masks[RegionMain]), 100+100-25; got != want {
		t.Errorf("union of overlapping squares = %d pixels, want %d", got, want)
	}
	shade := masks[RegionEQShade]
	if shade == nil || shade.Bounds().Dy() != 14 {
		t.Fatalf("EQ shade mask = %v, want a 14px-high mask", shade)
	}
	if shade.AlphaAt(0, 0).A == 0 || shade.AlphaAt(19, 13).A != 0 {
		t.Error("triangle rasterized on the wrong side of its diagonal")
	}
}

func TestRegionConcavePolygon(t *testing.T) {
	masks, _ := parseRegionTxt([]byte("[Normal]\nNumPoints=8\n" +
		"PointList=0,0 275,0 275,116 200,116 200,50 100,50 100,116 0,116\n"))
	m := masks[RegionMain]
	if m == nil {
		t.Fatal("main mask is nil")
	}
	if m.AlphaAt(150, 80).A != 0 || m.AlphaAt(150, 49).A == 0 || m.AlphaAt(99, 80).A == 0 || m.AlphaAt(200, 80).A == 0 {
		t.Error("notch not cut exactly between x=100..199 below y=50")
	}
}

func TestRegionBadSectionsFallBackToRectangle(t *testing.T) {
	tests := map[string]string{
		"count mismatch": "[Normal]\nNumPoints=9\nPointList=0,0 1,0 1,1\n",
		"negative count": "[Normal]\nNumPoints=-3\nPointList=0,0 1,0 1,1\n",
		"not a number":   "[Normal]\nNumPoints=3\nPointList=0,0 a,0 1,1\n",
		"huge number":    "[Normal]\nNumPoints=3\nPointList=0,0 99999999,0 1,1\n",
		"invisible":      "[Normal]\nNumPoints=3\nPointList=500,500 600,500 600,600\n",
		"too many":       "[Normal]\nNumPoints=3\nPointList=" + strings.Repeat("1,1 ", maxRegionPoints+1) + "\n",
		"too large":      strings.Repeat(" ", maxRegionBytes+1),
	}
	for name, text := range tests {
		masks, warnings := parseRegionTxt([]byte(text))
		if masks[RegionMain] != nil {
			t.Errorf("%s: mask should be nil", name)
		}
		if len(warnings) != 1 {
			t.Errorf("%s: warnings = %v, want one", name, warnings)
		}
	}
}

func TestRegionWithoutEffectIsNil(t *testing.T) {
	for _, text := range []string{
		"",
		"[Normal]\n",
		"[Normal]\nNumPoints=\nPointList=\n",
		"[Normal]\nNumPoints=4\nPointList=0,0 275,0 275,116 0,116\n",
		"NumPoints=3\nPointList=0,0 1,0 1,1\n",
	} {
		masks, warnings := parseRegionTxt([]byte(text))
		if masks[RegionMain] != nil || len(warnings) != 0 {
			t.Errorf("%q: mask = %v, warnings = %v; want neither", text, masks[RegionMain] != nil, warnings)
		}
	}
}

func TestOpenLoadsRegionAndIgnoresSecondCopy(t *testing.T) {
	root := t.TempDir()
	writeSheet(t, root, "main.bmp", 275, 116)
	writeText(t, root, "Region.TXT", "[Normal]\nNumPoints=4\nPointList=0,0 100,0 100,116 0,116\n")
	writeText(t, root, "old/region.txt", "[Normal]\nNumPoints=4\nPointList=0,0 100,0 100,116 0,116\n")
	s, err := Open(root)
	if err != nil {
		t.Fatalf("Open = %v", err)
	}
	if got := visiblePixels(s.RegionMask(RegionMain)); got != 100*116 {
		t.Errorf("visible pixels = %d, want %d", got, 100*116)
	}
	if s.RegionMask(-1) != nil || s.RegionMask(numRegions) != nil || (*Skin)(nil).RegionMask(RegionMain) != nil {
		t.Error("out-of-range or nil-skin lookups should return nil")
	}
}
