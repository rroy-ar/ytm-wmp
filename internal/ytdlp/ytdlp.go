// Package ytdlp resolves YouTube targets to direct audio stream URLs.
//
// It owns the process invocation and the URL cache, but no playback state. The
// Runner and clock are injectable so tests never invoke the real yt-dlp.
package ytdlp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rroy-ar/ytm-wmp/internal/executil"
	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/ttlcache"
)

const (
	// DefaultTTL mirrors the PoC: YouTube signs URLs for roughly six hours, so
	// reuse them for five and resolve again before the signature is likely to
	// expire.
	DefaultTTL = 5 * time.Hour

	// DefaultResolveTimeout caps a single yt-dlp -g invocation so a stalled
	// network request cannot hang playback resolution indefinitely.
	DefaultResolveTimeout = 30 * time.Second

	defaultBinary = "yt-dlp"

	// DefaultMaxStdoutBytes caps yt-dlp -g stdout so runaway output cannot OOM.
	DefaultMaxStdoutBytes int64 = 256 << 10
	defaultStderrLimit          = 64 << 10
)

var (
	// ErrResolve means yt-dlp could not produce a stream URL.
	ErrResolve = errors.New("yt-dlp could not resolve stream")
	// ErrOutputTooLarge means yt-dlp stdout exceeded the configured cap.
	ErrOutputTooLarge = errors.New("yt-dlp output exceeded maximum size")
)

// Runner executes an external command and returns stdout, stderr, and the
// process error separately. Tests replace this with a fake.
type Runner = executil.Runner

// ExecRunner is the production Runner with bounded stdout and stderr.
type ExecRunner struct {
	MaxBytes int64
}

func (r ExecRunner) Output(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	maxBytes := r.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxStdoutBytes
	}
	stdout, stderr, err := executil.LimitedRunner{
		MaxStdout: maxBytes,
		MaxStderr: defaultStderrLimit,
	}.Output(ctx, name, args...)
	if errors.Is(err, executil.ErrOutputTooLarge) {
		return stdout, stderr, fmt.Errorf("%w: %w", ErrOutputTooLarge, err)
	}
	return stdout, stderr, err
}

// Resolver resolves targets and caches the resulting URL by video ID.
type Resolver struct {
	runner  Runner
	binary  string
	ttl     time.Duration
	timeout time.Duration
	now     func() time.Time

	mu    sync.Mutex
	cache *ttlcache.Cache[string, model.StreamInfo]
}

// Option customizes a Resolver; it is only used by tests and main wiring.
type Option func(*Resolver)

// WithRunner replaces the command runner.
func WithRunner(runner Runner) Option {
	return func(r *Resolver) {
		if runner != nil {
			r.runner = runner
		}
	}
}

// WithClock replaces the time source used by the cache.
func WithClock(now func() time.Time) Option {
	return func(r *Resolver) {
		if now != nil {
			r.now = now
		}
	}
}

// WithTTL changes how long resolved URLs are reused. ttl <= 0 disables caching.
func WithTTL(ttl time.Duration) Option {
	return func(r *Resolver) { r.ttl = ttl }
}

// WithTimeout sets the maximum duration for a single yt-dlp -g resolution.
// d <= 0 disables the per-resolve timeout.
func WithTimeout(d time.Duration) Option {
	return func(r *Resolver) { r.timeout = d }
}

// WithBinary sets the yt-dlp executable path.
func WithBinary(path string) Option {
	return func(r *Resolver) {
		if path != "" {
			r.binary = path
		}
	}
}

// New creates a Resolver with production defaults.
func New(opts ...Option) *Resolver {
	r := &Resolver{
		runner:  ExecRunner{},
		binary:  defaultBinary,
		ttl:     DefaultTTL,
		timeout: DefaultResolveTimeout,
		now:     time.Now,
	}
	for _, opt := range opts {
		opt(r)
	}
	r.cache = ttlcache.New[string, model.StreamInfo](r.ttl, r.now)
	return r
}

// SetBinary updates the yt-dlp executable path used for subsequent resolutions.
func (r *Resolver) SetBinary(path string) {
	path = strings.TrimSpace(path)
	if path == "" {
		path = defaultBinary
	}
	r.mu.Lock()
	r.binary = path
	r.mu.Unlock()
}

// Binary returns the currently configured yt-dlp executable path.
func (r *Resolver) Binary() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.binary
}

// Resolve returns a playable stream URL for target.
//
// target may be a YouTube video ID, a watch/short URL, or a yt-dlp search
// query. Cache entries are keyed by video ID when one can be extracted, so a
// bare ID and its watch URL share one entry.
func (r *Resolver) Resolve(ctx context.Context, target string) (model.StreamInfo, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return model.StreamInfo{}, errors.New("empty track target")
	}

	key := cacheKey(target)
	if cached, ok := r.cache.Get(key); ok {
		return cached, nil
	}

	r.mu.Lock()
	binary := r.binary
	timeout := r.timeout
	r.mu.Unlock()

	args := []string{
		"-f", "bestaudio/best",
		"--no-warnings",
		"--no-playlist",
		"-g", resolveTarget(target),
	}

	runCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	stdout, stderr, err := r.runner.Output(runCtx, binary, args...)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return model.StreamInfo{}, ctxErr
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return model.StreamInfo{}, fmt.Errorf("%w for %q: %w", ErrResolve, target, context.DeadlineExceeded)
		}
		return model.StreamInfo{}, resolveError(target, err, stderr)
	}

	streamURL := firstNonEmptyLine(stdout)
	if streamURL == "" {
		return model.StreamInfo{}, fmt.Errorf("%w for %q: yt-dlp returned no URL", ErrResolve, target)
	}

	info := model.StreamInfo{URL: streamURL}
	if r.ttl > 0 {
		info.ExpiresAt = r.now().Add(r.ttl)
		r.cache.Set(key, info)
	}

	return info, nil
}

// Forget drops a cached URL. Playback calls it after a zero-frame stream so the
// next attempt resolves a fresh signature.
func (r *Resolver) Forget(target string) {
	r.cache.Delete(cacheKey(strings.TrimSpace(target)))
}

func cacheKey(target string) string {
	if id := model.VideoID(target); id != "" {
		return id
	}
	return target
}

// resolveTarget turns a bare video ID into a URL yt-dlp reliably recognizes.
// URLs and search queries are passed through untouched.
func resolveTarget(target string) string {
	if model.IsVideoID(target) {
		return "https://www.youtube.com/watch?v=" + target
	}
	return target
}

// VideoID extracts a YouTube video ID from a bare ID or common YouTube URL
// shapes. It returns "" for search queries and non-YouTube targets.
func VideoID(target string) string {
	return model.VideoID(target)
}

// IsVideoID reports whether s matches the 11-character YouTube video ID shape.
func IsVideoID(s string) bool {
	return model.IsVideoID(s)
}

func firstNonEmptyLine(out []byte) string {
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

func resolveError(target string, err error, stderr []byte) error {
	return executil.FormatCommandError("yt-dlp", target, ErrResolve, err, stderr)
}
