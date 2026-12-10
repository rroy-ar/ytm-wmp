package playback

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rroy-ar/ytm-wmp/internal/audio"
	"github.com/rroy-ar/ytm-wmp/internal/model"
)

const (
	defaultPrefetchWindow = 30 * time.Second
	defaultTickInterval   = 500 * time.Millisecond
	maxAutoplayBatch      = 10
	recentAvoidWindow     = 5
)

// Resolver resolves a track target (video ID, URL, or query) to a stream URL.
type Resolver interface {
	Resolve(ctx context.Context, target string) (model.StreamInfo, error)
	Forget(target string)
}

// RadioProvider fetches unauthenticated Up Next / radio track suggestions
// seeded by a track ID when autoplay reaches the end of the queue.
type RadioProvider interface {
	Related(ctx context.Context, trackID string) ([]model.Track, error)
}

// Opener starts an audio source for a resolved stream URL at an offset.
type Opener interface {
	Open(ctx context.Context, streamURL string, offset time.Duration) (audio.Source, error)
}

// Sink consumes an audio source and exposes pause/resume/volume/position.
type Sink interface {
	Play(ctx context.Context, src audio.Source) error
	Begin()
	Pause()
	Resume()
	SetVolume(volume float64)
	Position() time.Duration
}

type snapshotState struct {
	snap       Snapshot
	baseOffset time.Duration
}

// Option configures a Controller.
type Option func(*Controller)

// WithIntN overrides the random source used by the shuffle bag (for tests).
func WithIntN(fn func(int) int) Option {
	return func(c *Controller) {
		if fn != nil {
			c.intn = fn
		}
	}
}

// WithPrefetchWindow sets how close to the end of a track prefetching starts.
func WithPrefetchWindow(d time.Duration) Option {
	return func(c *Controller) {
		if d > 0 {
			c.prefetchWindow = d
		}
	}
}

// WithTickInterval sets the actor's periodic check interval while playing.
func WithTickInterval(d time.Duration) Option {
	return func(c *Controller) {
		if d > 0 {
			c.tickInterval = d
		}
	}
}

// WithRadio wires an Up Next / radio provider used when autoplay is enabled.
func WithRadio(radio RadioProvider) Option {
	return func(c *Controller) {
		c.radio = radio
	}
}

// WithAutoplay sets the initial queue-end autoplay state (requires WithRadio).
func WithAutoplay(enabled bool) Option {
	return func(c *Controller) {
		c.autoplay = enabled
	}
}

// WithInitialState seeds initial queue, volume, shuffle, repeat, and optional
// auto-play before Run begins without emitting spurious change events.
func WithInitialState(tracks []model.Track, index int, volume float64, shuffle bool, repeat RepeatMode, autoPlay bool) Option {
	return func(c *Controller) {
		c.hasInitState = true
		c.initTracks = append([]model.Track(nil), tracks...)
		c.initIndex = index
		c.initVolume = audio.ClampVolume(volume)
		c.initShuffle = shuffle
		c.initRepeat = repeat
		c.initAutoPlay = autoPlay
	}
}

// Controller owns the playback actor goroutine, queue, and atomic Snapshot.
type Controller struct {
	resolver Resolver
	opener   Opener
	sink     Sink
	radio    RadioProvider
	autoplay bool

	hasInitState bool
	initTracks   []model.Track
	initIndex    int
	initVolume   float64
	initShuffle  bool
	initRepeat   RepeatMode
	initAutoPlay bool

	intn           func(int) int
	prefetchWindow time.Duration
	tickInterval   time.Duration

	commands chan Command
	events   chan Event
	workerCh chan workerMsg
	done     chan struct{}

	snap atomic.Pointer[snapshotState]

	subMu     sync.Mutex
	nextSubID uint64
	subs      map[uint64]chan struct{}
}

