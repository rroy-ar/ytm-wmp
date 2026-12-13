// Package ytdlp implements catalog.Catalog on top of `yt-dlp -J`.
//
// It owns JSON parsing, bounded stdout execution, and short-lived search and
// track metadata caches so yt-dlp schema never leaks outside this package.
package ytdlp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rroy-ar/ytm-wmp/internal/catalog"
	"github.com/rroy-ar/ytm-wmp/internal/executil"
	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/ttlcache"
)

const (
	// DefaultSearchLimit is used when Search is given limit <= 0.
	DefaultSearchLimit = 10
	// MaxSearchLimit caps how many search hits one ytsearch request retrieves.
	MaxSearchLimit = 50
	// DefaultPlaylistLimit caps how many tracks a playlist import extracts.
	DefaultPlaylistLimit = 100
	// DefaultSearchTTL caches identical search queries in memory.
	DefaultSearchTTL = 10 * time.Minute
	// DefaultTrackTTL caches track metadata keyed by video ID in memory.
	DefaultTrackTTL = 1 * time.Hour
	// DefaultMaxStdoutBytes caps yt-dlp -J stdout so runaway output cannot OOM.
	DefaultMaxStdoutBytes int64 = 16 << 20
	// DefaultExecTimeout caps an un-deadline'd catalog yt-dlp command.
	DefaultExecTimeout = 30 * time.Second

	defaultBinary      = "yt-dlp"
	defaultStderrLimit = 64 << 10
	targetThumbDim     = 360
)

// Runner executes an external command and captures stdout, stderr, and error.
type Runner = executil.Runner

// LimitedExecRunner invokes real subprocesses with bounded stdout and stderr.
type LimitedExecRunner struct {
	MaxBytes int64
}

// Output runs name with args and enforces MaxBytes on stdout.
func (r LimitedExecRunner) Output(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	maxBytes := r.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxStdoutBytes
	}
	stdout, stderr, err := executil.LimitedRunner{
		MaxStdout:      maxBytes,
		MaxStderr:      defaultStderrLimit,
		DefaultTimeout: DefaultExecTimeout,
	}.Output(ctx, name, args...)
	if errors.Is(err, executil.ErrOutputTooLarge) {
		return stdout, stderr, fmt.Errorf("%w: %w", catalog.ErrOutputTooLarge, err)
	}
	return stdout, stderr, err
}

// Client implements catalog.Catalog using `yt-dlp -J`.
type Client struct {
	runner        Runner
	binary        string
	searchTTL     time.Duration
	trackTTL      time.Duration
	playlistLimit int
	maxStdout     int64
	now           func() time.Time

	mu              sync.Mutex
	searchCache     *ttlcache.Cache[string, []model.Track]
	collectionCache *ttlcache.Cache[string, []catalog.Collection]
	trackCache      *ttlcache.Cache[string, model.Track]
}

// Option customizes a Client.
type Option func(*Client)

// WithRunner replaces the subprocess runner (used in tests).
func WithRunner(r Runner) Option {
	return func(c *Client) {
		if r != nil {
			c.runner = r
		}
	}
}

