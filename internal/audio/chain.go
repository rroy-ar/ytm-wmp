package audio

import (
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"
)

// PrerollBytes is how much PCM (one second) Preroll callers should read ahead
// so a chained source has audio ready at the splice.
const PrerollBytes = SampleRate * FrameSize

// Chain is a Source that plays sources back to back as one uninterrupted PCM
// stream, so the player, EQ filters, and visualizer never stop between tracks.
// Sources either follow each other sample by sample or overlap in a crossfade.
//
// Chain owns every source handed to it. Err, Frames, and Close report on the
// source being read, so EndError classifies the last track of the chain.
type Chain struct {
	onSplice func(at time.Duration)

	mu     sync.Mutex
	cur    Source
	next   Source
	fade   time.Duration // overlap between cur and next
	tail   *readAhead    // reads cur ahead while a crossfade is planned
	ended  bool
	closed bool

	// Owned by the reading goroutine.
	delivered int64
	pad       int
	musicEnd  int64 // where the music of tail ends, in delivered bytes; 0 = unknown
	mixing    crossfade
	mixBuf    []byte
	mixed     []byte // part of mixBuf not yet delivered
	curErr    error  // cur ended while it was being mixed in

	retired   sync.WaitGroup
	done      chan struct{}
	doneOnce  sync.Once
	closeOnce sync.Once
	closeErr  error
}

// NewChain starts a chain with first. onSplice (optional) is called from the
// reading goroutine when the chain moves on to a source armed by SetNext; at is
// where the new source starts, as playback time since the start of the chain.
// The player buffers ahead, so at becomes audible only once the player's
// Position reaches it.
func NewChain(first Source, onSplice func(at time.Duration)) *Chain {
	return &Chain{cur: first, onSplice: onSplice, done: make(chan struct{})}
}

// SetNext arms src to follow the current source and takes ownership of it. With
// a fade, src starts that long before the music of the current source ends, and
// silence after that point is skipped; without one, src follows the last sample.
// It returns false, leaving src with the caller, when the chain already ended or
// another source is armed.
func (c *Chain) SetNext(src Source, fade time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended || c.closed || c.next != nil {
		return false
	}
	c.next, c.fade = src, fade
	return true
}

// ClearNext disarms and closes the source armed by SetNext. It returns false
// when there is none, including when the chain already moved on to it.
func (c *Chain) ClearNext() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.next == nil || c.closed {
		return false
	}
	c.retireLocked(c.next, false)
	c.next = nil
	return true
}

// HasNext reports whether a source is armed and not yet being read.
func (c *Chain) HasNext() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.next != nil
}

// Read reads the current source, continuing with the armed one at its end.
func (c *Chain) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		if c.pad > 0 {
			n := min(c.pad, len(p))
			clear(p[:n])
			c.pad -= n
			c.delivered += int64(n)
			return n, nil
		}

		src, fade, ended := c.source()
		if ended {
			c.end()
			return 0, io.EOF
		}
		if len(c.mixed) == 0 && c.mixing.active() {
			c.mix(src)
		}
		if len(c.mixed) > 0 {
			n := copy(p, c.mixed)
			c.mixed = c.mixed[n:]
			c.delivered += int64(n)
			return n, nil
		}

		limit := len(p)
		if t, ok := src.(*readAhead); ok && fade > 0 {
			if left, known := c.untilFade(t, fade); known {
				if left == 0 && c.startFade(t) {
					continue
				}
				if left > 0 {
					limit = int(min(left, int64(limit)))
				}
			}
		}

		// Never hold mu here: Close must be able to unblock a stalled read.
		n, err := 0, c.curErr
		if err == nil {
			n, err = src.Read(p[:limit])
		}
		c.delivered += int64(n)
		if err == nil {
			return n, nil
		}
		if !errors.Is(err, io.EOF) || !c.splice() {
			c.end()
			return n, err
		}
		if n > 0 {
			return n, nil
		}
	}
}

// source returns what to read the current track from and the fade to the armed
// track, if any. It starts reading ahead once a crossfade is planned.
func (c *Chain) source() (src io.Reader, fade time.Duration, ended bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended || c.closed {
		return nil, 0, true
	}
	if c.next != nil {
		fade = c.fade
	}
	if fade > 0 && c.tail == nil && !c.mixing.active() && c.curErr == nil {
		c.tail = newReadAhead(c.cur)
		c.musicEnd = 0
		c.retired.Go(c.tail.pump)
	}
	if c.tail != nil {
		return c.tail, fade, false
	}
	return c.cur, fade, false
}

// untilFade returns how many bytes to deliver before the crossfade starts. It
// is unknown until the current track has been read to its end.
func (c *Chain) untilFade(t *readAhead, fade time.Duration) (left int64, known bool) {
	rest, ok := t.rest()
	if !ok || len(rest) == 0 {
		return 0, false
	}
	// rest may start within a frame that is already partly delivered.
	skew := (FrameSize - c.delivered%FrameSize) % FrameSize
	if c.musicEnd == 0 {
		c.musicEnd = c.delivered + skew + int64(audibleLen(rest[min(skew, int64(len(rest))):]))
	}
	return max(skew, c.musicEnd-durationToBytes(fade)-c.delivered), true
}

