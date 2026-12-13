package playback

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rroy-ar/ytm-wmp/internal/audio"
	"github.com/rroy-ar/ytm-wmp/internal/model"
)

// gatedSource delivers two seconds of PCM, then stalls until finish or Close.
type gatedSource struct {
	id       string
	left     int
	read     atomic.Int64
	finished chan struct{}
	closed   chan struct{}
	finOnce  sync.Once
	clsOnce  sync.Once
}

const gatedSourceLen = 2 * time.Second

func newGatedSource(id string) *gatedSource {
	return &gatedSource{
		id:       id,
		left:     int(gatedSourceLen/time.Second) * audio.SampleRate * audio.FrameSize,
		finished: make(chan struct{}),
		closed:   make(chan struct{}),
	}
}

func (s *gatedSource) Read(p []byte) (int, error) {
	if s.left == 0 {
		select {
		case <-s.finished:
		case <-s.closed:
		}
		return 0, io.EOF
	}
	n := min(len(p), s.left)
	s.left -= n
	s.read.Add(int64(n))
	return n, nil
}

func (s *gatedSource) finish()               { s.finOnce.Do(func() { close(s.finished) }) }
func (s *gatedSource) Close() error          { s.clsOnce.Do(func() { close(s.closed) }); return nil }
func (s *gatedSource) Err() error            { return nil }
func (s *gatedSource) Frames() int64         { return s.read.Load() / audio.FrameSize }
func (s *gatedSource) Done() <-chan struct{} { return s.closed }

func (s *gatedSource) isClosed() bool {
	select {
	case <-s.closed:
		return true
	default:
		return false
	}
}

// gatedOpener opens a gatedSource per call and remembers them by track ID.
type gatedOpener struct {
	mu     sync.Mutex
	opened []*gatedSource
	empty  map[string]int   // track ID -> opens that yield no audio
	errs   map[string]error // track ID -> error for the first open
}

func (o *gatedOpener) Open(_ context.Context, url string, _ time.Duration) (audio.Source, error) {
	id := url[strings.LastIndex(url, "/")+1:]
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.errs[id]; err != nil {
		delete(o.errs, id)
		return nil, err
	}
	src := newGatedSource(id)
	if o.empty[id] > 0 {
		o.empty[id]--
		src.left = 0
		src.finish()
	}
	o.opened = append(o.opened, src)
	return src, nil
}

func (o *gatedOpener) ids() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	var ids []string
	for _, s := range o.opened {
		ids = append(ids, s.id)
	}
	return strings.Join(ids, " ")
}

func (o *gatedOpener) last(id string) *gatedSource {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := len(o.opened) - 1; i >= 0; i-- {
		if o.opened[i].id == id {
			return o.opened[i]
		}
	}
	return nil
}

// readingSink reads the stream as fast as it can, like a player with an endless
// buffer, while the test controls what has been heard through setPosition.
type readingSink struct {
	*fakeSink
	chain atomic.Pointer[audio.Chain]
	plays atomic.Int32
}

