// Package ytmusic implements catalog.Catalog using YouTube Music's pure-Go
// InnerTube WEB_REMIX JSON endpoints (`search`, `next`, and `browse`).
//
// It relies solely on public endpoints (no cookies or account auth) and never
// resolves playable stream URLs; stream resolution stays in internal/ytdlp.
package ytmusic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rroy-ar/ytm-wmp/internal/catalog"
	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/ttlcache"
)

const (
	// DefaultBaseURL is the public YouTube Music InnerTube v1 endpoint base.
	DefaultBaseURL = "https://music.youtube.com/youtubei/v1"
	// DefaultClientName is the InnerTube client name for YouTube Music web.
	DefaultClientName = "WEB_REMIX"
	// DefaultClientVersion is the InnerTube WEB_REMIX client version sent in requests.
	DefaultClientVersion = "1.20240101.01.00"
	// DefaultSearchLimit is used when Search is given limit <= 0.
	DefaultSearchLimit = 10
	// MaxSearchLimit caps how many search hits Search returns for a query.
	MaxSearchLimit = 50
	// DefaultPlaylistLimit caps how many tracks a playlist import returns.
	DefaultPlaylistLimit = 100
	// DefaultSearchTTL caches identical search queries in memory.
	DefaultSearchTTL = 10 * time.Minute
	// DefaultTrackTTL caches track metadata keyed by video ID in memory.
	DefaultTrackTTL = 1 * time.Hour
	// DefaultTimeout bounds each InnerTube HTTP request.
	DefaultTimeout = 10 * time.Second
	// DefaultMaxResponseBytes caps InnerTube JSON payloads so oversized bodies cannot OOM.
	DefaultMaxResponseBytes int64 = 16 << 20
	// DefaultUserAgent is sent on InnerTube HTTP requests.
	DefaultUserAgent = "github.com/rroy-ar/ytm-wmp/0.1"

	// songsSearchParams filters WEB_REMIX search results to the Songs shelf.
	songsSearchParams = "EgWKAQIIAWoKEAkQBRAKEAMQBA%3D%3D"
	// albumsSearchParams filters WEB_REMIX search results to the Albums shelf.
	albumsSearchParams = "EgWKAQIYAWoKEAkQBRAKEAMQBA%3D%3D"
	// artistsSearchParams filters WEB_REMIX search results to the Artists shelf.
	artistsSearchParams = "EgWKAQIgAWoKEAkQBRAKEAMQBA%3D%3D"
	// playlistsSearchParams filters WEB_REMIX search results to Playlists.
	playlistsSearchParams = "EgWKAQIoAWoKEAkQBRAKEAMQBA%3D%3D"

	maxErrorBodyBytes = 4096
)

var (
	_ catalog.Catalog       = (*Client)(nil)
	_ catalog.RadioProvider = (*Client)(nil)
	_ catalog.TabCatalog    = (*Client)(nil)
)

// Client implements catalog.Catalog against YouTube Music InnerTube WEB_REMIX.
type Client struct {
	httpClient    *http.Client
	baseURL       string
	clientName    string
	clientVersion string
	hl            string
	gl            string
	userAgent     string
	timeout       time.Duration
	searchTTL     time.Duration
	trackTTL      time.Duration
	playlistLimit int
	maxBytes      int64
	now           func() time.Time

	searchCache     *ttlcache.Cache[string, []model.Track]
	collectionCache *ttlcache.Cache[string, []catalog.Collection]
	trackCache      *ttlcache.Cache[string, model.Track]
	radioCache      *ttlcache.Cache[string, []model.Track]
}

// Option customizes a Client.
type Option func(*Client)

// WithHTTPClient overrides the HTTP client used for InnerTube requests.
func WithHTTPClient(client *http.Client) Option {
	return func(c *Client) {
		if client != nil {
			c.httpClient = client
		}
	}
}

