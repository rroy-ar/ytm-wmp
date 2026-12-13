// Package store implements versioned atomic JSON configuration persistence
// and safe file writes for ytm-wmp.
//
// It stays pure Go (no Ebitengine, playback, or ytdlp imports) and stores only
// track IDs and display metadata, never signed stream URLs or cookies.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/rroy-ar/ytm-wmp/internal/model"
)

const (
	// CurrentVersion is the latest supported config.json schema version.
	CurrentVersion = 1

	// Window keys inside Config.Windows.
	WindowMain     = "main"
	WindowEQ       = "eq"
	WindowPlaylist = "playlist"

	// Repeat mode strings persisted in Config.Repeat.
	RepeatOff = "off"
	RepeatAll = "all"
	RepeatOne = "one"

	// DefaultCacheMaxMB is the default artwork disk cache cap in megabytes.
	DefaultCacheMaxMB = 256

	// MaxCrossfadeSec matches playback.MaxCrossfade.
	MaxCrossfadeSec = 12
	// DefaultSaveDebounce is how long UI state changes wait before flushing.
	DefaultSaveDebounce = 500 * time.Millisecond
)

// ErrUnsupportedVersion indicates config.json was written by a newer schema.
var ErrUnsupportedVersion = errors.New("unsupported config schema version")

// WindowState records visibility, shade state, and optional coordinates for a rack panel.
type WindowState struct {
	Visible bool `json:"visible"`
	Shaded  bool `json:"shaded,omitempty"`
	X       int  `json:"x,omitempty"`
	Y       int  `json:"y,omitempty"`
}

// ToolPaths stores optional user-configured overrides for external binaries.
type ToolPaths struct {
	YTDLP  string `json:"yt_dlp,omitempty"`
	FFmpeg string `json:"ffmpeg,omitempty"`
}

// TrackRef persists a queue entry by YouTube video ID and display metadata,
// never a signed stream URL.
type TrackRef struct {
	ID           string `json:"id"`
	Title        string `json:"title,omitempty"`
	Artist       string `json:"artist,omitempty"`
	Album        string `json:"album,omitempty"`
	DurationSec  int64  `json:"duration_sec,omitempty"`
	ThumbnailURL string `json:"thumbnail_url,omitempty"`
}

// TrackRefFromModel converts a model.Track into a persistence-safe TrackRef.
func TrackRefFromModel(tr model.Track) TrackRef {
	id := model.NormalizeTrackID(tr.ID)
	var durSec int64
	if tr.Duration > 0 {
		durSec = int64(math.Round(tr.Duration.Seconds()))
	}
	thumb := strings.TrimSpace(tr.ThumbnailURL)
	if strings.Contains(strings.ToLower(thumb), "googlevideo.com") {
		thumb = ""
	}
	return TrackRef{
		ID:           id,
		Title:        strings.TrimSpace(tr.Title),
		Artist:       strings.TrimSpace(tr.Artist),
		Album:        strings.TrimSpace(tr.Album),
		DurationSec:  durSec,
		ThumbnailURL: thumb,
	}
}

const maxTrackDurationSec = math.MaxInt64 / int64(time.Second)

// Sanitize returns a normalized, persistence-safe copy of r without mutating
// strings or overflowing time.Duration.
func (r TrackRef) Sanitize() TrackRef {
	id := model.NormalizeTrackID(r.ID)
	durSec := r.DurationSec
	if durSec < 0 {
		durSec = 0
	} else if durSec > maxTrackDurationSec {
		durSec = maxTrackDurationSec
	}
	thumb := strings.TrimSpace(r.ThumbnailURL)
	if strings.Contains(strings.ToLower(thumb), "googlevideo.com") {
		thumb = ""
	}
	return TrackRef{
		ID:           id,
		Title:        strings.TrimSpace(r.Title),
		Artist:       strings.TrimSpace(r.Artist),
		Album:        strings.TrimSpace(r.Album),
		DurationSec:  durSec,
		ThumbnailURL: thumb,
	}
}

// ToModel converts a persisted TrackRef back into a model.Track.
func (r TrackRef) ToModel() model.Track {
	clean := r.Sanitize()
	var dur time.Duration
	if clean.DurationSec > 0 {
		dur = time.Duration(clean.DurationSec) * time.Second
	}
	return model.Track{
		ID:           clean.ID,
		Title:        clean.Title,
		Artist:       clean.Artist,
		Album:        clean.Album,
		Duration:     dur,
		ThumbnailURL: clean.ThumbnailURL,
	}
}

// TrackRefsFromModel converts a slice of model.Tracks, skipping blank IDs.
func TrackRefsFromModel(tracks []model.Track) []TrackRef {
	if len(tracks) == 0 {
		return nil
	}
	out := make([]TrackRef, 0, len(tracks))
	for _, tr := range tracks {
		ref := TrackRefFromModel(tr)
		if ref.ID != "" {
			out = append(out, ref)
		}
	}
	return out
}

