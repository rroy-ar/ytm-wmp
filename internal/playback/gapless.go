package playback

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/rroy-ar/ytm-wmp/internal/audio"
	"github.com/rroy-ar/ytm-wmp/internal/model"
)

const (
	// defaultPreloadWindow must exceed the largest player buffer (5s), because
	// the player reaches the end of a track that much before the listener does.
	defaultPreloadWindow = 15 * time.Second
	// splicePollInterval bounds how late the UI switches to a spliced track.
	splicePollInterval = 10 * time.Millisecond

	// MaxCrossfade is the longest supported overlap between two tracks.
	MaxCrossfade = 12 * time.Second
	// silenceAllowance is how much silence at the end of a track a crossfade
	// can skip on top of the preload window.
	silenceAllowance = 10 * time.Second
)

// Transitions configures what happens between two tracks that play in a row.
type Transitions struct {
	// Gapless preloads the next track so it follows without a pause.
	Gapless bool
	// Crossfade overlaps the tracks and skips silence at the end of the first
	// one. Zero joins them sample by sample. It needs Gapless.
	Crossfade time.Duration
}

func (t Transitions) clamped() Transitions {
	t.Crossfade = min(max(t.Crossfade, 0), MaxCrossfade)
	return t
}

// WithTransitions sets the initial gapless and crossfade settings.
func WithTransitions(t Transitions) Option {
	return func(c *Controller) { c.transitions = t.clamped() }
}

// WithPreloadWindow sets how close to the end of a track the next track's audio
// is opened for gapless playback.
func WithPreloadWindow(d time.Duration) Option {
	return func(c *Controller) {
		if d > 0 {
			c.preloadWindow = d
		}
	}
}

// gaplessState tracks the hand-over from the current track to the next one
// inside a single audio.Chain. It goes through three steps: the next source is
// opened ahead of time (preloading), armed on the chain (armed), and read by
// the player (spliced). The listener hears the new track only when the sink
// position reaches spliceAt; the actor switches tracks at that point.
type gaplessState struct {
	Transitions

	chain *audio.Chain

	preload    taskSlot
	preloading bool
	armed      *preloadedTrack
	spliced    bool
	spliceAt   time.Duration
}

// preloadedTrack identifies the armed source. radio holds the autoplay batch
// to enqueue when the track comes from radio instead of the queue.
type preloadedTrack struct {
	track model.Track
	radio []model.Track
}

type workerPreloaded struct {
	seq  uint64
	next preloadedTrack
	src  audio.Source
	fade time.Duration
}

type workerSpliced struct {
	gen uint64
	at  time.Duration
}

func (workerPreloaded) isWorkerMsg() {}
func (workerSpliced) isWorkerMsg()   {}

// detachedSource owns the context its ffmpeg process runs under, so the source
// outlives the preload task that opened it.
type detachedSource struct {
	audio.Source
	cancel context.CancelFunc
}

func (s *detachedSource) Close() error {
	// Cancel last: canceling first would kill an ffmpeg that is exiting cleanly.
	defer s.cancel()
	return s.Source.Close()
}

func (a *actor) cmdSetTransitions(t Transitions) {
	t = t.clamped()
	if a.gapless.Transitions == t {
		return
	}
	a.gapless.Transitions = t
	a.clearPrefetchState() // re-arm with the new settings
	a.publish()
}

// preloadLead is how long before the end of a track its successor is opened. A
// crossfade needs the rest of the current track to be read before it starts.
func (a *actor) preloadLead() time.Duration {
	lead := a.ctrl.preloadWindow
	if fade := a.gapless.Crossfade; fade > 0 {
		lead += fade + silenceAllowance
	}
	return lead
}

// prefetchLead leaves time to resolve the next URL before the preload.
func (a *actor) prefetchLead() time.Duration {
	if !a.gapless.Gapless || a.gapless.Crossfade == 0 {
		return a.ctrl.prefetchWindow
	}
	return max(a.ctrl.prefetchWindow, a.preloadLead()+defaultPreloadWindow)
}

