package winshape

import (
	"image"
	"math/rand"
	"testing"
)

func maskFrom(rows ...string) *image.Alpha {
	m := image.NewAlpha(image.Rect(0, 0, len(rows[0]), len(rows)))
	for y, row := range rows {
		for x, c := range row {
			if c == '#' {
				m.Pix[m.PixOffset(x, y)] = 0xff
			}
		}
	}
	return m
}

func TestMaskRunsMergesRows(t *testing.T) {
	got := maskRuns(maskFrom(
		".##.",
		"####",
		"####",
		"#..#",
		"#..#",
	))
	want := []image.Rectangle{
		image.Rect(1, 0, 3, 1),
		image.Rect(0, 1, 4, 3),
		image.Rect(0, 3, 1, 5),
		image.Rect(3, 3, 4, 5),
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("rect %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestMaskRunsCoverExactlyTheVisiblePixels(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	m := image.NewAlpha(image.Rect(0, 0, 40, 30))
	for i := range m.Pix {
		if rng.Intn(3) > 0 {
			m.Pix[i] = 0xff
		}
	}
	covered := make([]int, len(m.Pix))
	for _, r := range maskRuns(m) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				covered[y*40+x]++
			}
		}
	}
	for i, n := range covered {
		if want := int(m.Pix[i] / 0xff); n != want {
			t.Fatalf("pixel %d covered %d times, want %d", i, n, want)
		}
	}
}

func TestMaskRectsScaleLikeTheCanvas(t *testing.T) {
	m := maskFrom(".#", "##")
	tests := []struct {
		w, h int
		want []image.Rectangle
	}{
		{2, 2, []image.Rectangle{image.Rect(1, 0, 2, 1), image.Rect(0, 1, 2, 2)}},
		{4, 4, []image.Rectangle{image.Rect(2, 0, 4, 2), image.Rect(0, 2, 4, 4)}},
		// A window manager may force another aspect ratio: the canvas is centered.
		{8, 4, []image.Rectangle{image.Rect(4, 0, 6, 2), image.Rect(2, 2, 6, 4)}},
		{3, 3, []image.Rectangle{image.Rect(2, 0, 3, 2), image.Rect(0, 2, 3, 3)}},
		{0, 4, nil},
	}
	for _, tc := range tests {
		got := maskRects(m, tc.w, tc.h)
		if len(got) != len(tc.want) {
			t.Errorf("%dx%d: got %v, want %v", tc.w, tc.h, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%dx%d: rect %d = %v, want %v", tc.w, tc.h, i, got[i], tc.want[i])
			}
		}
	}
}

func TestShaperClosesWithoutAnyMask(t *testing.T) {
	s := New()
	s.Set(nil)
	s.Set(nil)
	s.Close()
	s.Close()
}