func (s *readingSink) Play(ctx context.Context, src audio.Source) error {
	s.plays.Add(1)
	s.chain.Store(src.(*audio.Chain))
	stop := context.AfterFunc(ctx, func() { _ = src.Close() })
	defer stop()
	_, err := io.Copy(io.Discard, struct{ io.Reader }{src})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

type gaplessRig struct {
	t        *testing.T
	ctrl     *Controller
	resolver *fakeResolver
	opener   *gatedOpener
	sink     *readingSink
}

func newGaplessRig(t *testing.T, opts ...Option) *gaplessRig {
	t.Helper()
	r := &gaplessRig{
		t:        t,
		resolver: newFakeResolver(),
		opener:   &gatedOpener{empty: map[string]int{}, errs: map[string]error{}},
		sink:     &readingSink{fakeSink: newFakeSink()},
	}
	opts = append([]Option{WithTickInterval(2 * time.Millisecond)}, opts...)
	r.ctrl = NewController(r.resolver, r.opener, r.sink, opts...)
	ctx, cancel := context.WithCancel(context.Background())
	go r.ctrl.Run(ctx)
	t.Cleanup(func() {
		cancel()
		waitDone(t, r.ctrl)
		for _, src := range r.opener.opened {
			if !src.isClosed() {
				t.Errorf("source %q leaked: not closed after shutdown", src.id)
			}
		}
	})
	return r
}

func (r *gaplessRig) play(ids ...string) {
	r.t.Helper()
	var tracks []model.Track
	for _, id := range ids {
		tracks = append(tracks, model.Track{ID: id, Title: id, Duration: 100 * time.Second})
	}
	r.ctrl.Send(SetQueue{Tracks: tracks, AutoPlay: true})
	waitTrackPlaying(r.t, r.ctrl, ids[0])
}

// armNext moves near the end of the current track, waits until wantID is armed
// on the chain, and rewinds to one second before the splice point.
func (r *gaplessRig) armNext(wantID string) {
	r.t.Helper()
	r.sink.setPosition(90 * time.Second)
	waitCondition(r.t, func() bool {
		src := r.opener.last(wantID)
		return src != nil && src.Frames() > 0 && r.sink.chain.Load().HasNext()
	}, func() string { return "opened: " + r.opener.ids() })
	r.sink.setPosition(gatedSourceLen - time.Second)
}

// splice ends track id and waits until the player reads its armed successor.
func (r *gaplessRig) splice(id string) {
	r.t.Helper()
	chain := r.sink.chain.Load()
	r.opener.last(id).finish()
	waitCondition(r.t, func() bool { return !chain.HasNext() })
	time.Sleep(20 * time.Millisecond) // let the actor handle the splice message
}

func (r *gaplessRig) drainEvents() []Event { return drainAll(r.ctrl.Events()) }

func (r *gaplessRig) assertUninterrupted(events []Event) {
	r.t.Helper()
	for _, ev := range events {
		if sc, ok := ev.(StateChanged); ok {
			r.t.Fatalf("state changed %s -> %s during a gapless advance", sc.From, sc.To)
		}
	}
	if got := r.sink.plays.Load(); got != 1 {
		r.t.Fatalf("sink.Play calls = %d, want 1 (same player across tracks)", got)
	}
}

func TestGaplessSwitchesTrackOnlyWhenSpliceIsAudible(t *testing.T) {
	r := newGaplessRig(t)
	r.play("a", "b", "c")
	r.drainEvents()

	r.armNext("b")
	r.splice("a")
	if snap := r.ctrl.Snapshot(); snap.Track.ID != "a" || snap.Position != time.Second {
		t.Fatalf("before the splice is audible: track %q at %v, want a at 1s", snap.Track.ID, snap.Position)
	}

	r.sink.setPosition(gatedSourceLen + 3*time.Second)
	waitTrackPlaying(t, r.ctrl, "b")
	if snap := r.ctrl.Snapshot(); snap.Index != 1 || snap.Position != 3*time.Second {
		t.Fatalf("after the splice: index %d at %v, want 1 at 3s", snap.Index, snap.Position)
	}
	events := r.drainEvents()
	r.assertUninterrupted(events)
	if len(events) != 1 || events[0].(TrackChanged).Track.ID != "b" {
		t.Fatalf("events = %+v, want one TrackChanged to b", events)
	}

	// Seeking in a spliced track reopens that track at the right offset.
	r.ctrl.Send(SeekRelative{Delta: 10 * time.Second})
	waitCondition(t, func() bool {
		return r.opener.ids() == "a b b" && r.ctrl.Snapshot().State == StatePlaying
	})
	if pos := r.ctrl.Snapshot().Position; pos != 13*time.Second {
		t.Fatalf("position after seek = %v, want 13s", pos)
	}
}

func TestGaplessChainsSeveralTracks(t *testing.T) {
	r := newGaplessRig(t)
	r.play("a", "b", "c")
	r.drainEvents()

	r.armNext("b")
	r.splice("a")
	r.sink.setPosition(gatedSourceLen)
	waitTrackPlaying(t, r.ctrl, "b")

	r.sink.setPosition(gatedSourceLen + 90*time.Second)
	waitCondition(t, func() bool { return r.opener.last("c") != nil && r.sink.chain.Load().HasNext() })
	r.sink.setPosition(2*gatedSourceLen - time.Second)
	r.splice("b")
	r.sink.setPosition(2*gatedSourceLen + time.Second)
	waitTrackPlaying(t, r.ctrl, "c")
	if pos := r.ctrl.Snapshot().Position; pos != time.Second {
		t.Fatalf("position in third track = %v, want 1s", pos)
	}
	r.assertUninterrupted(r.drainEvents())

	r.opener.last("c").finish()
	waitState(t, r.ctrl, StateEnded)
}

func TestGaplessQueueEditBeforeSpliceReplacesPreload(t *testing.T) {
	r := newGaplessRig(t)
	r.play("a", "b", "c")
	r.armNext("b")
	stale := r.opener.last("b")

	r.ctrl.Send(RemoveIndices{Indices: []int{1}})
	waitCondition(t, stale.isClosed)

	r.armNext("c")
	r.splice("a")
	r.sink.setPosition(gatedSourceLen)
	waitTrackPlaying(t, r.ctrl, "c")
	r.assertUninterrupted(nil)
}

func TestGaplessQueueEditAfterSpliceFallsBackToNewNextTrack(t *testing.T) {
	r := newGaplessRig(t)
	r.play("a", "b", "c")
	r.armNext("b")
	r.splice("a")

	// The player already buffered b, but the listener still hears a.
	r.ctrl.Send(RemoveIndices{Indices: []int{1}})
	waitCondition(t, func() bool { return len(r.ctrl.Snapshot().Queue) == 2 })
	if id := r.ctrl.Snapshot().Track.ID; id != "a" {
		t.Fatalf("track = %q, want a until the splice is audible", id)
	}
	r.sink.setPosition(gatedSourceLen)
	waitTrackPlaying(t, r.ctrl, "c")
	if got := r.opener.ids(); got != "a b c" {
		t.Fatalf("opened %q, want a b c", got)
	}
}

func TestGaplessUnrelatedQueueEditAfterSpliceKeepsPlaying(t *testing.T) {
	r := newGaplessRig(t)
	r.play("a", "b")
	r.drainEvents()
	r.armNext("b")
	r.splice("a")

	r.ctrl.Send(Enqueue{Tracks: []model.Track{{ID: "z"}}})
	waitCondition(t, func() bool { return len(r.ctrl.Snapshot().Queue) == 3 })
	r.sink.setPosition(gatedSourceLen)
	waitTrackPlaying(t, r.ctrl, "b")
	r.assertUninterrupted(r.drainEvents())
}

func TestGaplessRepeatOneLoopsAndSignalsPositionReset(t *testing.T) {
	r := newGaplessRig(t)
	r.ctrl.Send(SetRepeat{Mode: RepeatOne})
	r.play("a", "b")
	r.drainEvents()
	seq := r.ctrl.Snapshot().SeekSeq
	first := r.opener.last("a")

	r.sink.setPosition(90 * time.Second)
	waitCondition(t, func() bool { return r.opener.last("a") != first && r.sink.chain.Load().HasNext() })
	r.sink.setPosition(gatedSourceLen - time.Second)
	first.finish()
	r.sink.setPosition(gatedSourceLen + time.Second)
	waitCondition(t, func() bool { return r.ctrl.Snapshot().SeekSeq == seq+1 })
	if snap := r.ctrl.Snapshot(); snap.Index != 0 || snap.Position != time.Second {
		t.Fatalf("after loop: index %d at %v, want 0 at 1s", snap.Index, snap.Position)
	}
	r.assertUninterrupted(r.drainEvents())
}

func TestGaplessRadioAutoplayEnqueuesOnSplice(t *testing.T) {
	radio := newFakeRadio(map[string][]model.Track{"a": {{ID: "r1"}, {ID: "r2"}}})
	r := newGaplessRig(t, WithRadio(radio), WithAutoplay(true))
	r.play("a")
	r.drainEvents()

	r.armNext("r1")
	if n := len(r.ctrl.Snapshot().Queue); n != 1 {
		t.Fatalf("queue length while preloading radio = %d, want 1", n)
	}
	r.splice("a")
	r.sink.setPosition(gatedSourceLen)
	waitTrackPlaying(t, r.ctrl, "r1")
	if snap := r.ctrl.Snapshot(); snap.Index != 1 || len(snap.Queue) != 3 {
		t.Fatalf("index %d of %d, want 1 of 3", snap.Index, len(snap.Queue))
	}
	r.assertUninterrupted(r.drainEvents())
}

func TestGaplessPreloadRetriesStaleURL(t *testing.T) {
	r := newGaplessRig(t)
	r.opener.empty["b"] = 1
	r.play("a", "b")
	r.armNext("b")
	if got := r.resolver.forgetCount(); got != 1 {
		t.Fatalf("Forget calls = %d, want 1", got)
	}
	r.splice("a")
	r.sink.setPosition(gatedSourceLen)
	waitTrackPlaying(t, r.ctrl, "b")
	r.assertUninterrupted(nil)
}

func TestGaplessPreloadFailureFallsBackToRegularStart(t *testing.T) {
	r := newGaplessRig(t)
	r.opener.errs["b"] = errors.New("temporary failure")
	r.play("a", "b")
	r.sink.setPosition(90 * time.Second)
	waitCondition(t, func() bool {
		r.opener.mu.Lock()
		defer r.opener.mu.Unlock()
		return len(r.opener.errs) == 0
	})
	r.opener.last("a").finish()
	waitTrackPlaying(t, r.ctrl, "b")
	if got := r.sink.plays.Load(); got != 2 {
		t.Fatalf("sink.Play calls = %d, want 2", got)
	}
}

func TestGaplessStreamEndingBeforeSpliceIsAudible(t *testing.T) {
	r := newGaplessRig(t)
	r.play("a", "b", "c")
	r.drainEvents()
	r.armNext("b")
	// b ends while the actor still shows a; playback must continue with c.
	r.opener.last("b").finish()
	r.opener.last("a").finish()
	waitTrackPlaying(t, r.ctrl, "c")

	var order []string
	for _, ev := range r.drainEvents() {
		if tc, ok := ev.(TrackChanged); ok {
			order = append(order, tc.Track.ID)
		}
	}
	if got := strings.Join(order, " "); got != "b c" {
		t.Fatalf("TrackChanged order = %q, want \"b c\"", got)
	}
}

func TestGaplessStopAndPauseAroundSplice(t *testing.T) {
	r := newGaplessRig(t)
	r.play("a", "b")
	r.armNext("b")
	r.splice("a")
	r.ctrl.Send(Pause{})
	waitState(t, r.ctrl, StatePaused)
	r.ctrl.Send(Resume{})
	r.sink.setPosition(gatedSourceLen)
	waitTrackPlaying(t, r.ctrl, "b")

	r.ctrl.Send(Stop{})
	waitState(t, r.ctrl, StateIdle)
	waitCondition(t, r.opener.last("b").isClosed)
	if snap := r.ctrl.Snapshot(); snap.Track.ID != "b" || snap.Position != 0 {
		t.Fatalf("after Stop: %q at %v, want b at 0", snap.Track.ID, snap.Position)
	}
}

func TestGaplessOffStartsNextTrackRegularly(t *testing.T) {
	r := newGaplessRig(t, WithTransitions(Transitions{Crossfade: 5 * time.Second}))
	r.play("a", "b")
	r.sink.setPosition(90 * time.Second)
	waitCondition(t, func() bool { return r.resolver.resolvedTarget("b") > 0 }) // the URL is still prefetched
	time.Sleep(20 * time.Millisecond)
	if got := r.opener.ids(); got != "a" {
		t.Fatalf("opened %q before the end of a, want only a", got)
	}
	r.opener.last("a").finish()
	waitTrackPlaying(t, r.ctrl, "b")
	if got := r.sink.plays.Load(); got != 2 {
		t.Fatalf("sink.Play calls = %d, want 2", got)
	}
}

func TestSetTransitionsAppliesToCurrentTrack(t *testing.T) {
	r := newGaplessRig(t)
	if got := r.ctrl.Snapshot().Transitions; got != (Transitions{Gapless: true}) {
		t.Fatalf("default transitions = %+v, want gapless without crossfade", got)
	}
	r.play("a", "b")
	r.armNext("b")
	armed := r.opener.last("b")

	r.ctrl.Send(SetTransitions{Transitions{}})
	waitCondition(t, armed.isClosed)
	if r.sink.chain.Load().HasNext() {
		t.Fatal("next track still armed after turning gapless off")
	}

	r.ctrl.Send(SetTransitions{Transitions{Gapless: true, Crossfade: time.Minute}})
	waitCondition(t, func() bool { return r.ctrl.Snapshot().Transitions.Gapless })
	if got := r.ctrl.Snapshot().Transitions.Crossfade; got != MaxCrossfade {
		t.Fatalf("crossfade = %v, want it capped at %v", got, MaxCrossfade)
	}
	r.armNext("b")
}

func TestCrossfadePreloadsEarlier(t *testing.T) {
	const pos = 72 * time.Second // of 100s: outside the gapless window
	for _, fade := range []time.Duration{0, 5 * time.Second} {
		r := newGaplessRig(t, WithTransitions(Transitions{Gapless: true, Crossfade: fade}))
		r.play("a", "b")
		r.sink.setPosition(pos)
		waitCondition(t, func() bool { return r.resolver.resolvedTarget("b") > 0 })
		if fade > 0 {
			waitCondition(t, func() bool { return r.opener.last("b") != nil })
			continue
		}
		time.Sleep(20 * time.Millisecond)
		if r.opener.last("b") != nil {
			t.Fatal("gapless without crossfade preloaded 28s before the end")
		}
	}
}

// pcmSource is a finite in-memory track.
type pcmSource struct {
	r      *bytes.Reader
	read   atomic.Int64
	done   chan struct{}
	closed sync.Once
}

func (s *pcmSource) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.read.Add(int64(n))
	return n, err
}