// NewController creates a playback controller wired to resolver, opener, and sink.
func NewController(resolver Resolver, opener Opener, sink Sink, opts ...Option) *Controller {
	c := &Controller{
		resolver:       resolver,
		opener:         opener,
		sink:           sink,
		initVolume:     1,
		prefetchWindow: defaultPrefetchWindow,
		tickInterval:   defaultTickInterval,
		commands:       make(chan Command, 32),
		events:         make(chan Event, 64),
		workerCh:       make(chan workerMsg, 8),
		done:           make(chan struct{}),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	q := newQueue(c.intn)
	if c.hasInitState {
		q.SetShuffle(c.initShuffle)
		q.SetRepeat(c.initRepeat)
		q.Set(c.initTracks, c.initIndex)
	}
	track, _ := q.Current()
	autoplay := c.autoplay && c.radio != nil
	c.snap.Store(&snapshotState{
		snap: Snapshot{
			State:     StateIdle,
			Track:     track,
			Duration:  track.Duration,
			Volume:    c.initVolume,
			Queue:     q.TracksCopy(),
			Index:     q.Index(),
			Shuffle:   q.Shuffle(),
			Repeat:    q.Repeat(),
			Autoplay:  autoplay,
			CanGoNext: q.CanGoNext(autoplay && q.Repeat() == RepeatOff),
			QueueRev:  q.Rev(),
		},
	})
	return c
}

// Commands returns the channel for sending playback commands to the actor.
func (c *Controller) Commands() chan<- Command {
	return c.commands
}

// Send submits cmd without blocking after the actor has stopped. It returns
// false if the actor is already done.
func (c *Controller) Send(cmd Command) bool {
	select {
	case <-c.done:
		return false
	case c.commands <- cmd:
		return true
	}
}

// Events returns the stream of playback events emitted by the actor.
func (c *Controller) Events() <-chan Event {
	return c.events
}

// Snapshot returns a race-free copy of the current playback state.
// The returned Queue slice is immutable and shared until the queue changes.
func (c *Controller) Snapshot() Snapshot {
	for i := 0; i < 3; i++ {
		cur := c.snap.Load()
		if cur == nil {
			return Snapshot{State: StateIdle, Index: -1, Volume: 1}
		}
		out := cur.snap
		switch out.State {
		case StatePlaying, StatePaused:
			pos := cur.baseOffset + c.sink.Position()
			// Re-read if the actor switched tracks/offsets concurrently with sink.Position().
			if latest := c.snap.Load(); latest != cur && latest != nil {
				continue
			}
			if out.Duration > 0 && pos > out.Duration {
				pos = out.Duration
			}
			out.Position = pos
		case StateSeeking:
			out.Position = cur.baseOffset
		}
		return out
	}
	cur := c.snap.Load()
	if cur == nil {
		return Snapshot{State: StateIdle, Index: -1, Volume: 1}
	}
	return cur.snap
}

// Done is closed when Run has stopped all worker goroutines and exited.
func (c *Controller) Done() <-chan struct{} {
	return c.done
}

// Subscribe registers a coalesced notification channel that signals whenever a
// new Snapshot is published (state, track, metadata, volume, shuffle, repeat,
// queue, or seek changes). Call the returned function to unsubscribe.
func (c *Controller) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	c.subMu.Lock()
	if c.subs == nil {
		c.subs = make(map[uint64]chan struct{})
	}
	c.nextSubID++
	id := c.nextSubID
	c.subs[id] = ch
	c.subMu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			c.subMu.Lock()
			delete(c.subs, id)
			c.subMu.Unlock()
		})
	}
	return ch, unsub
}

func (c *Controller) notifySubscribers() {
	c.subMu.Lock()
	for _, ch := range c.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	c.subMu.Unlock()
}

// Run executes the playback actor loop until ctx is canceled.
func (c *Controller) Run(ctx context.Context) {
	defer close(c.done)

	a := &actor{
		ctrl:     c,
		ctx:      ctx,
		q:        newQueue(c.intn),
		state:    StateIdle,
		volume:   c.initVolume,
		autoplay: c.autoplay && c.radio != nil,
	}
	if c.hasInitState {
		a.q.SetShuffle(c.initShuffle)
		a.q.SetRepeat(c.initRepeat)
		a.q.Set(c.initTracks, c.initIndex)
		c.sink.SetVolume(a.volume)
		if c.initAutoPlay {
			if track, ok := a.q.Current(); ok {
				a.startTrack(track, 0, StateResolving, false)
			} else {
				a.publish()
			}
		} else {
			a.publish()
		}
	} else {
		a.publish()
	}

	var ticker *time.Ticker
	var tickC <-chan time.Time
	syncTicker := func() {
		if a.state == StatePlaying {
			if ticker == nil {
				ticker = time.NewTicker(c.tickInterval)
				tickC = ticker.C
			}
		} else if ticker != nil {
			ticker.Stop()
			ticker = nil
			tickC = nil
		}
	}
	syncTicker()
	defer func() {
		if ticker != nil {
			ticker.Stop()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			a.shutdown()
			return
		case cmd := <-c.commands:
			a.handleCommand(cmd)
			syncTicker()
		case msg := <-c.workerCh:
			a.handleWorker(msg)
			syncTicker()
		case <-tickC:
			a.maybePrefetch()
		}
	}
}