// WithBinary sets the yt-dlp executable path.
func WithBinary(path string) Option {
	return func(c *Client) {
		if path != "" {
			c.binary = path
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

// WithPlaylistLimit sets the maximum number of items extracted from playlists.
func WithPlaylistLimit(n int) Option {
	return func(c *Client) {
		if n > 0 {
			c.playlistLimit = n
		}
	}
}

// WithMaxStdoutBytes sets the stdout cap enforced by LimitedExecRunner.
func WithMaxStdoutBytes(n int64) Option {
	return func(c *Client) {
		if n > 0 {
			c.maxStdout = n
		}
	}
}

// New creates a yt-dlp catalog Client.
func New(opts ...Option) *Client {
	c := &Client{
		binary:        defaultBinary,
		searchTTL:     DefaultSearchTTL,
		trackTTL:      DefaultTrackTTL,
		playlistLimit: DefaultPlaylistLimit,
		maxStdout:     DefaultMaxStdoutBytes,
		now:           time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	if c.runner == nil {
		c.runner = LimitedExecRunner{MaxBytes: c.maxStdout}
	}
	c.searchCache = ttlcache.New[string, []model.Track](c.searchTTL, c.now)
	c.collectionCache = ttlcache.New[string, []catalog.Collection](c.searchTTL, c.now)
	c.trackCache = ttlcache.New[string, model.Track](c.trackTTL, c.now)
	return c
}

// SetBinary updates the yt-dlp executable path used for subsequent catalog commands.
func (c *Client) SetBinary(path string) {
	path = strings.TrimSpace(path)
	if path == "" {
		path = defaultBinary
	}
	c.mu.Lock()
	c.binary = path
	c.mu.Unlock()
}

func (c *Client) currentBinary() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.binary
}

// Search queries YouTube via `yt-dlp -J --flat-playlist ytsearchN:<query>`.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]model.Track, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, catalog.ErrEmptyQuery
	}
	if limit <= 0 {
		limit = DefaultSearchLimit
	} else if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}

	key := fmt.Sprintf("%d:%s", limit, strings.ToLower(query))
	if cached, ok := c.searchCache.Get(key); ok {
		return append([]model.Track(nil), cached...), nil
	}

	args := []string{
		"-J",
		"--no-warnings",
		"--flat-playlist",
		"--playlist-end", strconv.Itoa(limit),
		fmt.Sprintf("ytsearch%d:%s", limit, query),
	}

	stdout, stderr, err := c.runner.Output(ctx, c.currentBinary(), args...)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, ytdlpError("search", query, err, stderr)
	}

	var env ytdlpEnvelope
	if err := json.Unmarshal(stdout, &env); err != nil {
		return nil, fmt.Errorf("decoding yt-dlp search output for %q: %w", query, err)
	}

	tracks := c.extractEntries(env.Entries)
	c.cacheTracks(tracks)
	c.searchCache.Set(key, append([]model.Track(nil), tracks...))
	return append([]model.Track(nil), tracks...), nil
}

// Track fetches metadata for a single video ID or watch URL.
func (c *Client) Track(ctx context.Context, idOrURL string) (model.Track, error) {
	idOrURL = strings.TrimSpace(idOrURL)
	if idOrURL == "" {
		return model.Track{}, catalog.ErrEmptyQuery
	}

	vid := model.VideoID(idOrURL)
	if vid != "" {
		if cached, ok := c.trackCache.Get(vid); ok {
			return cached, nil
		}
	}

	target := idOrURL
	if model.IsVideoID(idOrURL) {
		target = "https://www.youtube.com/watch?v=" + idOrURL
	}

	args := []string{
		"-J",
		"--no-warnings",
		"--no-playlist",
		target,
	}

	stdout, stderr, err := c.runner.Output(ctx, c.currentBinary(), args...)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return model.Track{}, ctxErr
		}
		return model.Track{}, ytdlpError("track", idOrURL, err, stderr)
	}

	var entry ytdlpEntry
	if err := json.Unmarshal(stdout, &entry); err != nil {
		return model.Track{}, fmt.Errorf("decoding yt-dlp track output for %q: %w", idOrURL, err)
	}

	track, ok := toTrack(entry)
	if !ok {
		return model.Track{}, fmt.Errorf("%w: %q", catalog.ErrNotFound, idOrURL)
	}
	c.cacheTracks([]model.Track{track})
	return track, nil
}

