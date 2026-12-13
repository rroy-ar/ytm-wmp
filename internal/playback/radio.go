package playback

import (
	"context"
	"log/slog"
	"sync"

	"github.com/rroy-ar/ytm-wmp/internal/model"
)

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

func (a *actor) maybePrefetch() {
	// While a splice is pending the next track is already being read.
	if a.state != StatePlaying || a.gapless.spliced {
		return
	}
	cur, ok := a.q.Current()
	if !ok || cur.Duration <= 0 {
		return
	}
	pos := a.baseOffset + a.ctrl.sink.Position()
	remaining := cur.Duration - pos
	if !a.prefetched && remaining <= a.ctrl.prefetchWindow {
		a.prefetchNext(cur)
	}
	a.maybePreload(remaining)
}

// prefetchNext resolves the next track's URL, or the radio batch that follows
// the end of the queue, without opening audio.
func (a *actor) prefetchNext(cur model.Track) {
	nextTrack, ok := a.q.PeekNext()
	if ok && nextTrack.ID != "" {
		a.prefetched = true
		a.prefetch.start(a.ctx, &a.workers, func(pCtx context.Context) {
			_, err := a.ctrl.resolver.Resolve(pCtx, nextTrack.ID)
			slog.Debug("prefetched next track URL", "track_id", nextTrack.ID, "err", err)
		})
		return
	}

	if !ok && a.canAutoplay() && cur.ID != "" {
		a.prefetched = true
		gen, seq := a.gen, a.prefetchSeq
		seedID := cur.ID
		exclude := a.q.IDSet()
		recent := a.recentIDSet(seedID)

		a.prefetch.start(a.ctx, &a.workers, func(pCtx context.Context) {
			tracks, err := a.ctrl.radio.Related(pCtx, seedID)
			if err != nil {
				slog.Debug("autoplay radio prefetch failed", "track_id", seedID, "err", err)
				return
			}
			filtered := filterAutoplayTracks(tracks, seedID, exclude, recent, maxAutoplayBatch)
			if len(filtered) == 0 {
				return
			}
			if !a.sendWorkerMsg(pCtx, workerRadioPrefetched{gen: gen, seq: seq, tracks: filtered}) {
				return
			}
			_, err = a.ctrl.resolver.Resolve(pCtx, filtered[0].ID)
			slog.Debug("prefetched autoplay track URL", "track_id", filtered[0].ID, "err", err)
		})
	}
}

func (a *actor) canAutoplay() bool {
	return a.autoplay && a.ctrl.radio != nil && a.q.Repeat() == RepeatOff
}

// clearPrefetchState drops everything prepared for the next track. Call it
// whenever the queue or a mode that decides what plays next changes.
func (a *actor) clearPrefetchState() {
	a.prefetchSeq++
	a.gapless.disarm()
	a.prefetched = false
	a.prefetchedRadio = nil
	a.prefetchedRadioGen = 0
}

func (a *actor) takePrefetchedRadio() []model.Track {
	if a.prefetchedRadioGen != a.gen || len(a.prefetchedRadio) == 0 {
		return nil
	}
	tracks := a.prefetchedRadio
	a.prefetchedRadio = nil
	a.prefetchedRadioGen = 0
	return tracks
}

func (a *actor) startRadioFetch(seedID string, fromNext bool) {
	a.gen++
	gen := a.gen
	exclude := a.q.IDSet()
	recent := a.recentIDSet(seedID)

	a.radio.start(a.ctx, &a.workers, func(rCtx context.Context) {
		tracks, err := a.ctrl.radio.Related(rCtx, seedID)
		var filtered []model.Track
		if err == nil {
			filtered = filterAutoplayTracks(tracks, seedID, exclude, recent, maxAutoplayBatch)
		}
		a.sendWorkerMsg(rCtx, workerRadio{
			gen:      gen,
			tracks:   filtered,
			err:      err,
			fromNext: fromNext,
		})
	})
}

func (a *actor) enqueueAndPlayRadio(tracks []model.Track, fallbackIdle bool) {
	exitIfStuck := func() {
		if fallbackIdle && a.state == StateResolving {
			a.transition(StateIdle)
			a.publish()
		}
	}
	if len(tracks) == 0 {
		exitIfStuck()
		return
	}
	curID := ""
	if cur, ok := a.q.Current(); ok {
		curID = cur.ID
	}
	filtered := filterAutoplayTracks(tracks, curID, a.q.IDSet(), a.recentIDSet(curID), maxAutoplayBatch)
	if len(filtered) == 0 {
		exitIfStuck()
		return
	}
	a.q.Enqueue(filtered)
	a.emit(QueueChanged{Len: a.q.Len(), Index: a.q.Index()})
	if !a.q.AutoAdvance() {
		exitIfStuck()
		return
	}
	track, _ := a.q.Current()
	slog.Debug("autoplay advancing to radio track", "index", a.q.Index(), "len", a.q.Len(), "track_id", track.ID)
	a.emit(TrackChanged{Index: a.q.Index(), Track: track})
	a.startTrack(track, 0, StateResolving, false)
}

func (a *actor) recentIDSet(seedID string) map[string]struct{} {
	out := a.q.RecentIDs(seedID, recentAvoidWindow+1)
	if cur, ok := a.q.Current(); ok {
		if id := model.NormalizeTrackID(cur.ID); id != "" {
			out[id] = struct{}{}
		}
	}
	return out
}

func filterAutoplayTracks(tracks []model.Track, seedID string, queueSet, recentSet map[string]struct{}, limit int) []model.Track {
	if len(tracks) == 0 {
		return nil
	}
	seedNorm := model.NormalizeTrackID(seedID)
	filter := func(exclude map[string]struct{}) []model.Track {
		var out []model.Track
		seen := make(map[string]struct{}, len(tracks))
		if seedNorm != "" {
			seen[seedNorm] = struct{}{}
		}
		for _, tr := range tracks {
			id := model.NormalizeTrackID(tr.ID)
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			if _, skip := exclude[id]; skip {
				continue
			}
			seen[id] = struct{}{}
			tr.ID = id
			out = append(out, tr)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
		return out
	}

	if out := filter(queueSet); len(out) > 0 {
		return out
	}
	return filter(recentSet)
}