// WithBaseURL overrides the InnerTube API base URL (used in tests).
func WithBaseURL(rawURL string) Option {
	return func(c *Client) {
		trimmed := strings.TrimRight(strings.TrimSpace(rawURL), "/")
		if trimmed != "" {
			c.baseURL = trimmed
		}
	}
}

// WithClientVersion overrides the InnerTube WEB_REMIX clientVersion string.
func WithClientVersion(version string) Option {
	return func(c *Client) {
		if v := strings.TrimSpace(version); v != "" {
			c.clientVersion = v
		}
	}
}

// WithLocale sets the InnerTube hl/gl locale parameters.
func WithLocale(hl, gl string) Option {
	return func(c *Client) {
		if v := strings.TrimSpace(hl); v != "" {
			c.hl = v
		}
		if v := strings.TrimSpace(gl); v != "" {
			c.gl = v
		}
	}
}

// WithUserAgent sets the HTTP User-Agent header sent on InnerTube requests.
func WithUserAgent(ua string) Option {
	return func(c *Client) {
		if v := strings.TrimSpace(ua); v != "" {
			c.userAgent = v
		}
	}
}

// WithTimeout sets the per-request HTTP timeout.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) {
		if d > 0 {
			c.timeout = d
		}
	}
}

// WithClock overrides the clock used for cache expiration.
func WithClock(now func() time.Time) Option {
	return func(c *Client) {
		if now != nil {
			c.now = now
		}
	}
}

// WithSearchTTL changes how long search results are cached; <= 0 disables caching.
func WithSearchTTL(d time.Duration) Option {
	return func(c *Client) { c.searchTTL = d }
}

// WithTrackTTL changes how long track metadata is cached; <= 0 disables caching.
func WithTrackTTL(d time.Duration) Option {
	return func(c *Client) { c.trackTTL = d }
}

// WithPlaylistLimit sets the maximum number of items returned by Playlist.
func WithPlaylistLimit(n int) Option {
	return func(c *Client) {
		if n > 0 {
			c.playlistLimit = n
		}
	}
}

// WithMaxResponseBytes caps the InnerTube HTTP response body size.
func WithMaxResponseBytes(n int64) Option {
	return func(c *Client) {
		if n > 0 {
			c.maxBytes = n
		}
	}
}

// New creates an InnerTube WEB_REMIX catalog Client.
func New(opts ...Option) *Client {
	c := &Client{
		httpClient:    &http.Client{},
		baseURL:       DefaultBaseURL,
		clientName:    DefaultClientName,
		clientVersion: DefaultClientVersion,
		hl:            "en",
		gl:            "US",
		userAgent:     DefaultUserAgent,
		timeout:       DefaultTimeout,
		searchTTL:     DefaultSearchTTL,
		trackTTL:      DefaultTrackTTL,
		playlistLimit: DefaultPlaylistLimit,
		maxBytes:      DefaultMaxResponseBytes,
		now:           time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	c.searchCache = ttlcache.New[string, []model.Track](c.searchTTL, c.now)
	c.collectionCache = ttlcache.New[string, []catalog.Collection](c.searchTTL, c.now)
	c.trackCache = ttlcache.New[string, model.Track](c.trackTTL, c.now)
	c.radioCache = ttlcache.New[string, []model.Track](c.searchTTL, c.now)
	return c
}

// Search queries YouTube Music InnerTube `/search` filtered to songs.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]model.Track, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, catalog.ErrEmptyQuery
	}
	limit = catalog.ClampLimit(limit, DefaultSearchLimit, MaxSearchLimit)

	key := fmt.Sprintf("%d:%s", limit, strings.ToLower(query))
	if cached, ok := c.searchCache.Get(key); ok {
		return append([]model.Track(nil), cached...), nil
	}

	var resp searchResponse
	err := c.postJSON(ctx, "search", innerTubeRequest{
		Query:  query,
		Params: songsSearchParams,
	}, &resp)
	if err != nil {
		return nil, fmt.Errorf("ytmusic search %q: %w", query, err)
	}

	tracks := extractSearchTracks(resp, limit)
	c.cacheTracks(tracks)
	c.searchCache.Set(key, append([]model.Track(nil), tracks...))
	return append([]model.Track(nil), tracks...), nil
}