type workerMsg interface {
	isWorkerMsg()
}

type workerStarted struct {
	gen       uint64
	startedAt time.Time
}

type workerResolving struct {
	gen uint64
}

type workerEnded struct {
	gen uint64
	eof bool
	err error
}

type workerRadioPrefetched struct {
	gen    uint64
	tracks []model.Track
}

type workerRadio struct {
	gen      uint64
	tracks   []model.Track
	err      error
	fromNext bool
}

func (workerStarted) isWorkerMsg()         {}
func (workerResolving) isWorkerMsg()       {}
func (workerEnded) isWorkerMsg()           {}
func (workerRadioPrefetched) isWorkerMsg() {}
func (workerRadio) isWorkerMsg()           {}

type taskSlot struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *taskSlot) start(parent context.Context, wg *sync.WaitGroup, fn func(context.Context)) {
	s.cancelAsync()
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	s.cancel = cancel
	s.done = done
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(done)
		fn(ctx)
	}()
}

func (s *taskSlot) cancelAsync() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.done = nil
}

func (s *taskSlot) stopAndWait() {
	if s.cancel != nil {
		s.cancel()
	}
	if s.done != nil {
		<-s.done
	}
	s.cancel = nil
	s.done = nil
}

func (s *taskSlot) clear() {
	s.cancel = nil
	s.done = nil
}

func (s *taskSlot) isActive() bool {
	return s.done != nil
}

type actor struct {
	ctrl *Controller
	ctx  context.Context
	q    *queue

	state          State
	baseOffset     time.Duration
	volume         float64
	lastError      string
	pauseRequested bool
	autoplay       bool
	seekSeq        uint64

	gen      uint64
	active   taskSlot
	prefetch taskSlot
	radio    taskSlot
	workers  sync.WaitGroup

	prefetched         bool
	prefetchedRadioGen uint64
	prefetchedRadio    []model.Track
}

func (a *actor) handleCommand(cmd Command) {
	switch c := cmd.(type) {
	case Play:
		a.cmdPlay()
	case PlayIndex:
		a.cmdPlayIndex(c.Index)
	case Pause:
		a.cmdPause()
	case Resume:
		a.cmdResume()
	case TogglePlayPause:
		a.cmdTogglePlayPause()
	case Stop:
		a.cmdStop()
	case Next:
		a.cmdNext()
	case Prev:
		a.cmdPrev()
	case Seek:
		a.cmdSeek(c.Position)
	case SeekRelative:
		a.cmdSeekRelative(c.Delta)
	case SetVolume:
		a.cmdSetVolume(c.Volume)
	case SetQueue:
		a.cmdSetQueue(c)
	case Enqueue:
		a.cmdEnqueue(c.Tracks)
	case RemoveIndices:
		a.cmdRemoveIndices(c.Indices)
	case MoveTracks:
		a.applyQueueEdit(func() bool { return a.q.MoveTracks(c.Indices, c.Target) })
	case SortQueue:
		a.applyQueueEdit(a.q.SortByTitle)
	case UpdateTrack:
		a.cmdUpdateTrack(c.Track)
	case SetShuffle:
		a.q.SetShuffle(c.Enabled)
		a.clearPrefetchState()
		a.publish()
	case SetRepeat:
		a.q.SetRepeat(c.Mode)
		a.clearPrefetchState()
		a.publish()
	case SetAutoplay:
		enabled := c.Enabled && a.ctrl.radio != nil
		if a.autoplay != enabled {
			a.autoplay = enabled
			if !enabled {
				a.radio.cancelAsync()
				a.clearPrefetchState()
			}
			a.publish()
		}
	}
}

func (a *actor) clearPendingPause() {
	if a.pauseRequested {
		a.pauseRequested = false
		a.ctrl.sink.Resume()
	}
}

func (a *actor) cmdPlay() {
	if a.state == StatePaused {
		a.cmdResume()
		return
	}
	if a.state == StateResolving || a.state == StateSeeking {
		a.clearPendingPause()
		return
	}
	if a.state == StatePlaying {
		return
	}
	track, ok := a.q.Current()
	if !ok {
		return
	}
	a.startTrack(track, 0, StateResolving, false)
}