// startFade moves on to the armed source, keeping the rest of the current one
// to be mixed into its beginning.
func (c *Chain) startFade(t *readAhead) bool {
	c.mu.Lock()
	if c.closed || c.next == nil {
		c.mu.Unlock()
		return false
	}
	c.advanceLocked()
	c.mu.Unlock()

	rest, _ := t.rest()
	rest = rest[:max(0, c.musicEnd-c.delivered)]
	c.mixing = crossfade{out: rest, total: len(rest) / FrameSize}
	c.notifySplice()
	return true
}

// mix prepares the next chunk of the running crossfade from src, the new track.
func (c *Chain) mix(src io.Reader) {
	if c.mixBuf == nil {
		c.mixBuf = make([]byte, mixFrames*FrameSize)
	}
	buf := c.mixBuf[:min(len(c.mixBuf), len(c.mixing.out))]
	n := 0
	for n < len(buf) && c.curErr == nil {
		var got int
		got, c.curErr = src.Read(buf[n:])
		n += got
	}
	clear(buf[n:]) // the new track is shorter than the crossfade
	c.mixing.mixInto(buf)
	c.mixed = buf
}

// splice moves on to the armed source at the end of the current one. A source
// that produced no audio is never spliced over: that is the stale-URL case,
// which playback has to retry.
func (c *Chain) splice() bool {
	c.mu.Lock()
	if c.closed || c.next == nil || c.cur.Frames() == 0 {
		c.ended = true
		c.mu.Unlock()
		return false
	}
	c.advanceLocked()
	c.mu.Unlock()

	// A source cut mid-frame would shift the channels of everything after it.
	if rem := int(c.delivered % FrameSize); rem > 0 {
		c.pad = FrameSize - rem
	}
	c.notifySplice()
	return true
}

func (c *Chain) advanceLocked() {
	c.retireLocked(c.cur, true)
	c.cur, c.next, c.tail = c.next, nil, nil
	c.curErr = nil
}

func (c *Chain) notifySplice() {
	if c.onSplice != nil {
		c.onSplice(framesToDuration((c.delivered + int64(c.pad)) / FrameSize))
	}
}

// retireLocked closes src in the background: reaping ffmpeg can take a moment
// and must stall neither the audio reader nor the playback actor.
// A source retired after playing to EOF should have exited cleanly; one dropped
// before its turn is killed, so its error means nothing.
func (c *Chain) retireLocked(src Source, played bool) {
	c.retired.Add(1)
	go func() {
		defer c.retired.Done()
		if err := src.Close(); err != nil && played {
			slog.Warn("track ended early; continuing with the next one", "err", err)
		}
	}()
}

func (c *Chain) end() {
	c.mu.Lock()
	c.ended = true
	c.mu.Unlock()
	c.doneOnce.Do(func() { close(c.done) })
}

// Close closes every source in the chain and returns the current one's error.
func (c *Chain) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		cur, next, tail := c.cur, c.next, c.tail
		c.next = nil
		c.mu.Unlock()

		if tail != nil {
			tail.stop()
		}
		c.closeErr = cur.Close()
		if next != nil {
			_ = next.Close()
		}
		c.retired.Wait()
		c.end()
	})
	return c.closeErr
}

func (c *Chain) current() Source {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

// Err reports the current source's non-EOF read error, if any.
func (c *Chain) Err() error { return c.current().Err() }

// Frames counts the PCM frames read from the current source.
func (c *Chain) Frames() int64 { return c.current().Frames() }

// Done is closed when the last source has ended or the chain was closed.
func (c *Chain) Done() <-chan struct{} { return c.done }

func framesToDuration(frames int64) time.Duration {
	secs := frames / SampleRate
	rem := frames % SampleRate
	return time.Duration(secs)*time.Second + time.Duration(rem)*time.Second/SampleRate
}

// Preroll reads up to n bytes of src ahead and returns a Source that replays
// them first. It proves the stream really delivers audio (ErrNoAudio otherwise)
// and hides ffmpeg's startup latency. On error src stays with the caller.
func Preroll(src Source, n int) (Source, error) {
	head := make([]byte, 0, n)
	var readErr error
	for empty := 0; len(head) < n && readErr == nil; {
		var got int
		got, readErr = src.Read(head[len(head):n])
		head = head[:len(head)+got]
		if got > 0 {
			empty = 0
		} else if empty++; empty >= maxZeroReads && readErr == nil {
			readErr = io.ErrNoProgress
		}
	}
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return nil, readErr
	}
	if src.Frames() == 0 {
		return nil, ErrNoAudio
	}
	return &prerolledSource{Source: src, head: head, headErr: readErr, done: make(chan struct{})}, nil
}

type prerolledSource struct {
	Source
	head    []byte
	headErr error

	// The wrapped source may have hit EOF during the preroll, long before the
	// replayed head is consumed, so its own Done cannot be exposed.
	done     chan struct{}
	doneOnce sync.Once
}

func (s *prerolledSource) Read(p []byte) (int, error) {
	if len(s.head) > 0 {
		n := copy(p, s.head)
		s.head = s.head[n:]
		return n, nil
	}
	n, err := 0, s.headErr
	if err == nil {
		n, err = s.Source.Read(p)
	}
	if err != nil {
		s.finish()
	}
	return n, err
}

func (s *prerolledSource) Close() error {
	err := s.Source.Close()
	s.finish()
	return err
}

func (s *prerolledSource) Done() <-chan struct{} { return s.done }

func (s *prerolledSource) finish() {
	s.doneOnce.Do(func() { close(s.done) })
}