// TracksToModel converts persisted TrackRefs back into model.Tracks.
func TracksToModel(refs []TrackRef) []model.Track {
	if len(refs) == 0 {
		return nil
	}
	out := make([]model.Track, 0, len(refs))
	for _, ref := range refs {
		tr := ref.ToModel()
		if tr.ID != "" {
			out = append(out, tr)
		}
	}
	return out
}

// Config is the versioned application state stored in config.json.
type Config struct {
	Version       int                    `json:"version"`
	Skin          string                 `json:"skin,omitempty"`
	Volume        float64                `json:"volume"`
	Balance       float64                `json:"balance,omitempty"`
	Scale         float64                `json:"scale"`
	BufferMs      int                    `json:"buffer_ms,omitempty"`
	CacheDir      string                 `json:"cache_dir,omitempty"`
	CacheMaxMB    int                    `json:"cache_max_mb"`
	Windows       map[string]WindowState `json:"windows"`
	BrowserMode   bool                   `json:"browser_mode,omitempty"`
	TimeRemaining bool                   `json:"time_remaining,omitempty"`
	Queue         []TrackRef             `json:"queue,omitempty"`
	QueueIndex    int                    `json:"queue_index"`
	Shuffle       bool                   `json:"shuffle,omitempty"`
	Repeat        string                 `json:"repeat"`
	Autoplay      bool                   `json:"autoplay"`
	Gapless       bool                   `json:"gapless"`
	CrossfadeSec  int                    `json:"crossfade_sec"`
	LastSearch    string                 `json:"last_search,omitempty"`
	ToolPaths     ToolPaths              `json:"tool_paths,omitempty"`
}

// DefaultConfig returns fresh v1 defaults matching the classic Winamp rack.
func DefaultConfig() Config {
	return Config{
		Version:    CurrentVersion,
		Volume:     1.0,
		Scale:      1,
		CacheMaxMB: DefaultCacheMaxMB,
		Windows: map[string]WindowState{
			WindowMain:     {Visible: true},
			WindowEQ:       {Visible: false},
			WindowPlaylist: {Visible: true},
		},
		QueueIndex: -1,
		Repeat:     RepeatOff,
		Autoplay:   true,
		Gapless:    true,
	}
}

// Migrate decodes raw config JSON, upgrades older schema versions, and clamps
// fields into safe ranges.
func Migrate(raw []byte) (Config, error) {
	cfg := DefaultConfig()
	cfg.Version = 0
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("parsing config: %w", err)
	}
	if cfg.Version < 0 || cfg.Version > CurrentVersion {
		return Config{}, fmt.Errorf("%w: got %d, max %d", ErrUnsupportedVersion, cfg.Version, CurrentVersion)
	}

	// Version 0 -> 1 migration: defaults were pre-populated before unmarshal.
	cfg.Version = CurrentVersion
	return Sanitize(cfg), nil
}

// SanitizeScale clamps scale to [1.0, 2.0] and rounds to the nearest 0.10 increment.
func SanitizeScale(scale float64) float64 {
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale < 1.0 {
		return 1.0
	}
	if scale > 2.0 {
		return 2.0
	}
	return math.Round(scale*10) / 10
}