// Track resolves metadata for a single video ID or watch URL via `/next`.
func (c *Client) Track(ctx context.Context, idOrURL string) (model.Track, error) {
	idOrURL = strings.TrimSpace(idOrURL)
	if idOrURL == "" {
		return model.Track{}, catalog.ErrEmptyQuery
	}

	vid := model.VideoID(idOrURL)
	if vid == "" {
		return model.Track{}, fmt.Errorf("%w: %q", catalog.ErrNotFound, idOrURL)
	}

	if cached, ok := c.trackCache.Get(vid); ok {
		return cached, nil
	}

	var resp nextResponse
	err := c.postJSON(ctx, "next", innerTubeRequest{VideoID: vid}, &resp)
	if err != nil {
		return model.Track{}, fmt.Errorf("ytmusic track %q: %w", idOrURL, err)
	}

	tracks := extractNextTracks(resp)
	track, ok := selectTrackForID(tracks, vid)
	if !ok {
		return model.Track{}, fmt.Errorf("%w: %q", catalog.ErrNotFound, idOrURL)
	}

	c.cacheTracks([]model.Track{track})
	return track, nil
}

// Playlist loads tracks for a YouTube Music playlist, album, or browse URL/ID.
func (c *Client) Playlist(ctx context.Context, idOrURL string) ([]model.Track, error) {
	idOrURL = strings.TrimSpace(idOrURL)
	if idOrURL == "" {
		return nil, catalog.ErrEmptyQuery
	}

	browseID, playlistID := parsePlaylistTarget(idOrURL)
	if browseID == "" {
		return nil, fmt.Errorf("%w: %q", catalog.ErrNotFound, idOrURL)
	}

	var resp browseResponse
	err := c.postJSON(ctx, "browse", innerTubeRequest{BrowseID: browseID}, &resp)
	if err != nil {
		return nil, fmt.Errorf("ytmusic playlist %q: %w", idOrURL, err)
	}

	tracks := extractBrowseTracks(resp, browseID)
	if len(tracks) == 0 && playlistID != "" && !strings.HasPrefix(playlistID, "MPREb_") {
		var nextResp nextResponse
		if nextErr := c.postJSON(ctx, "next", innerTubeRequest{PlaylistID: playlistID}, &nextResp); nextErr == nil {
			for _, candidate := range extractNextTracks(nextResp) {
				tracks = append(tracks, candidate.track)
			}
		} else if len(tracks) == 0 {
			return nil, fmt.Errorf("ytmusic playlist %q: %w", idOrURL, nextErr)
		}
	}

	if c.playlistLimit > 0 && len(tracks) > c.playlistLimit {
		tracks = tracks[:c.playlistLimit]
	}
	c.cacheTracks(tracks)
	return tracks, nil
}

// SupportedTabs reports the catalog search tabs supported by InnerTube WEB_REMIX.
func (c *Client) SupportedTabs() []catalog.SearchTab {
	return []catalog.SearchTab{
		catalog.TabSongs,
		catalog.TabPlaylists,
		catalog.TabAlbums,
		catalog.TabArtists,
	}
}

