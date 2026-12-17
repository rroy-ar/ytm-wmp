//go:build linux || freebsd || netbsd || openbsd

package winshape

import (
	"io"
	"log"
	"log/slog"
	"sync"

	"github.com/jezek/xgb"
)

var xgbLoggerOnce sync.Once

// worker runs one X client goroutine that is fed with the latest value.
type worker[T any] struct {
	values chan T
	done   chan struct{}
	once   sync.Once
	wg     sync.WaitGroup
}

// start launches run, whose error means the named feature is unavailable.
func (w *worker[T]) start(feature string, run func() error) {
	w.values = make(chan T, 1)
	w.done = make(chan struct{})
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		if err := run(); err != nil {
			slog.Warn(feature+" unavailable", "err", err)
		}
	}()
}

// set never blocks: a newer value replaces one that was not applied yet. It must
// be called from a single goroutine.
func (w *worker[T]) set(v T) {
	select {
	case <-w.values:
	default:
	}
	w.values <- v
}

// close stops the goroutine and waits for it.
func (w *worker[T]) close() {
	w.once.Do(func() { close(w.done) })
	w.wg.Wait()
}

func connect() (*xgb.Conn, error) {
	xgbLoggerOnce.Do(func() {
		xgb.Logger = log.New(io.Discard, "", 0)
	})
	return xgb.NewConn()
}