func (a *actor) cmdPlayIndex(index int) {
	if !a.q.Select(index) {
		return
	}
	track, _ := a.q.Current()
	a.emit(TrackChanged{Index: a.q.Index(), Track: track})
	a.startTrack(track, 0, StateResolving, false)
}

func (a *actor) cmdPause() {
	switch a.state {
	case StatePlaying:
		a.ctrl.sink.Pause()
		a.transition(StatePaused)
		a.publish()
	case StateResolving, StateSeeking:
		a.pauseRequested = true
		a.ctrl.sink.Pause()
	}
}

func (a *actor) cmdResume() {
	switch a.state {
	case StatePaused:
		a.ctrl.sink.Resume()
		a.transition(StatePlaying)
		a.publish()
	case StateResolving, StateSeeking:
		a.clearPendingPause()
	}
}

func (a *actor) cmdTogglePlayPause() {
	switch a.state {
	case StatePlaying:
		a.cmdPause()
	case StatePaused:
		a.cmdResume()
	case StateResolving, StateSeeking:
		if a.pauseRequested {
			a.cmdResume()
		} else {
			a.cmdPause()
		}
	default:
		a.cmdPlay()
	}
}

func (a *actor) resetTo(state State) {
	a.gen++
	a.pauseRequested = false
	a.baseOffset = 0
	a.lastError = ""
	a.clearPrefetchState()
	a.transition(state)
	a.publish()
	a.active.stopAndWait()
	a.prefetch.cancelAsync()
	a.radio.cancelAsync()
}

func (a *actor) cmdStop() {
	a.resetTo(StateIdle)
}

func (a *actor) cmdNext() {
	if a.q.Next() {
		track, _ := a.q.Current()
		slog.Debug("next track", "index", a.q.Index(), "len", a.q.Len(), "track_id", track.ID)
		a.emit(TrackChanged{Index: a.q.Index(), Track: track})
		a.startTrack(track, 0, StateResolving, false)
		return
	}
	if a.canAutoplay() {
		if tracks := a.takePrefetchedRadio(); len(tracks) > 0 {
			a.enqueueAndPlayRadio(tracks, false)
			return
		}
		if a.radio.isActive() {
			return
		}
		if cur, ok := a.q.Current(); ok && cur.ID != "" {
			a.resetTo(StateResolving)
			a.startRadioFetch(cur.ID, true)
			return
		}
	}
	slog.Debug("next ignored", "index", a.q.Index(), "len", a.q.Len(), "repeat", a.q.Repeat().String(), "shuffle", a.q.Shuffle())
}

func (a *actor) cmdPrev() {
	if a.q.Prev() {
		track, _ := a.q.Current()
		slog.Debug("prev track", "index", a.q.Index(), "len", a.q.Len(), "track_id", track.ID)
		a.emit(TrackChanged{Index: a.q.Index(), Track: track})
		a.startTrack(track, 0, StateResolving, false)
		return
	}
	if a.state == StatePlaying || a.state == StatePaused || a.state == StateSeeking {
		if track, ok := a.q.Current(); ok {
			slog.Debug("prev restarting current track", "index", a.q.Index(), "track_id", track.ID)
			a.startTrack(track, 0, StateResolving, false)
		}
	}
}

func (a *actor) cmdSeekRelative(delta time.Duration) {
	if a.state != StatePlaying && a.state != StatePaused && a.state != StateSeeking {
		return
	}
	curPos := a.baseOffset
	if a.state == StatePlaying || a.state == StatePaused {
		curPos += a.ctrl.sink.Position()
	}
	a.cmdSeek(curPos + delta)
}

func (a *actor) cmdSeek(pos time.Duration) {
	if a.state != StatePlaying && a.state != StatePaused && a.state != StateSeeking {
		return
	}
	track, ok := a.q.Current()
	if !ok {
		return
	}
	if pos < 0 {
		pos = 0
	}
	if track.Duration > 0 && pos > track.Duration {
		pos = track.Duration
	}
	a.seekSeq++
	keepPaused := a.state == StatePaused || (a.state == StateSeeking && a.pauseRequested)
	a.startTrack(track, pos, StateSeeking, keepPaused)
}

func (a *actor) cmdSetVolume(v float64) {
	v = audio.ClampVolume(v)
	a.volume = v
	a.ctrl.sink.SetVolume(v)
	a.publish()
	a.emit(VolumeChanged{Volume: v})
}

