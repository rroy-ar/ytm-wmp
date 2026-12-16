//go:build linux || freebsd || netbsd || openbsd

package winshape

import (
	"errors"
	"fmt"
	"image"
	"io"
	"log"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/shape"
	"github.com/jezek/xgb/xproto"
)

const (
	findInterval = 100 * time.Millisecond
	findTimeout  = 10 * time.Second
	// maxShapeRects stays below the core protocol's 256 KiB request limit.
	maxShapeRects = 30000
)

var xgbLoggerOnce sync.Once

// Shaper applies masks to this process's window from its own goroutine and X
// connection. It stays disconnected until the first mask arrives, so
// rectangular skins cost nothing.
type Shaper struct {
	masks chan *image.Alpha
	done  chan struct{}
	once  sync.Once
	wg    sync.WaitGroup
}

// New starts a shaper. Call Close to stop it.
func New() *Shaper {
	s := &Shaper{
		masks: make(chan *image.Alpha, 1),
		done:  make(chan struct{}),
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if err := s.run(); err != nil {
			slog.Warn("window shaping unavailable", "err", err)
		}
	}()
	return s
}

// Set queues a mask in canvas pixels, or nil for a plain rectangle. It never
// blocks: a newer mask replaces one that was not applied yet. It must be called
// from a single goroutine, and the mask must not be modified afterwards.
func (s *Shaper) Set(mask *image.Alpha) {
	select {
	case <-s.masks:
	default:
	}
	s.masks <- mask
}

// Close stops the shaper and waits for it.
func (s *Shaper) Close() {
	s.once.Do(func() { close(s.done) })
	s.wg.Wait()
}

func (s *Shaper) run() error {
	var mask *image.Alpha
	for mask == nil {
		select {
		case mask = <-s.masks:
		case <-s.done:
			return nil
		}
	}

	xgbLoggerOnce.Do(func() {
		xgb.Logger = log.New(io.Discard, "", 0)
	})
	conn, err := xgb.NewConn()
	if err != nil {
		return fmt.Errorf("connecting to X server: %w", err)
	}
	var watchDone chan struct{}
	defer func() {
		conn.Close()
		if watchDone != nil {
			<-watchDone
		}
	}()
	if err := shape.Init(conn); err != nil {
		return fmt.Errorf("SHAPE extension: %w", err)
	}

	win, err := s.waitForWindow(conn)
	if err != nil || win == 0 {
		return err
	}
	// Subscribe before reading the size so that no resize falls in between.
	if err := xproto.ChangeWindowAttributesChecked(conn, win, xproto.CwEventMask,
		[]uint32{xproto.EventMaskStructureNotify}).Check(); err != nil {
		return fmt.Errorf("watching window: %w", err)
	}
	geom, err := xproto.GetGeometry(conn, xproto.Drawable(win)).Reply()
	if err != nil {
		return fmt.Errorf("reading window size: %w", err)
	}
	size := image.Pt(int(geom.Width), int(geom.Height))

	sizes := make(chan image.Point)
	watchDone = make(chan struct{})
	go func() {
		defer close(watchDone)
		watchSize(conn, win, sizes, s.done)
	}()

	for {
		if err := apply(conn, win, mask, size); err != nil {
			slog.Debug("window shape not applied", "err", err)
		}
		select {
		case mask = <-s.masks:
		case next, ok := <-sizes:
			if !ok {
				return nil
			}
			size = next
		case <-s.done:
			return nil
		}
	}
}

// watchSize forwards size changes and closes sizes when the connection or the
// window goes away.
func watchSize(conn *xgb.Conn, win xproto.Window, sizes chan<- image.Point, done <-chan struct{}) {
	defer close(sizes)
	var last image.Point
	for {
		ev, xerr := conn.WaitForEvent()
		if ev == nil && xerr == nil {
			return
		}
		switch e := ev.(type) {
		case xproto.DestroyNotifyEvent:
			if e.Window == win {
				return
			}
		case xproto.ConfigureNotifyEvent:
			size := image.Pt(int(e.Width), int(e.Height))
			if e.Window != win || size == last {
				continue
			}
			last = size
			select {
			case sizes <- size:
			case <-done:
				return
			}
		}
	}
}

func apply(conn *xgb.Conn, win xproto.Window, mask *image.Alpha, size image.Point) error {
	if mask == nil {
		return shape.MaskChecked(conn, shape.SoSet, shape.SkBounding, win, 0, 0, xproto.PixmapNone).Check()
	}
	rects := maskRects(mask, size.X, size.Y)
	if len(rects) == 0 || len(rects) > maxShapeRects {
		return fmt.Errorf("unusable outline of %d rectangles", len(rects))
	}
	xrects := make([]xproto.Rectangle, len(rects))
	for i, r := range rects {
		xrects[i] = xproto.Rectangle{
			X: int16(r.Min.X), Y: int16(r.Min.Y),
			Width: uint16(r.Dx()), Height: uint16(r.Dy()),
		}
	}
	return shape.RectanglesChecked(conn, shape.SoSet, shape.SkBounding,
		xproto.ClipOrderingUnsorted, win, 0, 0, xrects).Check()
}

// waitForWindow polls until Ebitengine has mapped its window. It returns 0
// without an error when the shaper is closed first.
func (s *Shaper) waitForWindow(conn *xgb.Conn) (xproto.Window, error) {
	atom, err := xproto.InternAtom(conn, false, uint16(len("_NET_WM_PID")), "_NET_WM_PID").Reply()
	if err != nil {
		return 0, fmt.Errorf("interning _NET_WM_PID: %w", err)
	}
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	ticker := time.NewTicker(findInterval)
	defer ticker.Stop()
	timeout := time.NewTimer(findTimeout)
	defer timeout.Stop()
	for {
		if win := findWindow(conn, root, atom.Atom, uint32(os.Getpid())); win != 0 {
			return win, nil
		}
		select {
		case <-ticker.C:
		case <-timeout.C:
			return 0, errors.New("application window not found")
		case <-s.done:
			return 0, nil
		}
	}
}

// findWindow searches breadth-first for a visible window owned by pid. Reading
// the tree instead of _NET_CLIENT_LIST also works without a window manager.
func findWindow(conn *xgb.Conn, root xproto.Window, pidAtom xproto.Atom, pid uint32) xproto.Window {
	queue := []xproto.Window{root}
	for len(queue) > 0 {
		win := queue[0]
		queue = queue[1:]
		// Windows may vanish while we look; skip any that error out.
		prop, err := xproto.GetProperty(conn, false, win, pidAtom, xproto.AtomCardinal, 0, 1).Reply()
		if err == nil && prop.Format == 32 && len(prop.Value) >= 4 && xgb.Get32(prop.Value) == pid {
			attrs, err := xproto.GetWindowAttributes(conn, win).Reply()
			if err == nil && attrs.Class == xproto.WindowClassInputOutput && attrs.MapState == xproto.MapStateViewable {
				return win
			}
		}
		if tree, err := xproto.QueryTree(conn, win).Reply(); err == nil {
			queue = append(queue, tree.Children...)
		}
	}
	return 0
}