// Playlist extracts tracks from a YouTube or YouTube Music playlist URL or ID.
func (c *Client) Playlist(ctx context.Context, idOrURL string) ([]model.Track, error) {
	idOrURL = strings.TrimSpace(idOrURL)
	if idOrURL == "" {
		return nil, catalog.ErrEmptyQuery
	}

	target := idOrURL
	lower := strings.ToLower(idOrURL)
	if catalog.IsPlaylistTarget(idOrURL) && !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		target = "https://www.youtube.com/playlist?list=" + idOrURL
	}

	args := []string{
		"-J",
		"--no-warnings",
		"--flat-playlist",
		"--playlist-end", strconv.Itoa(c.playlistLimit),
		target,
	}

	stdout, stderr, err := c.runner.Output(ctx, c.currentBinary(), args...)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, ytdlpError("playlist", idOrURL, err, stderr)
	}

	var env ytdlpEnvelope
	if err := json.Unmarshal(stdout, &env); err != nil {
		return nil, fmt.Errorf("decoding yt-dlp playlist output for %q: %w", idOrURL, err)
	}

	var tracks []model.Track
	if len(env.Entries) > 0 {
		tracks = c.extractEntries(env.Entries)
	} else if env.ID != "" && env.Type != "playlist" {
		if track, ok := toTrack(env.ytdlpEntry); ok {
			tracks = append(tracks, track)
		}
	}

	c.cacheTracks(tracks)
	return tracks, nil
}

// SupportedTabs reports that the yt-dlp fallback supports Songs and Playlists
// (Albums and Artists require the InnerTube ytmusic backend).
func (c *Client) SupportedTabs() []catalog.SearchTab {
	return []catalog.SearchTab{catalog.TabSongs, catalog.TabPlaylists}
}

// SearchCollections searches YouTube playlists via yt-dlp when tab == TabPlaylists.
func (c *Client) SearchCollections(ctx context.Context, tab catalog.SearchTab, query string, limit int) ([]catalog.Collection, error) {
	if tab != catalog.TabPlaylists {
		return nil, fmt.Errorf("ytdlp catalog does not support %s search", tab)
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, catalog.ErrEmptyQuery
	}
	if limit <= 0 {
		limit = DefaultSearchLimit
	} else if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}

	key := fmt.Sprintf("%s:%d:%s", tab, limit, strings.ToLower(query))
	if cached, ok := c.collectionCache.Get(key); ok {
		return append([]catalog.Collection(nil), cached...), nil
	}

	searchURL := "https://www.youtube.com/results?search_query=" + url.QueryEscape(query) + "&sp=EgIQAw%3D%3D"
	args := []string{
		"-J",
		"--no-warnings",
		"--flat-playlist",
		"--playlist-end", strconv.Itoa(limit),
		searchURL,
	}

	stdout, stderr, err := c.runner.Output(ctx, c.currentBinary(), args...)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, ytdlpError("playlist search", query, err, stderr)
	}

	var env ytdlpEnvelope
	if err := json.Unmarshal(stdout, &env); err != nil {
		return nil, fmt.Errorf("decoding yt-dlp playlist search output for %q: %w", query, err)
	}

	out := make([]catalog.Collection, 0, len(env.Entries))
	for _, entry := range env.Entries {
		if entry == nil {
			continue
		}
		id := strings.TrimSpace(entry.ID)
		if id == "" {
			id = strings.TrimSpace(entry.URL)
		}
		if id == "" {
			continue
		}
		title := strings.TrimSpace(entry.Title)
		if title == "" {
			title = id
		}
		sub := firstNonEmpty(entry.Channel, entry.Uploader, entry.Creator)
		out = append(out, catalog.Collection{
			ID:           id,
			Kind:         catalog.CollectionPlaylist,
			Title:        title,
			Subtitle:     sub,
			ThumbnailURL: pickThumbnail(entry.Thumbnails, entry.Thumbnail, id),
		})
	}
	c.collectionCache.Set(key, append([]catalog.Collection(nil), out...))
	return out, nil
}