// fadeInto limits the crossfade to half of either track, so short tracks are
// not faded in and out at the same time.
func (a *actor) fadeInto(next model.Track) time.Duration {
	fade := a.gapless.Crossfade
	if cur, ok := a.q.Current(); ok && cur.Duration > 0 {
		fade = min(fade, cur.Duration/2)
	}
	if next.Duration > 0 {
		fade = min(fade, next.Duration/2)
	}
	return fade
}

// maybePreload opens the next track's audio shortly before the current track
// ends and has it armed on the chain.
func (a *actor) maybePreload(remaining time.Duration) {
	g := &a.gapless
	if !g.Gapless || g.chain == nil || g.preloading || g.armed != nil || remaining > a.preloadLead() {
		return
	}
	next, ok := a.nextForPreload()
	if !ok {
		return
	}
	g.preloading = true
	fade := a.fadeInto(next.track)
	seq := a.prefetchSeq
	urlPrefetched := a.prefetch.done
	g.preload.start(a.ctx, &a.workers, func(ctx context.Context) {
		// Let a running URL prefetch finish so yt-dlp is not run twice.
		if urlPrefetched != nil {
			select {
			case <-urlPrefetched:
			case <-ctx.Done():
				return
			}
		}
		src, err := a.openPrerolled(ctx, next.track.ID)
		slog.Debug("preloaded next track audio", "track_id", next.track.ID, "err", err)
		if err != nil {
			return // the regular start after EOF retries and reports errors
		}
		if !a.sendWorkerMsg(ctx, workerPreloaded{seq: seq, next: next, src: src, fade: fade}) {
			_ = src.Close()
		}
	})
}

func (a *actor) nextForPreload() (preloadedTrack, bool) {
	if next, ok := a.q.PeekAutoAdvance(); ok {
		return preloadedTrack{track: next}, next.ID != ""
	}
	if a.canAutoplay() && a.prefetchedRadioGen == a.gen && len(a.prefetchedRadio) > 0 {
		return preloadedTrack{track: a.prefetchedRadio[0], radio: a.prefetchedRadio}, true
	}
	return preloadedTrack{}, false
}

// openPrerolled opens trackID and reads its first second of audio, retrying
// once with a fresh URL when the cached one turns out to be stale.
func (a *actor) openPrerolled(ctx context.Context, trackID string) (audio.Source, error) {
	const maxAttempts = 2
	for attempt := 1; ; attempt++ {
		src, err := a.openPrerolledOnce(ctx, trackID)
		if err == nil || attempt == maxAttempts || !errors.Is(err, audio.ErrNoAudio) || ctx.Err() != nil {
			return src, err
		}
		a.ctrl.resolver.Forget(trackID)
	}
}

func (a *actor) openPrerolledOnce(ctx context.Context, trackID string) (audio.Source, error) {
	info, err := a.ctrl.resolver.Resolve(ctx, trackID)
	if err != nil {
		return nil, err
	}
	srcCtx, cancel := context.WithCancel(a.ctx)
	detach := context.AfterFunc(ctx, cancel)
	raw, err := a.ctrl.opener.Open(srcCtx, info.URL, 0)
	if err != nil {
		cancel()
		return nil, err
	}
	src := &detachedSource{Source: raw, cancel: cancel}
	prerolled, err := audio.Preroll(src, audio.PrerollBytes)
	if !detach() && err == nil {
		err = context.Canceled
	}
	if err != nil {
		_ = src.Close()
		return nil, err
	}
	return prerolled, nil
}

func (a *actor) handlePreloaded(m workerPreloaded) {
	g := &a.gapless
	if m.seq == a.prefetchSeq && g.armed == nil && g.chain != nil && g.chain.SetNext(m.src, m.fade) {
		g.armed = &m.next
		return
	}
	a.discardSource(m.src)
}

// discardSource closes src off the actor goroutine; reaping ffmpeg may block.
func (a *actor) discardSource(src audio.Source) {
	a.workers.Go(func() { _ = src.Close() })
}

