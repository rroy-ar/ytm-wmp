package audio

import (
	"encoding/binary"
	"io"
	"math"
	"sync"
	"time"
)

const (
	// silencePeak (about -50 dBFS) is the sample level below which the end of a
	// track counts as silence, so that a crossfade overlaps music, not silence.
	silencePeak = 0.003
	// maxReadAhead bounds how far readAhead reads ahead when a track turns out to
	// be much longer than its metadata says.
	maxReadAhead   = 60 * SampleRate * FrameSize
	readAheadChunk = 4096 * FrameSize
	mixFrames      = 1024
)

// readAhead reads the rest of a source ahead of the player. Where the music of a
// track ends, and so where its crossfade starts, is only known once the whole
// track has been read.
type readAhead struct {
	src Source

	mu      sync.Mutex
	cond    *sync.Cond
	buf     []byte // read from src but not yet delivered
	err     error  // final error of src, io.EOF included
	stopped bool
}

func newReadAhead(src Source) *readAhead {
	t := &readAhead{src: src}
	t.cond = sync.NewCond(&t.mu)
	return t
}

// pump fills the buffer until src ends or stop is called.
func (t *readAhead) pump() {
	chunk := make([]byte, readAheadChunk)
	for {
		n, err := t.src.Read(chunk)
		t.mu.Lock()
		t.buf = append(t.buf, chunk[:n]...)
		t.err = err
		t.cond.Broadcast()
		for err == nil && len(t.buf) >= maxReadAhead && !t.stopped {
			t.cond.Wait()
		}
		done := err != nil || t.stopped
		t.mu.Unlock()
		if done {
			return
		}
	}
}

// stop releases a pump waiting for room; closing src ends one that is reading.
func (t *readAhead) stop() {
	t.mu.Lock()
	t.stopped = true
	t.cond.Broadcast()
	t.mu.Unlock()
}

// Read blocks until there is something to deliver or src has ended.
func (t *readAhead) Read(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.buf) == 0 && t.err == nil && !t.stopped {
		t.cond.Wait()
	}
	if len(t.buf) == 0 {
		if t.err != nil {
			return 0, t.err
		}
		return 0, io.EOF
	}
	n := copy(p, t.buf)
	t.buf = t.buf[n:]
	t.cond.Broadcast()
	return n, nil
}

// rest returns the undelivered audio once src has ended cleanly.
func (t *readAhead) rest() ([]byte, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf, t.err == io.EOF
}

// audibleLen returns how many bytes of pcm, which must start on a frame
// boundary, are left after dropping the silence at its end.
func audibleLen(pcm []byte) int {
	end := len(pcm) - len(pcm)%FrameSize
	for ; end > 0; end -= FrameSize {
		l, r := frameAt(pcm, end-FrameSize)
		if max(math.Abs(float64(l)), math.Abs(float64(r))) >= silencePeak {
			break
		}
	}
	return end
}

// crossfade is an overlap in progress: out is what remains of the old track.
type crossfade struct {
	out   []byte
	pos   int // frames mixed so far
	total int
}

func (f *crossfade) active() bool { return len(f.out) > 0 }

// mixInto fades the old track out and in, which holds the start of the new
// track, in. The equal-power curve keeps the loudness steady.
func (f *crossfade) mixInto(in []byte) {
	for off := 0; off < len(in); off += FrameSize {
		sin, cos := math.Sincos(math.Pi / 2 * (float64(f.pos) + 0.5) / float64(f.total))
		ol, or := frameAt(f.out, off)
		nl, nr := frameAt(in, off)
		putFrame(in, off, ol*float32(cos)+nl*float32(sin), or*float32(cos)+nr*float32(sin))
		f.pos++
	}
	if f.out = f.out[len(in):]; len(f.out) == 0 {
		f.out = nil // release the read-ahead buffer
	}
}

func frameAt(pcm []byte, off int) (l, r float32) {
	return math.Float32frombits(binary.LittleEndian.Uint32(pcm[off:])),
		math.Float32frombits(binary.LittleEndian.Uint32(pcm[off+4:]))
}

func putFrame(pcm []byte, off int, l, r float32) {
	binary.LittleEndian.PutUint32(pcm[off:], math.Float32bits(l))
	binary.LittleEndian.PutUint32(pcm[off+4:], math.Float32bits(r))
}

func durationToBytes(d time.Duration) int64 {
	return int64(d) * SampleRate / int64(time.Second) * FrameSize
}
