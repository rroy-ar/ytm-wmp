package audio

import (
	"bytes"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

// chunkSource serves data in fixed chunks and mirrors ffmpegSource's counters.
type chunkSource struct {
	data     []byte
	chunk    int
	finalErr error // returned instead of io.EOF
	closeErr error

	read   atomic.Int64
	closes atomic.Int32
}

func (s *chunkSource) Read(p []byte) (int, error) {
	if len(s.data) == 0 {
		if s.finalErr != nil {
			return 0, s.finalErr
		}
		return 0, io.EOF
	}
	n := min(len(p), len(s.data), s.chunk)
	copy(p, s.data[:n])
	s.data = s.data[n:]
	s.read.Add(int64(n))
	return n, nil
}

func (s *chunkSource) Close() error          { s.closes.Add(1); return s.closeErr }
func (s *chunkSource) Err() error            { return s.finalErr }
func (s *chunkSource) Frames() int64         { return s.read.Load() / FrameSize }
func (s *chunkSource) Done() <-chan struct{} { return nil }

func pcmOf(b byte, n int) []byte { return bytes.Repeat([]byte{b}, n) }

func isDone(src Source) bool {
	select {
	case <-src.Done():
		return true
	default:
		return false
	}
}

func TestChainSplicesSourcesWithoutInsertingOrDroppingSamples(t *testing.T) {
	first := &chunkSource{data: pcmOf(1, 100*FrameSize), chunk: 24}
	second := &chunkSource{data: pcmOf(2, 50*FrameSize), chunk: 56}
	var splices []time.Duration
	chain := NewChain(first, func(at time.Duration) { splices = append(splices, at) })
	if !chain.SetNext(second, 0) {
		t.Fatal("SetNext = false, want true")
	}
	if chain.SetNext(&chunkSource{}, 0) {
		t.Fatal("second SetNext = true, want false while one is armed")
	}

	got, err := io.ReadAll(chain)
	if err != nil {
		t.Fatalf("ReadAll = %v", err)
	}
	want := append(pcmOf(1, 100*FrameSize), pcmOf(2, 50*FrameSize)...)
	if !bytes.Equal(got, want) {
		t.Fatalf("chained PCM differs from first+second (len %d, want %d)", len(got), len(want))
	}
	if len(splices) != 1 || splices[0] != framesToDuration(100) {
		t.Fatalf("splices = %v, want [%v]", splices, framesToDuration(100))
	}
	if !isDone(chain) {
		t.Fatal("Done not closed after the last source ended")
	}
	if chain.SetNext(&chunkSource{}, 0) {
		t.Fatal("SetNext after the chain ended = true, want false")
	}
	if chain.Frames() != 50 {
		t.Fatalf("Frames = %d, want the last source's 50", chain.Frames())
	}

	if err := chain.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	if first.closes.Load() != 1 || second.closes.Load() != 1 {
		t.Fatalf("closes = %d, %d, want 1, 1", first.closes.Load(), second.closes.Load())
	}
}

func TestChainPadsPartialFrameBeforeSplice(t *testing.T) {
	first := &chunkSource{data: pcmOf(1, 2*FrameSize+3), chunk: 64}
	second := &chunkSource{data: pcmOf(2, FrameSize), chunk: 64}
	var at time.Duration
	chain := NewChain(first, func(d time.Duration) { at = d })
	chain.SetNext(second, 0)

	got, err := io.ReadAll(chain)
	if err != nil {
		t.Fatal(err)
	}
	want := append(pcmOf(1, 2*FrameSize+3), pcmOf(0, FrameSize-3)...)
	want = append(want, pcmOf(2, FrameSize)...)
	if !bytes.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if at != framesToDuration(3) {
		t.Fatalf("splice at %v, want %v", at, framesToDuration(3))
	}
}

func TestChainDoesNotSpliceOverFailedSource(t *testing.T) {
	readErr := errors.New("broken pipe")
	for name, first := range map[string]*chunkSource{
		"no audio (stale URL)": {chunk: 64},
		"read error":           {data: pcmOf(1, FrameSize), chunk: 64, finalErr: readErr},
	} {
		t.Run(name, func(t *testing.T) {
			next := &chunkSource{data: pcmOf(2, FrameSize), chunk: 64}
			chain := NewChain(first, func(time.Duration) { t.Error("unexpected splice") })
			chain.SetNext(next, 0)
			_, _ = io.ReadAll(chain)

			err := EndError(chain, chain.Close())
			if first.finalErr != nil && !errors.Is(err, readErr) {
				t.Fatalf("EndError = %v, want read error", err)
			}
			if first.finalErr == nil && !errors.Is(err, ErrNoAudio) {
				t.Fatalf("EndError = %v, want ErrNoAudio", err)
			}
			if next.read.Load() != 0 || next.closes.Load() != 1 {
				t.Fatalf("next read=%d closes=%d, want 0, 1", next.read.Load(), next.closes.Load())
			}
		})
	}
}

func TestChainClearNext(t *testing.T) {
	first := &chunkSource{data: pcmOf(1, FrameSize), chunk: 64}
	next := &chunkSource{data: pcmOf(2, FrameSize), chunk: 64}
	chain := NewChain(first, nil)
	if chain.ClearNext() {
		t.Fatal("ClearNext with nothing armed = true")
	}
	chain.SetNext(next, 0)
	if !chain.ClearNext() {
		t.Fatal("ClearNext = false, want true")
	}
	got, _ := io.ReadAll(chain)
	if !bytes.Equal(got, pcmOf(1, FrameSize)) {
		t.Fatalf("got %v, want only the first source", got)
	}
	_ = chain.Close()
	if next.closes.Load() != 1 {
		t.Fatalf("cleared source closes = %d, want 1", next.closes.Load())
	}

	// Once the reader moved on, the armed source can no longer be taken back.
	chain = NewChain(&chunkSource{data: pcmOf(1, FrameSize), chunk: 64}, nil)
	chain.SetNext(&chunkSource{data: pcmOf(2, FrameSize), chunk: 64}, 0)
	_, _ = io.ReadFull(chain, make([]byte, 2*FrameSize))
	if chain.ClearNext() {
		t.Fatal("ClearNext after the splice = true, want false")
	}
	_ = chain.Close()
}

func TestChainCloseUnblocksStalledRead(t *testing.T) {
	src := newStalledSource(nil)
	chain := NewChain(src, nil)
	errCh := make(chan error, 1)
	go func() {
		_, err := chain.Read(make([]byte, FrameSize))
		errCh <- err
	}()
	<-src.reading
	_ = chain.Close()
	if err := waitPlayback(t, errCh); !errors.Is(err, io.EOF) {
		t.Fatalf("Read after Close = %v, want io.EOF", err)
	}
	if !isDone(chain) {
		t.Fatal("Done not closed after Close")
	}
}

func TestPrerollReplaysHeadAndReportsMissingAudio(t *testing.T) {
	data := make([]byte, 40*FrameSize)
	for i := range data {
		data[i] = byte(i)
	}
	// 10 frames: preroll stops mid-stream; 100: it runs into EOF.
	for _, frames := range []int{10, 100} {
		src, err := Preroll(&chunkSource{data: data, chunk: 24}, frames*FrameSize)
		if err != nil {
			t.Fatalf("Preroll(%d frames) = %v", frames, err)
		}
		if isDone(src) {
			t.Fatal("Done closed before the replayed head was read")
		}
		got, err := io.ReadAll(src)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("replayed %d bytes, err %v; want all %d unchanged", len(got), err, len(data))
		}
		if !isDone(src) {
			t.Fatal("Done not closed at EOF")
		}
	}

	if _, err := Preroll(&chunkSource{chunk: 24}, FrameSize); !errors.Is(err, ErrNoAudio) {
		t.Fatalf("Preroll of an empty stream = %v, want ErrNoAudio", err)
	}
}
