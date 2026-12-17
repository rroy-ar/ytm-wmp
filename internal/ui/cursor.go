package ui

import (
	"image"
	"strings"

	"github.com/rroy-ar/ytm-wmp/internal/skin"
)

// WithCursorSetter enables the skin's own mouse cursors. fn receives a cursor
// image and the pixel that points whenever the cursor changes, or nil for the
// system cursor. It runs inside Update, so it must not block, and it must not
// modify the image.
func WithCursorSetter(fn func(img *image.NRGBA, hotspot image.Point)) GameOption {
	return func(g *Game) { g.cursorSetter = fn }
}

type cursorState struct {
	cursorSetter func(img *image.NRGBA, hotspot image.Point)
	cursor       *skin.Cursor
	// cursorHeld is set from the tick after a press until its release.
	cursorHeld bool
}

// syncCursor shows the cursor for the area under the pointer. A held button
// keeps the cursor of the area it was pressed on, like the drag it may start.
func (g *Game) syncCursor() {
	if g.cursorSetter == nil {
		return
	}
	held := g.cursorHeld && g.pointer.Pressed()
	g.cursorHeld = g.pointer.Pressed()
	pt := g.pointer.Position()
	if held || !pt.In(image.Rect(0, 0, WindowWidth, g.canvasHeight())) {
		return
	}
	c := g.skin.Cursor(g.cursorRole(pt, g.pointer.Hot()))
	if c == g.cursor {
		return
	}
	g.cursor = c
	if c == nil {
		g.cursorSetter(nil, image.Point{})
		return
	}
	g.cursorSetter(c.Image, c.Hotspot)
}

// cursorRole maps a canvas point and the widget there to the classic cursor
// areas. The format knows nothing of the browser, settings, or toasts, so those
// use the plain cursor of the panel they cover.
func (g *Game) cursorRole(pt image.Point, hot string) skin.CursorRole {
	_, onTitlebar := g.titlebarPanelAt(pt)
	onTitlebar = onTitlebar && hot == ""

	switch {
	case pt.Y < g.eqTop():
		if g.mainShaded() {
			return mainShadeCursorRole(hot)
		}
		if onTitlebar {
			return skin.CursorMainTitlebar
		}
		if hot == "" && pt.In(MainMarqueeBounds) {
			return skin.CursorMainSongName
		}
		return mainCursorRole(hot)
	case pt.Y < g.plTop():
		if onTitlebar {
			return skin.CursorEQTitlebar
		}
		return eqCursorRole(hot)
	default:
		switch {
		case hot == WidgetPlaylistClose:
			return skin.CursorPlaylistClose
		case hot == WidgetPlaylistShade:
			return skin.CursorPlaylistShade
		case hot == WidgetPlaylistScrollbar:
			return skin.CursorPlaylistScroll
		case g.plShaded():
			return skin.CursorMiniPlaylist
		case onTitlebar:
			return skin.CursorPlaylistTitlebar
		}
		return skin.CursorPlaylist
	}
}

func mainCursorRole(hot string) skin.CursorRole {
	switch hot {
	case WidgetMainMinimize:
		return skin.CursorMainMinimize
	case WidgetMainShade:
		return skin.CursorMainShade
	case WidgetMainClose:
		return skin.CursorMainClose
	case WidgetMainVolume, WidgetMainBalance:
		return skin.CursorMainVolumeBalance
	case WidgetMainPosition:
		return skin.CursorMainPosition
	}
	return skin.CursorMain
}

func mainShadeCursorRole(hot string) skin.CursorRole {
	switch hot {
	case WidgetMainMinimize:
		return skin.CursorMiniMainMinimize
	case WidgetMainShade:
		return skin.CursorMiniMainShade
	case WidgetMainClose:
		return skin.CursorMiniMainClose
	case WidgetMainShadePos:
		return skin.CursorMiniMainPosition
	}
	return skin.CursorMiniMain
}

func eqCursorRole(hot string) skin.CursorRole {
	switch {
	case hot == WidgetEQClose:
		return skin.CursorEQClose
	case hot == WidgetEQPreamp, hot == WidgetEQShadeVol, hot == WidgetEQShadeBal,
		strings.HasPrefix(hot, "eq.band."):
		return skin.CursorEQSlider
	}
	return skin.CursorEQ
}