func (s *pcmSource) Close() error          { s.closed.Do(func() { close(s.done) }); return nil }
func (s *pcmSource) Err() error            { return nil }
func (s *pcmSource) Frames() int64         { return s.read.Load() / audio.FrameSize }
func (s *pcmSource) Done() <-chan struct{} { return s.done }

type pcmOpener map[string][]byte

func (o pcmOpener) Open(_ context.Context, url string, _ time.Duration) (audio.Source, error) {
	pcm := o[url[strings.LastIndex(url, "/")+1:]]
	return &pcmSource{r: bytes.NewReader(pcm), done: make(chan struct{})}, nil
}

func constantPCM(v float32, d time.Duration) []byte {
	var frame [audio.FrameSize]byte
	binary.LittleEndian.PutUint32(frame[:], math.Float32bits(v))
	binary.LittleEndian.PutUint32(frame[4:], math.Float32bits(v))
	return bytes.Repeat(frame[:], int(d*audio.SampleRate/time.Second))
}

func TestCrossfadeOverlapsTracksAndSkipsSilence(t *testing.T) {
	// a has 6s of music and 2s of silence; b starts 2s before the music ends.
	const fade, start = 2 * time.Second, 4 * time.Second
	opener := pcmOpener{
		"a": append(constantPCM(0.5, 6*time.Second), constantPCM(0, 2*time.Second)...),
		"b": constantPCM(0.25, 8*time.Second),
	}
	sink := &capturingSink{fakeSink: newFakeSink()}
	ctrl := NewController(newFakeResolver(), opener, sink,
		WithTickInterval(2*time.Millisecond), WithTransitions(Transitions{Gapless: true, Crossfade: fade}))
	ctx, cancel := context.WithCancel(context.Background())
	go ctrl.Run(ctx)
	defer func() { cancel(); waitDone(t, ctrl) }()

	ctrl.Send(SetQueue{AutoPlay: true, Tracks: []model.Track{
		{ID: "a", Duration: 8 * time.Second}, {ID: "b", Duration: 8 * time.Second},
	}})
	waitTrackPlaying(t, ctrl, "b")
	if pos := ctrl.Snapshot().Position; pos > fade {
		t.Fatalf("switched to b at %v, want it when the fade starts", pos)
	}
	waitState(t, ctrl, StateEnded)

	if want := len(constantPCM(0, start+8*time.Second)); len(sink.pcm) != want {
		t.Fatalf("captured %d bytes, want %d", len(sink.pcm), want)
	}
	at := func(d time.Duration) float32 {
		off := int(d*audio.SampleRate/time.Second) * audio.FrameSize
		return math.Float32frombits(binary.LittleEndian.Uint32(sink.pcm[off:]))
	}
	if a, mid, b := at(start-time.Millisecond), at(start+fade/2), at(start+fade); a != 0.5 || mid < 0.52 || mid > 0.54 || b != 0.25 {
		t.Fatalf("levels before, during, after the fade = %v, %v, %v", a, mid, b)
	}
}
