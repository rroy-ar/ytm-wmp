//go:build !(linux || freebsd || netbsd || openbsd)

package winshape

import "image"

// Shaper does nothing on this platform.
type Shaper struct{}

// New returns a no-op shaper.
func New() *Shaper { return &Shaper{} }

// Set does nothing.
func (*Shaper) Set(*image.Alpha) {}

// Close does nothing.
func (*Shaper) Close() {}