// reapUnhandledPreloads closes sources whose hand-over message was still queued
// when the actor shut down. All workers must have exited.
func (a *actor) reapUnhandledPreloads() {
	for {
		select {
		case msg := <-a.ctrl.workerCh:
			if m, ok := msg.(workerPreloaded); ok {
				_ = m.src.Close()
			}
		default:
			return
		}
	}
}

// disarm drops a preload invalidated by a queue or mode change. A source the
// player already started reading cannot be taken back; finishSplice checks it
// against the queue instead.
func (g *gaplessState) disarm() {
	g.preload.cancelAsync()
	g.preloading = false
	if g.armed != nil && !g.spliced && g.chain.ClearNext() {
		g.armed = nil
	}
}

// reset forgets the pipeline when it is replaced or stopped. Closing the chain,
// and with it an armed source, is up to the playback worker.
func (g *gaplessState) reset() {
	g.preload.cancelAsync()
	*g = gaplessState{Transitions: g.Transitions}
}

// checkSplice switches to the spliced track once its first sample is audible.
func (a *actor) checkSplice() {
	if a.gapless.spliced && a.ctrl.sink.Position() >= a.gapless.spliceAt {
		a.finishSplice()
	}
}

// finishSplice makes the spliced track current. If the queue changed after the
// player had already read into the old successor, it falls back to a regular
// track change and returns false.
func (a *actor) finishSplice() bool {
	g := &a.gapless
	armed, at := g.armed, g.spliceAt
	g.armed, g.spliced = nil, false

	prev, _ := a.q.Current()
	prevIdx := a.q.Index()
	if armed == nil || !a.advanceTo(*armed) {
		slog.Debug("spliced track is no longer next; restarting pipeline")
		a.gen++
		g.reset()
		a.active.stopAndWait()
		a.trackEnded()
		return false
	}

	track, _ := a.q.Current()
	slog.Debug("gapless advance", "index", a.q.Index(), "track_id", track.ID)
	// The sink position keeps counting across the splice.
	a.baseOffset = -at
	a.clearPrefetchState()
	if track.ID == prev.ID {
		// Nothing else tells observers that the position restarted.
		a.seekSeq++
	}
	if a.q.Index() != prevIdx {
		a.emit(TrackChanged{Index: a.q.Index(), Track: track})
	}
	a.publish()
	return true
}

// advanceTo moves the queue to the preloaded track if it is still next in line.
func (a *actor) advanceTo(p preloadedTrack) bool {
	if next, ok := a.q.PeekAutoAdvance(); ok {
		return next.ID == p.track.ID && a.q.AutoAdvance()
	}
	if len(p.radio) == 0 || !a.canAutoplay() {
		return false
	}
	cur, _ := a.q.Current()
	tracks := filterAutoplayTracks(p.radio, cur.ID, a.q.IDSet(), a.recentIDSet(cur.ID), maxAutoplayBatch)
	if len(tracks) == 0 || tracks[0].ID != p.track.ID {
		return false
	}
	first := a.q.Len()
	a.q.Enqueue(tracks)
	a.emit(QueueChanged{Len: a.q.Len(), Index: a.q.Index()})
	return a.q.Select(first)
}

// trackEnded handles a natural end of the current track: advance the queue,
// continue with radio autoplay, or stay in StateEnded.
func (a *actor) trackEnded() {
	a.baseOffset = 0
	a.transition(StateEnded)
	a.publish()

	prevIdx := a.q.Index()
	if a.q.AutoAdvance() {
		track, _ := a.q.Current()
		if a.q.Index() != prevIdx {
			a.emit(TrackChanged{Index: a.q.Index(), Track: track})
		}
		a.startTrack(track, 0, StateResolving, false)
		return
	}
	if a.canAutoplay() {
		if tracks := a.takePrefetchedRadio(); len(tracks) > 0 {
			a.enqueueAndPlayRadio(tracks, false)
			return
		}
		if cur, ok := a.q.Current(); ok && cur.ID != "" {
			a.startRadioFetch(cur.ID, false)
		}
	}
}