// SearchCollections searches playlists, albums, or artists via InnerTube `/search`.
func (c *Client) SearchCollections(ctx context.Context, tab catalog.SearchTab, query string, limit int) ([]catalog.Collection, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, catalog.ErrEmptyQuery
	}
	limit = catalog.ClampLimit(limit, DefaultSearchLimit, MaxSearchLimit)

	var params string
	switch tab {
	case catalog.TabPlaylists:
		params = playlistsSearchParams
	case catalog.TabAlbums:
		params = albumsSearchParams
	case catalog.TabArtists:
		params = artistsSearchParams
	default:
		return nil, fmt.Errorf("unsupported collection search tab %q", tab)
	}

	key := fmt.Sprintf("%s:%d:%s", tab, limit, strings.ToLower(query))
	if cached, ok := c.collectionCache.Get(key); ok {
		return append([]catalog.Collection(nil), cached...), nil
	}

	var resp searchResponse
	err := c.postJSON(ctx, "search", innerTubeRequest{
		Query:  query,
		Params: params,
	}, &resp)
	if err != nil {
		return nil, fmt.Errorf("ytmusic %s search %q: %w", tab, query, err)
	}

	items := extractSearchCollections(resp, tab, limit)
	c.collectionCache.Set(key, append([]catalog.Collection(nil), items...))
	return append([]catalog.Collection(nil), items...), nil
}

// BrowseCollection loads track and optional discography details for a playlist,
// album, or artist collection.
func (c *Client) BrowseCollection(ctx context.Context, col catalog.Collection) (catalog.CollectionDetail, error) {
	id := strings.TrimSpace(col.ID)
	if id == "" {
		return catalog.CollectionDetail{}, catalog.ErrEmptyQuery
	}

	if col.Kind == catalog.CollectionArtist || strings.HasPrefix(id, "UC") {
		var resp browseResponse
		if err := c.postJSON(ctx, "browse", innerTubeRequest{BrowseID: id}, &resp); err != nil {
			return catalog.CollectionDetail{}, fmt.Errorf("ytmusic browse artist %q: %w", id, err)
		}
		detail := extractArtistDetail(resp, col)
		if c.playlistLimit > 0 && len(detail.Tracks) > c.playlistLimit {
			detail.Tracks = detail.Tracks[:c.playlistLimit]
		}
		c.cacheTracks(detail.Tracks)
		return detail, nil
	}

	browseID, playlistID := parsePlaylistTarget(id)
	if browseID == "" {
		return catalog.CollectionDetail{}, fmt.Errorf("%w: %q", catalog.ErrNotFound, id)
	}
	var resp browseResponse
	if err := c.postJSON(ctx, "browse", innerTubeRequest{BrowseID: browseID}, &resp); err != nil {
		return catalog.CollectionDetail{}, fmt.Errorf("ytmusic browse %q: %w", id, err)
	}
	tracks := extractBrowseTracks(resp, browseID)
	if len(tracks) == 0 && playlistID != "" && !strings.HasPrefix(playlistID, "MPREb_") {
		var nextResp nextResponse
		if nextErr := c.postJSON(ctx, "next", innerTubeRequest{PlaylistID: playlistID}, &nextResp); nextErr == nil {
			for _, candidate := range extractNextTracks(nextResp) {
				tracks = append(tracks, candidate.track)
			}
		} else {
			return catalog.CollectionDetail{}, fmt.Errorf("ytmusic browse %q: %w", id, nextErr)
		}
	}
	if c.playlistLimit > 0 && len(tracks) > c.playlistLimit {
		tracks = tracks[:c.playlistLimit]
	}
	c.cacheTracks(tracks)

	updated := col
	if hdr := findBrowseHeader(resp); hdr != nil {
		if t := joinRunsText(hdr.Title); t != "" {
			updated.Title = t
		}
		if sub := joinRunsText(hdr.StraplineTextOne); sub != "" && updated.Subtitle == "" {
			updated.Subtitle = sub
		}
		if u := pickBestThumbnailURL(extractThumbnails(hdr.Thumbnail)); u != "" && updated.ThumbnailURL == "" {
			updated.ThumbnailURL = u
		}
	}
	return catalog.CollectionDetail{
		Collection: updated,
		Tracks:     tracks,
	}, nil
}