// BrowseCollection expands a playlist collection via Playlist.
func (c *Client) BrowseCollection(ctx context.Context, col catalog.Collection) (catalog.CollectionDetail, error) {
	if col.Kind != catalog.CollectionPlaylist {
		return catalog.CollectionDetail{}, fmt.Errorf("ytdlp catalog does not support browsing %s", col.Kind)
	}
	tracks, err := c.Playlist(ctx, col.ID)
	if err != nil {
		return catalog.CollectionDetail{}, err
	}
	return catalog.CollectionDetail{
		Collection: col,
		Tracks:     tracks,
	}, nil
}

func (c *Client) extractEntries(entries []*ytdlpEntry) []model.Track {
	tracks := make([]model.Track, 0, len(entries))
	for _, entry := range entries {
		if entry == nil {
			continue
		}
		if track, ok := toTrack(*entry); ok {
			tracks = append(tracks, track)
		}
	}
	return tracks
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

type ytdlpEnvelope struct {
	ytdlpEntry
	Type    string        `json:"_type"`
	Entries []*ytdlpEntry `json:"entries"`
}

type ytdlpEntry struct {
	ID         string           `json:"id"`
	URL        string           `json:"url"`
	WebpageURL string           `json:"webpage_url"`
	Title      string           `json:"title"`
	Track      string           `json:"track"`
	Artist     string           `json:"artist"`
	Creator    string           `json:"creator"`
	Channel    string           `json:"channel"`
	Uploader   string           `json:"uploader"`
	Album      string           `json:"album"`
	Duration   float64          `json:"duration"`
	Thumbnail  string           `json:"thumbnail"`
	Thumbnails []ytdlpThumbnail `json:"thumbnails"`
}

type ytdlpThumbnail struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func toTrack(e ytdlpEntry) (model.Track, bool) {
	id := model.NormalizeTrackID(e.ID)
	if id == "" {
		id = model.VideoID(e.URL)
	}
	if id == "" {
		id = model.VideoID(e.WebpageURL)
	}
	if id == "" {
		return model.Track{}, false
	}

	var dur time.Duration
	if e.Duration > 0 {
		dur = time.Duration(e.Duration * float64(time.Second))
	}

	return model.Track{
		ID:           id,
		Title:        firstNonEmpty(e.Title, e.Track, id),
		Artist:       firstNonEmpty(e.Artist, e.Creator, e.Channel, e.Uploader),
		Album:        strings.TrimSpace(e.Album),
		Duration:     dur,
		ThumbnailURL: pickThumbnail(e.Thumbnails, e.Thumbnail, id),
	}, true
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func pickThumbnail(thumbs []ytdlpThumbnail, fallbackURL, id string) string {
	bestURL := ""
	bestDist := 0
	bestNonWebP := false
	hasSized := false
	lastHTTP := ""

	for _, t := range thumbs {
		u := strings.TrimSpace(t.URL)
		if !isHTTPURL(u) {
			continue
		}
		lastHTTP = u

		if t.Width <= 0 && t.Height <= 0 {
			continue
		}
		dim := t.Width
		if t.Height > dim {
			dim = t.Height
		}
		dist := dim - targetThumbDim
		if dist < 0 {
			dist = -dist
		}
		nonWebP := !isWebPURL(u)

		if !hasSized || dist < bestDist || (dist == bestDist && nonWebP && !bestNonWebP) {
			hasSized = true
			bestDist = dist
			bestNonWebP = nonWebP
			bestURL = u
		}
	}

	if hasSized {
		return bestURL
	}
	if lastHTTP != "" {
		return lastHTTP
	}
	if fb := strings.TrimSpace(fallbackURL); isHTTPURL(fb) {
		return fb
	}
	return model.DefaultThumbnailURL(id)
}

func isHTTPURL(raw string) bool {
	lower := strings.ToLower(raw)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func isWebPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return strings.HasSuffix(strings.ToLower(raw), ".webp")
	}
	return strings.EqualFold(path.Ext(u.Path), ".webp")
}

func ytdlpError(op, target string, err error, stderr []byte) error {
	return executil.FormatCommandError("yt-dlp "+op, target, nil, err, stderr)
}