func (a *actor) cmdSetQueue(c SetQueue) {
	a.q.Set(c.Tracks, c.Index)
	a.emit(QueueChanged{Len: a.q.Len(), Index: a.q.Index()})

	track, ok := a.q.Current()
	if !ok {
		a.cmdStop()
		return
	}
	a.emit(TrackChanged{Index: a.q.Index(), Track: track})
	if c.AutoPlay {
		a.startTrack(track, 0, StateResolving, false)
		return
	}
	a.resetTo(StateIdle)
}

func (a *actor) cmdEnqueue(tracks []model.Track) {
	if len(tracks) == 0 {
		return
	}
	wasEmpty := a.q.Len() == 0
	a.q.Enqueue(tracks)
	a.clearPrefetchState()
	a.emit(QueueChanged{Len: a.q.Len(), Index: a.q.Index()})
	if wasEmpty {
		if track, ok := a.q.Current(); ok {
			a.emit(TrackChanged{Index: a.q.Index(), Track: track})
		}
	}
	a.publish()
}

func (a *actor) cmdRemoveIndices(indices []int) {
	wasActive := a.state == StatePlaying || a.state == StateResolving || a.state == StateSeeking
	changed, currentRemoved := a.q.Remove(indices)
	if !changed {
		return
	}
	a.clearPrefetchState()
	a.prefetch.cancelAsync()
	a.radio.cancelAsync()
	a.emit(QueueChanged{Len: a.q.Len(), Index: a.q.Index()})

	if a.q.Len() == 0 {
		a.cmdStop()
		return
	}
	if currentRemoved {
		track, _ := a.q.Current()
		a.emit(TrackChanged{Index: a.q.Index(), Track: track})
		if wasActive {
			a.startTrack(track, 0, StateResolving, false)
			return
		}
		a.resetTo(StateIdle)
		return
	}
	a.publish()
}

func (a *actor) applyQueueEdit(fn func() bool) {
	if !fn() {
		return
	}
	a.clearPrefetchState()
	a.emit(QueueChanged{Len: a.q.Len(), Index: a.q.Index()})
	a.publish()
}

func (a *actor) cmdUpdateTrack(meta model.Track) {
	if !a.q.UpdateTrack(meta) {
		return
	}
	a.publish()
	if cur, ok := a.q.Current(); ok {
		normMeta := model.NormalizeTrackID(meta.ID)
		if tracksMatchID(cur.ID, normMeta) {
			a.emit(TrackChanged{Index: a.q.Index(), Track: cur})
		}
	}
}

func (a *actor) startTrack(track model.Track, offset time.Duration, targetState State, startPaused bool) {
	a.gen++
	gen := a.gen

	a.pauseRequested = startPaused
	a.lastError = ""
	a.baseOffset = offset
	a.clearPrefetchState()
	a.transition(targetState)
	a.publish()

	a.active.stopAndWait()
	a.prefetch.cancelAsync()
	a.radio.cancelAsync()

	a.ctrl.sink.Begin()
	if startPaused {
		a.ctrl.sink.Pause()
	}
	a.ctrl.sink.SetVolume(a.volume)

	a.active.start(a.ctx, &a.workers, func(playCtx context.Context) {
		a.runWorker(playCtx, gen, track, offset)
	})
}

func (a *actor) runWorker(ctx context.Context, gen uint64, track model.Track, offset time.Duration) {
	const maxAttempts = 2
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if attempt > 1 {
			if !a.sendWorkerMsg(ctx, workerResolving{gen: gen}) {
				return
			}
		}
		resolveStart := time.Now()
		info, err := a.ctrl.resolver.Resolve(ctx, track.ID)
		slog.Debug("resolve finished",
			"track_id", track.ID,
			"attempt", attempt,
			"resolve_ms", time.Since(resolveStart).Milliseconds(),
			"err", err,
		)
		if err != nil {
			a.sendWorkerMsg(ctx, workerEnded{gen: gen, err: err})
			return
		}

		openStart := time.Now()
		src, err := a.ctrl.opener.Open(ctx, info.URL, offset)
		if err != nil {
			a.sendWorkerMsg(ctx, workerEnded{gen: gen, err: err})
			return
		}

		if !a.sendWorkerMsg(ctx, workerStarted{gen: gen, startedAt: openStart}) {
			_ = src.Close()
			return
		}

		playErr := a.ctrl.sink.Play(ctx, src)
		closeErr := src.Close()

		if ctxErr := ctx.Err(); ctxErr != nil {
			a.sendWorkerMsg(ctx, workerEnded{gen: gen, err: ctxErr})
			return
		}
		if playErr != nil {
			a.sendWorkerMsg(ctx, workerEnded{gen: gen, err: playErr})
			return
		}

		endErr := audio.EndError(src, closeErr)
		if endErr == nil {
			a.sendWorkerMsg(ctx, workerEnded{gen: gen, eof: true})
			return
		}
		if attempt == maxAttempts || !errors.Is(endErr, audio.ErrNoAudio) {
			a.sendWorkerMsg(ctx, workerEnded{gen: gen, err: endErr})
			return
		}

		slog.Debug("stale stream detected; forgetting cached URL", "track_id", track.ID)
		a.ctrl.resolver.Forget(track.ID)
	}
}