// Related fetches unauthenticated YouTube Music Up Next / radio tracks seeded
// by trackID via InnerTube `/next` (`RDAMVM<videoId>`), excluding the seed
// track itself.
func (c *Client) Related(ctx context.Context, trackID string) ([]model.Track, error) {
	trackID = strings.TrimSpace(trackID)
	if trackID == "" {
		return nil, catalog.ErrEmptyQuery
	}

	vid := model.VideoID(trackID)
	if vid == "" {
		return nil, fmt.Errorf("%w: %q", catalog.ErrNotFound, trackID)
	}

	if cached, ok := c.radioCache.Get(vid); ok {
		return append([]model.Track(nil), cached...), nil
	}

	var resp nextResponse
	err := c.postJSON(ctx, "next", innerTubeRequest{
		VideoID:     vid,
		PlaylistID:  "RDAMVM" + vid,
		IsAudioOnly: true,
	}, &resp)
	if err != nil {
		return nil, fmt.Errorf("ytmusic radio %q: %w", trackID, err)
	}

	tracks := filterRelatedTracks(extractNextTracks(resp), vid)
	if len(tracks) == 0 {
		var plainResp nextResponse
		if plainErr := c.postJSON(ctx, "next", innerTubeRequest{
			VideoID:     vid,
			IsAudioOnly: true,
		}, &plainResp); plainErr == nil {
			if ep, ok := extractAutomixEndpoint(plainResp); ok && ep.PlaylistID != "" {
				var mixResp nextResponse
				if mixErr := c.postJSON(ctx, "next", innerTubeRequest{
					VideoID:     vid,
					PlaylistID:  ep.PlaylistID,
					Params:      ep.Params,
					IsAudioOnly: true,
				}, &mixResp); mixErr == nil {
					tracks = filterRelatedTracks(extractNextTracks(mixResp), vid)
				}
			}
		}
	}

	if c.playlistLimit > 0 && len(tracks) > c.playlistLimit {
		tracks = tracks[:c.playlistLimit]
	}
	c.cacheTracks(tracks)
	if len(tracks) > 0 {
		c.radioCache.Set(vid, append([]model.Track(nil), tracks...))
	}
	return append([]model.Track(nil), tracks...), nil
}

func (c *Client) postJSON(ctx context.Context, endpoint string, reqBody innerTubeRequest, dst any) error {
	reqBody.Context = innerTubeContext{
		Client: innerTubeClient{
			ClientName:    c.clientName,
			ClientVersion: c.clientVersion,
			HL:            c.hl,
			GL:            c.gl,
		},
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("encoding request: %w", err)
	}

	reqCtx := ctx
	var cancel context.CancelFunc
	if c.timeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}

	endpointURL := c.baseURL + "/" + strings.TrimLeft(endpoint, "/") + "?prettyPrint=false"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpointURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("building request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "https://music.youtube.com")
	req.Header.Set("Referer", "https://music.youtube.com/")
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%w: %s returned HTTP 404", catalog.ErrNotFound, endpoint)
	}
	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		snippet := strings.TrimSpace(string(errBody))
		if len(snippet) > 256 {
			snippet = snippet[:256] + "..."
		}
		if snippet != "" {
			return fmt.Errorf("%s returned HTTP %d: %s", endpoint, resp.StatusCode, snippet)
		}
		return fmt.Errorf("%s returned HTTP %d", endpoint, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, c.maxBytes+1))
	if err != nil {
		return err
	}
	if int64(len(body)) > c.maxBytes {
		return fmt.Errorf("%w (%d bytes)", catalog.ErrOutputTooLarge, c.maxBytes)
	}

	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("decoding %s response: %w", endpoint, err)
	}
	return nil
}

func (c *Client) cacheTracks(tracks []model.Track) {
	if c.trackTTL <= 0 || len(tracks) == 0 {
		return
	}
	for _, tr := range tracks {
		if tr.ID == "" {
			continue
		}
		c.trackCache.Set(tr.ID, tr)
	}
}
