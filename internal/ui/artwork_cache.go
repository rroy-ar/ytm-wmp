package ui

import (
	"context"
	"log/slog"
	"strings"

	"github.com/hajimehoshi/ebiten/v2"

	"github.com/rroy-ar/ytm-wmp/internal/artwork"
	"github.com/rroy-ar/ytm-wmp/internal/model"
)

type artTextures struct {
	list       *ebiten.Image
	nowPlaying *ebiten.Image
}

type artFetchResult struct {
	videoID string
	url     string
	bundle  artwork.Bundle
	err     error
}

func (g *Game) ensureArtPlaceholder() {
	if g.artPlaceholder == nil {
		g.artPlaceholder = ebiten.NewImageFromImage(artwork.Placeholder(artwork.ListSize))
	}
}

func deallocateArtTextures(tex artTextures) {
	if tex.list != nil {
		tex.list.Deallocate()
	}
	if tex.nowPlaying != nil {
		tex.nowPlaying.Deallocate()
	}
}

func (g *Game) drainArtwork() {
	for {
		select {
		case res := <-g.artResults:
			delete(g.artPending, res.videoID)
			if res.err != nil {
				g.artFailed[res.videoID] = res.url
				slog.Debug("artwork fetch failed", "video_id", res.videoID, "err", res.err)
				if known := g.knownThumbURL[res.videoID]; known != "" && known != res.url {
					g.requestArtwork(model.Track{ID: res.videoID, ThumbnailURL: known})
				}
				continue
			}
			delete(g.artFailed, res.videoID)
			g.storeArtTextures(res.videoID, res.bundle)
		default:
			return
		}
	}
}

func (g *Game) storeArtTextures(videoID string, b artwork.Bundle) {
	if b.List == nil && b.NowPlaying == nil {
		return
	}
	var tex artTextures
	if b.List != nil {
		tex.list = ebiten.NewImageFromImage(b.List)
	}
	if b.NowPlaying != nil && (g.artModalOpen() && videoID == model.NormalizeTrackID(g.snap.Track.ID)) {
		tex.nowPlaying = ebiten.NewImageFromImage(b.NowPlaying)
	}
	// Preserve un-uploaded NowPlaying CPU image if modal is not open yet.
	if b.NowPlaying != nil && tex.nowPlaying == nil {
		g.artPendingNP[videoID] = b.NowPlaying
	}

	if old, exists := g.artTex[videoID]; exists {
		deallocateArtTextures(old)
	} else {
		g.artOrder = append(g.artOrder, videoID)
		for len(g.artOrder) > maxArtTextureCache {
			oldest := g.artOrder[0]
			g.artOrder = g.artOrder[1:]
			if evicted, ok := g.artTex[oldest]; ok {
				deallocateArtTextures(evicted)
				delete(g.artTex, oldest)
			}
			delete(g.artPendingNP, oldest)
		}
	}
	g.artTex[videoID] = tex
	g.artEpoch++
}

func (g *Game) ensureNowPlayingTexture(tr model.Track) {
	vid := model.NormalizeTrackID(tr.ID)
	if vid == "" {
		return
	}
	tex, ok := g.artTex[vid]
	if ok && tex.nowPlaying != nil {
		return
	}
	if src := g.artPendingNP[vid]; src != nil {
		if ok {
			tex.nowPlaying = ebiten.NewImageFromImage(src)
			g.artTex[vid] = tex
			delete(g.artPendingNP, vid)
			g.artEpoch++
			return
		}
	}
	if g.art == nil {
		return
	}
	if b, memOK := g.art.LookupMemory(vid); memOK {
		if !ok {
			g.storeArtTextures(vid, b)
			tex, ok = g.artTex[vid]
		}
		if ok && tex.nowPlaying == nil && b.NowPlaying != nil {
			tex.nowPlaying = ebiten.NewImageFromImage(b.NowPlaying)
			delete(g.artPendingNP, vid)
			g.artTex[vid] = tex
			g.artEpoch++
		}
	}
}

func (g *Game) requestVisibleArtwork() {
	if g.art == nil {
		return
	}
	view := g.activeBrowserList()
	if view.isCollections() {
		end := view.scroll + VisibleResultRows + 2
		if end > len(view.cols) {
			end = len(view.cols)
		}
		for i := view.scroll; i < end; i++ {
			c := view.cols[i]
			g.requestArtwork(model.Track{ID: c.ID, ThumbnailURL: c.ThumbnailURL})
		}
		return
	}
	end := view.scroll + VisibleResultRows + 2
	if end > len(view.tracks) {
		end = len(view.tracks)
	}
	for i := view.scroll; i < end; i++ {
		g.requestArtwork(view.tracks[i])
	}
}

func (g *Game) requestArtwork(tr model.Track) {
	if g.art == nil {
		return
	}
	vid := model.NormalizeTrackID(tr.ID)
	if vid == "" {
		return
	}
	thumbURL := strings.TrimSpace(tr.ThumbnailURL)
	if thumbURL != "" {
		g.knownThumbURL[vid] = thumbURL
	} else {
		thumbURL = g.knownThumbURL[vid]
	}
	if _, ok := g.artTex[vid]; ok {
		return
	}
	if b, ok := g.art.LookupMemory(vid); ok {
		g.storeArtTextures(vid, b)
		return
	}
	if g.artPending[vid] {
		return
	}
	if failedURL, failed := g.artFailed[vid]; failed && failedURL == thumbURL {
		return
	}

	g.artPending[vid] = true
	g.wg.Add(1)
	go func(id, rawURL string) {
		defer g.wg.Done()
		if g.sem != nil {
			select {
			case g.sem <- struct{}{}:
				defer func() { <-g.sem }()
			case <-g.ctx.Done():
				return
			}
		}
		ctx := g.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		b, err := g.art.Get(ctx, id, rawURL)
		select {
		case g.artResults <- artFetchResult{videoID: id, url: rawURL, bundle: b, err: err}:
		case <-ctx.Done():
		}
	}(vid, thumbURL)
}

func (g *Game) artworkListImage(tr model.Track) *ebiten.Image {
	vid := model.NormalizeTrackID(tr.ID)
	if vid != "" {
		if tex, ok := g.artTex[vid]; ok && tex.list != nil {
			return tex.list
		}
	}
	return g.artPlaceholder
}

func (g *Game) artworkNowPlayingImage(tr model.Track) *ebiten.Image {
	vid := model.NormalizeTrackID(tr.ID)
	if vid != "" {
		if tex, ok := g.artTex[vid]; ok {
			if tex.nowPlaying != nil {
				return tex.nowPlaying
			}
			if tex.list != nil {
				return tex.list
			}
		}
	}
	return g.artPlaceholder
}
