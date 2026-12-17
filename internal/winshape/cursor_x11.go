//go:build linux || freebsd || netbsd || openbsd

package winshape

import (
	"errors"
	"fmt"
	"image"
	"log/slog"
	"math"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/render"
	"github.com/jezek/xgb/xproto"

	"github.com/rroy-ar/ytm-wmp/internal/skin"
)

// maxCursorPixels keeps the upload below the core protocol's 256 KiB request
// limit.
const maxCursorPixels = 60000

// Cursor sets the mouse cursor of this process's window from its own goroutine
// and X connection. Ebitengine only touches the window's cursor when its shape
// or mode changes, so it must be left alone for the cursor to stay. Like Shaper,
// it stays disconnected until the first cursor arrives.
type Cursor struct {
	worker worker[*skin.Cursor]
}

// NewCursor starts a cursor setter. Call Close to stop it.
func NewCursor() *Cursor {
	c := &Cursor{}
	c.worker.start("custom cursors", c.run)
	return c
}

// Set queues a cursor, or nil for the system cursor. It never blocks: a newer
// cursor replaces one that was not applied yet. It must be called from a single
// goroutine, and the cursor must not be modified afterwards. The X server plays
// animations by itself.
func (c *Cursor) Set(cursor *skin.Cursor) { c.worker.set(cursor) }

// Close stops the setter and waits for it. The window keeps its last cursor.
func (c *Cursor) Close() { c.worker.close() }

func (c *Cursor) run() error {
	var next *skin.Cursor
	for next == nil {
		select {
		case next = <-c.worker.values:
		case <-c.worker.done:
			return nil
		}
	}

	conn, err := connect()
	if err != nil {
		return fmt.Errorf("connecting to X server: %w", err)
	}
	defer conn.Close()
	if err := render.Init(conn); err != nil {
		return fmt.Errorf("RENDER extension: %w", err)
	}
	format, err := argbFormat(conn)
	if err != nil {
		return err
	}
	win, err := waitForWindow(conn, c.worker.done)
	if err != nil || win == 0 {
		return err
	}

	for {
		if err := applyCursor(conn, win, format, next); err != nil {
			slog.Debug("cursor not applied", "err", err)
		}
		discardEvents(conn)
		select {
		case next = <-c.worker.values:
		case <-c.worker.done:
			return nil
		}
	}
}

// discardEvents drops what every client gets unasked, such as keyboard layout
// changes. Left unread, they would eventually fill xgb's queue and block it.
func discardEvents(conn *xgb.Conn) {
	for {
		if ev, err := conn.PollForEvent(); ev == nil && err == nil {
			return
		}
	}
}

// argbFormat finds the 32-bit format with alpha in the top byte, which every
// RENDER server has to offer.
func argbFormat(conn *xgb.Conn) (render.Pictformat, error) {
	// The server only offers what both sides know, so announce a version.
	if _, err := render.QueryVersion(conn, 0, 11).Reply(); err != nil {
		return 0, fmt.Errorf("RENDER version: %w", err)
	}
	formats, err := render.QueryPictFormats(conn).Reply()
	if err != nil {
		return 0, fmt.Errorf("RENDER formats: %w", err)
	}
	want := render.Directformat{
		RedShift: 16, RedMask: 0xff, GreenShift: 8, GreenMask: 0xff,
		BlueShift: 0, BlueMask: 0xff, AlphaShift: 24, AlphaMask: 0xff,
	}
	for _, f := range formats.Formats {
		if f.Type == render.PictTypeDirect && f.Depth == 32 && f.Direct == want {
			return f.Id, nil
		}
	}
	return 0, errors.New("RENDER has no ARGB32 format")
}

func applyCursor(conn *xgb.Conn, win xproto.Window, format render.Pictformat, c *skin.Cursor) error {
	cursor := xproto.Cursor(xproto.CursorNone)
	if c != nil {
		created, err := createCursor(conn, win, format, c)
		if err != nil {
			// Better the system cursor than one left over from another area.
			slog.Debug("cursor not created", "err", err)
		} else {
			cursor = created
			// The window keeps its own reference.
			defer xproto.FreeCursor(conn, cursor)
		}
	}
	return xproto.ChangeWindowAttributesChecked(conn, win, xproto.CwCursor, []uint32{uint32(cursor)}).Check()
}

