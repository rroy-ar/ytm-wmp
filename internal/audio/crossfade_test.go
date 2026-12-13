package audio

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"
	"testing/iotest"
	"time"
)

const (
	testFade       = 100 * time.Millisecond
	testFadeFrames = SampleRate / 10
)

// level returns n frames holding v on the left and -v on the right, so swapped
// channels show up as a wrong sign.
func level(v float32, n int) []byte {
	pcm := make([]byte, n*FrameSize)
	for i := range n {
		putFrame(pcm, i*FrameSize, v, -v)
	}
	return pcm
}

func source(parts ...[]byte) *chunkSource {
	return &chunkSource{data: bytes.Join(parts, nil), chunk: 1000}
}

// startReadAhead reads prefix bytes of chain and waits until the rest of the
// current track is buffered, as it is in practice long before the fade.
func startReadAhead(t *testing.T, chain *Chain, prefix int) []byte {
	t.Helper()
	head := make([]byte, prefix)
	if _, err := io.ReadFull(chain, head); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, ended := chain.tail.rest(); ended {
			return head
		}
		if time.Now().After(deadline) {
			t.Fatal("read-ahead did not reach the end of the track")
		}
	}
}

func wantLevels(t *testing.T, pcm []byte, from int, want func(i int) float64, n int) {
	t.Helper()
	for i := range n {
		l, r := frameAt(pcm, (from+i)*FrameSize)
		if w := want(i); math.Abs(float64(l)-w) > 1e-5 || l != -r {
			t.Fatalf("frame %d = (%v, %v), want ±%v", from+i, l, r, w)
		}
	}
}

func TestCrossfadeOverlapsMusicAndSkipsTrailingSilence(t *testing.T) {
	const music, next = 3 * testFadeFrames, 2 * testFadeFrames
	// 13 bytes leaves the read-ahead starting in the middle of a frame.
	for name, tc := range map[string]struct {
		prefix int
		wrap   func(io.Reader) io.Reader
	}{
		"aligned":     {8 * FrameSize, func(r io.Reader) io.Reader { return r }},
		"odd offsets": {13, iotest.HalfReader},
	} {
		t.Run(name, func(t *testing.T) {
			first := source(level(0.5, music), level(0.001, SampleRate), []byte{1, 2, 3})
			second := source(level(0.25, next))
			var splices []time.Duration
			chain := NewChain(first, func(at time.Duration) { splices = append(splices, at) })
			chain.SetNext(second, testFade)
			got := startReadAhead(t, chain, tc.prefix)
			rest, err := io.ReadAll(tc.wrap(chain))
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, rest...)

			const start = music - testFadeFrames
			if frames := len(got) / FrameSize; frames != start+next || len(got)%FrameSize != 0 {
				t.Fatalf("got %d bytes (%d frames), want %d frames", len(got), frames, start+next)
			}
			if len(splices) != 1 || splices[0] != framesToDuration(start) {
				t.Fatalf("splices = %v, want [%v]", splices, framesToDuration(start))
			}
			wantLevels(t, got, 0, func(int) float64 { return 0.5 }, start)
			wantLevels(t, got, start, func(i int) float64 {
				sin, cos := math.Sincos(math.Pi / 2 * (float64(i) + 0.5) / testFadeFrames)
				return 0.5*cos + 0.25*sin
			}, testFadeFrames)
			wantLevels(t, got, music, func(int) float64 { return 0.25 }, next-testFadeFrames)

			if err := chain.Close(); err != nil || first.closes.Load() != 1 || second.closes.Load() != 1 {
				t.Fatalf("Close = %v, closes = %d, %d", err, first.closes.Load(), second.closes.Load())
			}
		})
	}
}

// A preload that arrives late must shorten the fade instead of replaying audio.
func TestCrossfadeArmedLateUsesWhatIsLeft(t *testing.T) {
	const music, heard = testFadeFrames, testFadeFrames * 3 / 4
	chain := NewChain(source(level(0.5, music)), nil)
	got := make([]byte, (heard-1)*FrameSize)
	if _, err := io.ReadFull(chain, got); err != nil {
		t.Fatal(err)
	}
	chain.SetNext(source(level(0.25, music)), testFade)
	got = append(got, startReadAhead(t, chain, FrameSize)...)
	rest, _ := io.ReadAll(chain)
	got = append(got, rest...)
	if frames := len(got) / FrameSize; frames != heard+music {
		t.Fatalf("got %d frames, want %d", frames, heard+music)
	}
	wantLevels(t, got, music, func(int) float64 { return 0.25 }, heard)
}

func TestCrossfadeIntoTrackShorterThanFadeStillEndsCleanly(t *testing.T) {
	const music = 2 * testFadeFrames
	chain := NewChain(source(level(0.5, music)), nil)
	chain.SetNext(source(level(0.25, 10)), testFade)
	got := startReadAhead(t, chain, FrameSize)
	rest, err := io.ReadAll(chain)
	if err != nil {
		t.Fatal(err)
	}
	if frames := (len(got) + len(rest)) / FrameSize; frames != music {
		t.Fatalf("got %d frames, want the old track to finish at %d", frames, music)
	}
	if err := EndError(chain, chain.Close()); err != nil {
		t.Fatalf("EndError = %v", err)
	}
}

func TestClearNextAfterReadAheadKeepsTrackIntact(t *testing.T) {
	pcm := append(level(0.5, 2*testFadeFrames), level(0, 500)...)
	chain := NewChain(source(pcm), func(time.Duration) { t.Error("unexpected splice") })
	chain.SetNext(source(level(0.25, 10)), testFade)
	got := startReadAhead(t, chain, FrameSize)
	if !chain.ClearNext() {
		t.Fatal("ClearNext = false")
	}
	rest, _ := io.ReadAll(chain)
	if got = append(got, rest...); !bytes.Equal(got, pcm) {
		t.Fatalf("got %d bytes, want the track unchanged (%d)", len(got), len(pcm))
	}
}

func TestReadAheadReportsSourceErrorWithoutFading(t *testing.T) {
	readErr := errors.New("broken pipe")
	first := source(level(0.5, testFadeFrames))
	first.finalErr = readErr
	chain := NewChain(first, func(time.Duration) { t.Error("unexpected splice") })
	chain.SetNext(source(level(0.25, 10)), testFade)
	got, err := io.ReadAll(chain)
	if !errors.Is(err, readErr) || len(got) != testFadeFrames*FrameSize {
		t.Fatalf("got %d bytes, err %v; want all audio and the read error", len(got), err)
	}
	_ = chain.Close()
}

func TestChainCloseUnblocksReadAhead(t *testing.T) {
	src := newStalledSource(nil)
	chain := NewChain(src, nil)
	chain.SetNext(source(level(0.25, 10)), testFade)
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
}

func TestReadAheadIsBounded(t *testing.T) {
	src := &endlessSource{chunkSource: &chunkSource{}}
	ra := newReadAhead(src)
	done := make(chan struct{})
	go func() { ra.pump(); close(done) }()
	waitFor(t, func() bool { ra.mu.Lock(); defer ra.mu.Unlock(); return len(ra.buf) >= maxReadAhead })
	time.Sleep(10 * time.Millisecond)
	if n := src.read.Load(); n > maxReadAhead+readAheadChunk {
		t.Fatalf("read %d bytes ahead, want at most about %d", n, maxReadAhead)
	}
	ra.stop()
	<-done
}

type endlessSource struct{ *chunkSource }

func (s *endlessSource) Read(p []byte) (int, error) {
	s.read.Add(int64(len(p)))
	return len(p), nil
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
	}
}
