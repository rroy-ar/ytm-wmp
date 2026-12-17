//go:build !(linux || freebsd || netbsd || openbsd)

package winshape

import (
	"image"

	"github.com/rroy-ar/ytm-wmp/internal/skin"
)

// Shaper does nothing on this platform.
type Shaper struct{}

// New returns a no-op shaper.
func New() *Shaper { return &Shaper{} }

// Set does nothing.
func (*Shaper) Set(*image.Alpha) {}

// Close does nothing.
func (*Shaper) Close() {}

// Cursor does nothing on this platform.
type Cursor struct{}

// NewCursor returns a no-op cursor.
func NewCursor() *Cursor { return &Cursor{} }

// Set does nothing.
func (*Cursor) Set(*skin.Cursor) {}

// Close does nothing.
func (*Cursor) Close() {}
