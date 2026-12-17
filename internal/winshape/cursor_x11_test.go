//go:build linux || freebsd || netbsd || openbsd

package winshape

import (
	"image"
	"image/color"
	"os"
	"testing"
	"time"

	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
)

// TestLiveCursor reads the cursor back from the X server. It maps a small window
// under the pointer, so run it on a virtual display:
//
//	YTM_LIVE=1 xvfb-run -a go test -run TestLiveCursor ./internal/winshape
func TestLiveCursor(t *testing.T) {
	if os.Getenv("YTM_LIVE") != "1" {
		t.Skip("set YTM_LIVE=1 to test against an X server")
	}
	conn, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := xfixes.Init(conn); err != nil {
		t.Fatal(err)
	}
	if _, err := xfixes.QueryVersion(conn, 4, 0).Reply(); err != nil {
		t.Fatal(err)
	}

	screen := xproto.Setup(conn).DefaultScreen(conn)
	pointer, err := xproto.QueryPointer(conn, screen.Root).Reply()
	if err != nil {
		t.Fatal(err)
	}
	win, err := xproto.NewWindowId(conn)
	if err != nil {
		t.Fatal(err)
	}
	if err := xproto.CreateWindowChecked(conn, screen.RootDepth, win, screen.Root,
		pointer.RootX-5, pointer.RootY-5, 10, 10, 0, xproto.WindowClassInputOutput,
		screen.RootVisual, xproto.CwOverrideRedirect, []uint32{1}).Check(); err != nil {
		t.Fatal(err)
	}
	atom, err := xproto.InternAtom(conn, false, uint16(len("_NET_WM_PID")), "_NET_WM_PID").Reply()
	if err != nil {
		t.Fatal(err)
	}
	pid := uint32(os.Getpid())
	xproto.ChangeProperty(conn, xproto.PropModeReplace, win, atom.Atom, xproto.AtomCardinal, 32, 1,
		[]byte{byte(pid), byte(pid >> 8), byte(pid >> 16), byte(pid >> 24)})
	if err := xproto.MapWindowChecked(conn, win).Check(); err != nil {
		t.Fatal(err)
	}

	current := func() *xfixes.GetCursorImageReply {
		t.Helper()
		reply, err := xfixes.GetCursorImage(conn).Reply()
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	waitFor := func(what string, ok func(*xfixes.GetCursorImageReply) bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			got := current()
			if ok(got) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: cursor is still %dx%d, hotspot (%d,%d)", what, got.Width, got.Height, got.Xhot, got.Yhot)
			}
		}
	}

	c := NewCursor()
	defer c.Close()
	for i, col := range []color.NRGBA{{R: 0xff, A: 0xff}, {B: 0xff, A: 0x80}} {
		img := image.NewNRGBA(image.Rect(0, 0, 32, 20))
		img.SetNRGBA(3, 2, col)
		hot := image.Pt(7+i, 4)
		want := [...]uint32{0xffff0000, 0x80000080}[i]
		c.Set(img, hot)
		waitFor("custom cursor", func(r *xfixes.GetCursorImageReply) bool {
			return r.Width == 32 && r.Height == 20 && image.Pt(int(r.Xhot), int(r.Yhot)) == hot &&
				r.CursorImage[2*32+3] == want && r.CursorImage[0] == 0
		})
	}
	c.Set(nil, image.Point{})
	waitFor("system cursor", func(r *xfixes.GetCursorImageReply) bool {
		return r.Width != 32 || r.Height != 20
	})
}