// Sanitize clamps numeric values, normalizes repeat/scale/window defaults, and
// filters invalid queue entries.
func Sanitize(cfg Config) Config {
	cfg.Version = CurrentVersion
	cfg.Skin = strings.TrimSpace(cfg.Skin)
	cfg.CacheDir = strings.TrimSpace(cfg.CacheDir)
	cfg.ToolPaths.YTDLP = strings.TrimSpace(cfg.ToolPaths.YTDLP)
	cfg.ToolPaths.FFmpeg = strings.TrimSpace(cfg.ToolPaths.FFmpeg)

	if math.IsNaN(cfg.Volume) || cfg.Volume < 0 {
		cfg.Volume = 0
	} else if cfg.Volume > 1 {
		cfg.Volume = 1
	}

	if math.IsNaN(cfg.Balance) {
		cfg.Balance = 0
	} else if cfg.Balance < -1 {
		cfg.Balance = -1
	} else if cfg.Balance > 1 {
		cfg.Balance = 1
	}

	cfg.Scale = SanitizeScale(cfg.Scale)

	if cfg.BufferMs < 0 {
		cfg.BufferMs = 0
	} else if cfg.BufferMs > 5000 {
		cfg.BufferMs = 5000
	}

	cfg.CrossfadeSec = min(max(cfg.CrossfadeSec, 0), MaxCrossfadeSec)

	if cfg.CacheMaxMB < 0 {
		cfg.CacheMaxMB = 0
	}

	switch strings.ToLower(strings.TrimSpace(cfg.Repeat)) {
	case RepeatAll:
		cfg.Repeat = RepeatAll
	case RepeatOne:
		cfg.Repeat = RepeatOne
	default:
		cfg.Repeat = RepeatOff
	}

	windows := make(map[string]WindowState, len(cfg.Windows)+3)
	for k, v := range cfg.Windows {
		windows[k] = v
	}
	if _, ok := windows[WindowMain]; !ok {
		windows[WindowMain] = WindowState{Visible: true}
	}
	if _, ok := windows[WindowEQ]; !ok {
		windows[WindowEQ] = WindowState{Visible: false}
	}
	if _, ok := windows[WindowPlaylist]; !ok {
		windows[WindowPlaylist] = WindowState{Visible: true}
	}
	cfg.Windows = windows

	if len(cfg.Queue) > 0 {
		clean := make([]TrackRef, 0, len(cfg.Queue))
		origIdx := cfg.QueueIndex
		droppedBefore := 0
		for i, ref := range cfg.Queue {
			norm := ref.Sanitize()
			if norm.ID != "" {
				clean = append(clean, norm)
			} else if origIdx >= 0 && i < origIdx {
				droppedBefore++
			}
		}
		cfg.Queue = clean
		if origIdx >= 0 {
			cfg.QueueIndex = origIdx - droppedBefore
		}
	}
	if len(cfg.Queue) == 0 {
		cfg.Queue = nil
		cfg.QueueIndex = -1
	} else if cfg.QueueIndex < 0 {
		cfg.QueueIndex = 0
	} else if cfg.QueueIndex >= len(cfg.Queue) {
		cfg.QueueIndex = len(cfg.Queue) - 1
	}

	return cfg
}

// Load reads and migrates config.json from path. When path does not exist, it
// returns DefaultConfig(), existed=false, err=nil.
func Load(path string) (cfg Config, existed bool, err error) {
	if strings.TrimSpace(path) == "" {
		return DefaultConfig(), false, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultConfig(), false, nil
		}
		return DefaultConfig(), false, err
	}
	cfg, err = Migrate(raw)
	if err != nil {
		return DefaultConfig(), true, err
	}
	return cfg, true, nil
}

// Save sanitizes, marshals, and atomically writes cfg to path.
func Save(path string, cfg Config) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	data, err := marshalConfig(cfg)
	if err != nil {
		return err
	}
	return AtomicWriteFile(path, data)
}

func marshalConfig(cfg Config) ([]byte, error) {
	cfg = Sanitize(cfg)
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// AtomicWriteFile writes data to a temporary file in the destination directory,
// syncs it to disk, and renames it atomically over path.
func AtomicWriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		if runtime.GOOS == "windows" {
			backupPath := path + ".bak"
			_ = os.Remove(backupPath)
			hadOrig := os.Rename(path, backupPath) == nil
			if err2 := os.Rename(tmpPath, path); err2 == nil {
				if hadOrig {
					_ = os.Remove(backupPath)
				}
				cleanup = false
				return nil
			}
			if hadOrig {
				_ = os.Rename(backupPath, path)
			}
		}
		return err
	}
	cleanup = false
	return nil
}

const (
	initialSaveBackoff = 2 * time.Second
	maxSaveBackoff     = 60 * time.Second
)

// DebouncedFileSaver batches rapid updates and performs AtomicWriteFile off the
// caller's thread during MaybeFlush, with exponential error backoff and
// synchronous Flush for shutdown.
type DebouncedFileSaver struct {
	path     string
	debounce time.Duration
	now      func() time.Time

	mu        sync.Mutex
	dirty     bool
	dirtyGen  uint64
	saveAt    time.Time
	backoff   time.Duration
	writing   bool
	writeDone chan struct{}
	lastErr   error
}

// NewDebouncedFileSaver creates a thread-safe DebouncedFileSaver targeting path.
func NewDebouncedFileSaver(path string, debounce time.Duration, now func() time.Time) *DebouncedFileSaver {
	if debounce <= 0 {
		debounce = DefaultSaveDebounce
	}
	if now == nil {
		now = time.Now
	}
	return &DebouncedFileSaver{
		path:     path,
		debounce: debounce,
		now:      now,
	}
}

// MarkDirty schedules a save after the debounce interval.
func (d *DebouncedFileSaver) MarkDirty() {
	if d == nil || d.path == "" {
		return
	}
	d.mu.Lock()
	d.dirty = true
	d.dirtyGen++
	d.backoff = 0
	d.saveAt = d.now().Add(d.debounce)
	d.mu.Unlock()
}

// Dirty reports whether an unpersisted change is pending.
func (d *DebouncedFileSaver) Dirty() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	dirty := d.dirty
	d.mu.Unlock()
	return dirty
}