func (a *actor) sendWorkerMsg(ctx context.Context, msg workerMsg) bool {
	select {
	case <-ctx.Done():
		return false
	case a.ctrl.workerCh <- msg:
		return true
	}
}

func (a *actor) handleWorker(msg workerMsg) {
	switch m := msg.(type) {
	case workerResolving:
		if m.gen != a.gen {
			return
		}
		if a.state == StatePaused {
			a.pauseRequested = true
		}
		a.transition(StateResolving)
		a.publish()

	case workerStarted:
		if m.gen != a.gen {
			return
		}
		slog.Debug("playback pipeline started", "play_ms", time.Since(m.startedAt).Milliseconds(), "paused", a.pauseRequested)
		nextState := StatePlaying
		if a.pauseRequested || a.state == StatePaused {
			nextState = StatePaused
		}
		a.pauseRequested = false
		a.lastError = ""
		a.transition(nextState)
		a.publish()

	case workerEnded:
		if m.gen != a.gen {
			return
		}
		a.active.stopAndWait()

		if m.eof {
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
			return
		}

		pe := ClassifyError(m.err)
		if errors.Is(pe, ErrCanceled) {
			a.baseOffset = 0
			a.transition(StateIdle)
			a.publish()
			return
		}

		a.lastError = pe.UserMessage
		a.transition(StateError)
		a.publish()
		track, _ := a.q.Current()
		a.emit(PlaybackError{Err: pe, Message: pe.UserMessage, Track: track})

	case workerRadioPrefetched:
		if m.gen != a.gen || !a.autoplay {
			return
		}
		a.prefetchedRadioGen = m.gen
		a.prefetchedRadio = m.tracks

	case workerRadio:
		if m.gen != a.gen {
			return
		}
		a.radio.clear()
		if !a.canAutoplay() || len(m.tracks) == 0 {
			if m.err != nil {
				slog.Warn("autoplay radio fetch failed", "err", m.err)
			}
			if m.fromNext {
				a.transition(StateIdle)
				a.publish()
			}
			return
		}
		a.enqueueAndPlayRadio(m.tracks, m.fromNext)
	}
}

func (a *actor) shutdown() {
	a.gen++
	a.active.stopAndWait()
	a.prefetch.cancelAsync()
	a.radio.cancelAsync()
	a.workers.Wait()
}

func (a *actor) transition(to State) {
	from := a.state
	if !canTransition(from, to) {
		slog.Warn("unexpected state transition", "from", from, "to", to)
	}
	a.state = to
	if from != to {
		a.emit(StateChanged{From: from, To: to})
	}
}

func (a *actor) publish() {
	track, _ := a.q.Current()
	snap := Snapshot{
		State:     a.state,
		Track:     track,
		Duration:  track.Duration,
		Volume:    a.volume,
		Queue:     a.q.TracksCopy(),
		Index:     a.q.Index(),
		Shuffle:   a.q.Shuffle(),
		Repeat:    a.q.Repeat(),
		Autoplay:  a.autoplay,
		CanGoNext: a.q.CanGoNext(a.canAutoplay()),
		SeekSeq:   a.seekSeq,
		QueueRev:  a.q.Rev(),
		LastError: a.lastError,
	}
	a.ctrl.snap.Store(&snapshotState{
		snap:       snap,
		baseOffset: a.baseOffset,
	})
	a.ctrl.notifySubscribers()
}

func (a *actor) emit(ev Event) {
	select {
	case a.ctrl.events <- ev:
	default:
	}
}