func createCursor(conn *xgb.Conn, win xproto.Window, format render.Pictformat, c *skin.Cursor) (xproto.Cursor, error) {
	if len(c.Frames) == 1 {
		return createFrame(conn, win, format, c.Frames[0])
	}

	// Steps that repeat an image share its cursor.
	created := make(map[*image.NRGBA]xproto.Cursor)
	defer func() {
		// The animation keeps its own references.
		for _, frame := range created {
			xproto.FreeCursor(conn, frame)
		}
	}()
	elements := make([]render.Animcursorelt, len(c.Frames))
	for i, f := range c.Frames {
		frame, ok := created[f.Image]
		if !ok {
			var err error
			if frame, err = createFrame(conn, win, format, f); err != nil {
				return 0, fmt.Errorf("frame %d: %w", i, err)
			}
			created[f.Image] = frame
		}
		delay := min(max(f.Delay.Milliseconds(), 1), math.MaxInt32)
		elements[i] = render.Animcursorelt{Cursor: frame, Delay: uint32(delay)}
	}
	cursor, err := xproto.NewCursorId(conn)
	if err != nil {
		return 0, err
	}
	if err := render.CreateAnimCursorChecked(conn, cursor, elements).Check(); err != nil {
		return 0, fmt.Errorf("creating animation: %w", err)
	}
	return cursor, nil
}

func createFrame(conn *xgb.Conn, win xproto.Window, format render.Pictformat, f skin.CursorFrame) (xproto.Cursor, error) {
	size := f.Image.Rect.Size()
	if size.X <= 0 || size.Y <= 0 || size.X*size.Y > maxCursorPixels {
		return 0, fmt.Errorf("unusable cursor of %dx%d", size.X, size.Y)
	}
	pixmap, err := xproto.NewPixmapId(conn)
	if err != nil {
		return 0, err
	}
	gc, err := xproto.NewGcontextId(conn)
	if err != nil {
		return 0, err
	}
	picture, err := render.NewPictureId(conn)
	if err != nil {
		return 0, err
	}
	cursor, err := xproto.NewCursorId(conn)
	if err != nil {
		return 0, err
	}

	w, h := uint16(size.X), uint16(size.Y)
	if err := xproto.CreatePixmapChecked(conn, 32, pixmap, xproto.Drawable(win), w, h).Check(); err != nil {
		return 0, fmt.Errorf("creating pixmap: %w", err)
	}
	defer xproto.FreePixmap(conn, pixmap)
	if err := xproto.CreateGCChecked(conn, gc, xproto.Drawable(pixmap), 0, nil).Check(); err != nil {
		return 0, fmt.Errorf("creating graphics context: %w", err)
	}
	defer xproto.FreeGC(conn, gc)
	msbFirst := xproto.Setup(conn).ImageByteOrder == xproto.ImageOrderMSBFirst
	if err := xproto.PutImageChecked(conn, xproto.ImageFormatZPixmap, xproto.Drawable(pixmap), gc,
		w, h, 0, 0, 0, 32, argbPixels(f.Image, msbFirst)).Check(); err != nil {
		return 0, fmt.Errorf("uploading pixels: %w", err)
	}
	if err := render.CreatePictureChecked(conn, picture, xproto.Drawable(pixmap), format, 0, nil).Check(); err != nil {
		return 0, fmt.Errorf("creating picture: %w", err)
	}
	defer render.FreePicture(conn, picture)
	if err := render.CreateCursorChecked(conn, cursor, picture,
		uint16(f.Hotspot.X), uint16(f.Hotspot.Y)).Check(); err != nil {
		return 0, fmt.Errorf("creating cursor: %w", err)
	}
	return cursor, nil
}