// MaybeFlush asynchronously writes marshal() if dirty and the debounce deadline
// (or error backoff deadline) has passed, so callers on the UI thread never
// block on fsync.
func (d *DebouncedFileSaver) MaybeFlush(marshal func() ([]byte, error)) error {
	if d == nil || d.path == "" {
		return nil
	}
	d.mu.Lock()
	if d.writing || !d.dirty || d.now().Before(d.saveAt) {
		err := d.lastErr
		d.lastErr = nil
		d.mu.Unlock()
		return err
	}
	gen := d.dirtyGen
	path := d.path
	d.writing = true
	done := make(chan struct{})
	d.writeDone = done
	prevErr := d.lastErr
	d.lastErr = nil
	d.mu.Unlock()

	data, err := marshal()
	if err != nil {
		d.mu.Lock()
		d.finishWriteLocked(gen, err)
		d.mu.Unlock()
		close(done)
		return err
	}

	go func() {
		writeErr := AtomicWriteFile(path, data)
		d.mu.Lock()
		d.finishWriteLocked(gen, writeErr)
		if writeErr != nil {
			d.lastErr = writeErr
		}
		d.mu.Unlock()
		close(done)
	}()
	return prevErr
}

// Wait blocks until any in-flight asynchronous write completes and returns its
// error, if any.
func (d *DebouncedFileSaver) Wait() error {
	if d == nil {
		return nil
	}
	for {
		d.mu.Lock()
		writing := d.writing
		done := d.writeDone
		err := d.lastErr
		if !writing {
			d.lastErr = nil
			d.mu.Unlock()
			return err
		}
		d.mu.Unlock()
		<-done
	}
}

// Flush waits for any in-flight write and immediately persists marshal() if dirty.
func (d *DebouncedFileSaver) Flush(marshal func() ([]byte, error)) error {
	if d == nil || d.path == "" {
		return nil
	}
	for {
		d.mu.Lock()
		if d.writing {
			done := d.writeDone
			d.mu.Unlock()
			<-done
			continue
		}
		if !d.dirty {
			err := d.lastErr
			d.lastErr = nil
			d.mu.Unlock()
			return err
		}
		gen := d.dirtyGen
		path := d.path
		d.writing = true
		done := make(chan struct{})
		d.writeDone = done
		d.lastErr = nil
		d.mu.Unlock()

		data, err := marshal()
		if err == nil {
			err = AtomicWriteFile(path, data)
		}
		d.mu.Lock()
		d.finishWriteLocked(gen, err)
		d.mu.Unlock()
		close(done)
		return err
	}
}

func (d *DebouncedFileSaver) finishWriteLocked(gen uint64, err error) {
	d.writing = false
	if err == nil {
		d.backoff = 0
		if d.dirtyGen == gen {
			d.dirty = false
		}
		return
	}
	if d.backoff == 0 {
		d.backoff = initialSaveBackoff
	} else {
		d.backoff *= 2
		if d.backoff > maxSaveBackoff {
			d.backoff = maxSaveBackoff
		}
	}
	if d.dirtyGen == gen {
		d.saveAt = d.now().Add(d.backoff)
	}
}

// DebouncedSaver batches rapid configuration updates on the UI thread and
// flushes atomically once the debounce period elapses or on explicit Flush.
type DebouncedSaver struct {
	inner *DebouncedFileSaver
}

// NewDebouncedSaver creates a DebouncedSaver targeting path.
func NewDebouncedSaver(path string, debounce time.Duration, now func() time.Time) *DebouncedSaver {
	return &DebouncedSaver{inner: NewDebouncedFileSaver(path, debounce, now)}
}

// MarkDirty schedules a save after the debounce interval.
func (d *DebouncedSaver) MarkDirty() {
	if d != nil {
		d.inner.MarkDirty()
	}
}

// Dirty reports whether an unpersisted change is pending.
func (d *DebouncedSaver) Dirty() bool {
	return d != nil && d.inner.Dirty()
}

// Wait blocks until any in-flight asynchronous save completes.
func (d *DebouncedSaver) Wait() error {
	if d == nil {
		return nil
	}
	return d.inner.Wait()
}

func marshalConfigJSON(buildCfg func() Config) func() ([]byte, error) {
	return func() ([]byte, error) {
		return marshalConfig(buildCfg())
	}
}

// MaybeFlush asynchronously saves buildCfg() if dirty and the debounce deadline has passed.
func (d *DebouncedSaver) MaybeFlush(buildCfg func() Config) error {
	if d == nil {
		return nil
	}
	return d.inner.MaybeFlush(marshalConfigJSON(buildCfg))
}

// Flush waits for any pending async write and immediately saves buildCfg() if dirty.
func (d *DebouncedSaver) Flush(buildCfg func() Config) error {
	if d == nil {
		return nil
	}
	return d.inner.Flush(marshalConfigJSON(buildCfg))
}
