package ui

import (
	"log/slog"

	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/playback"
)

type enrichFetchResult struct {
	videoID string
	track   model.Track
	err     error
}

func (g *Game) drainEnrichments() {
	for {
		select {
		case res := <-g.enrichResults:
			delete(g.enrichPending, res.videoID)
			g.enrichDirty = true
			if res.err != nil {
				g.enrichFailed[res.videoID] = g.currentTime()
				continue
			}
			delete(g.enrichFailed, res.videoID)
			g.enriched[res.videoID] = true
			g.requestArtwork(res.track)
		default:
			return
		}
	}
}

func (g *Game) enrichQueue() {
	g.lastEnrichScan = g.currentTime()
	g.enrichDirty = false
	if g.cat == nil || g.ctrl == nil || len(g.snap.Queue) == 0 {
		return
	}
	maxInFlight := cap(g.sem)
	if maxInFlight <= 0 {
		maxInFlight = maxBrowserWorkers
	}
	for _, tr := range g.snap.Queue {
		if len(g.enrichPending) >= maxInFlight {
			return
		}
		g.maybeEnrichTrack(tr)
	}
}

func (g *Game) maybeEnrichTrack(tr model.Track) {
	if g.cat == nil || g.ctrl == nil {
		return
	}
	vid := model.NormalizeTrackID(tr.ID)
	if vid == "" {
		return
	}
	if tr.Title != "" && tr.Duration > 0 && tr.ThumbnailURL != "" {
		return
	}
	if g.enriched[vid] || g.enrichPending[vid] {
		return
	}
	if failedAt, failed := g.enrichFailed[vid]; failed && g.currentTime().Sub(failedAt) < enrichRetryCooldown {
		return
	}
	g.enrichPending[vid] = true

	g.wg.Add(1)
	go func(id string) {
		defer g.wg.Done()
		if g.sem != nil {
			select {
			case g.sem <- struct{}{}:
				defer func() { <-g.sem }()
			case <-g.ctx.Done():
				return
			}
		}
		meta, err := g.cat.Track(g.ctx, id)
		if err != nil {
			slog.Debug("track metadata lookup failed", "track_id", id, "err", err)
		} else {
			if meta.ID == "" {
				meta.ID = id
			}
			g.ctrl.Send(playback.UpdateTrack{Track: meta})
		}
		select {
		case g.enrichResults <- enrichFetchResult{videoID: id, track: meta, err: err}:
		case <-g.ctx.Done():
		}
	}(vid)
}
