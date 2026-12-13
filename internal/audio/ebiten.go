package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	ebitenaudio "github.com/hajimehoshi/ebiten/v2/audio"
)

// pcmPlayer is the subset of *ebitenaudio.Player the sink owns. Keeping it as
// an interface lets the lifecycle and teardown-order tests run without an audio
// device.
type pcmPlayer interface {
	Play()
	Pause()
	PauseAndStopReading()
	// IsPlaying turns false once the source has ended and every buffered
	// sample has been handed to the device (or while paused).
	IsPlaying() bool
	Position() time.Duration
	SetVolume(float64)
	Volume() float64
}

// drainPollInterval is how often Play checks whether the player has finished
// the samples it still buffers after the source reached EOF.
const drainPollInterval = 10 * time.Millisecond

type pcmBufferSizer interface {
	SetBufferSize(time.Duration)
}

type playerFactory func(io.Reader) (pcmPlayer, error)

// EbitenSink feeds the live ffmpeg PCM pipe to Ebitengine's audio context.
//
// Pause uses Player.Pause: it stops the clock but keeps the source and its
// buffer alive for an instant resume. Stopping and shutdown use
// PauseAndStopReading after closing the ffmpeg pipe, because that call blocks
// until an in-flight read returns.
type EbitenSink struct {
	initOnce sync.Once
	initErr  error
	factory  playerFactory

	mu           sync.Mutex
	player       pcmPlayer
	src          Source
	eqReader     *EQReader
	eqSettings   EQSettings
	balance      float64
	visRing      *VisRing
	pausePending bool
	paused       bool
	volume       float64
	bufferSize   time.Duration
	lastPos      time.Duration

	teardownMu sync.Mutex
}

// NewEbitenSink creates the Ebitengine-backed sink. Init must run after the
// Ebitengine game has started; it creates the process-wide 48 kHz context on
// the first Update tick.
func NewEbitenSink() *EbitenSink {
	return &EbitenSink{
		volume:  1,
		visRing: NewVisRing(VisRingCapacity),
	}
}

// newEbitenSink injects a player factory for tests.
func newEbitenSink(factory playerFactory) *EbitenSink {
	s := &EbitenSink{
		factory: factory,
		volume:  1,
		visRing: NewVisRing(VisRingCapacity),
	}
	if factory != nil {
		// Mark initialization done so tests that call Play directly do not
		// create a real audio device.
		s.initOnce.Do(func() {})
	}
	return s
}

// Init creates or adopts the audio context exactly once.
//
// Ebitengine allows one context per process. If another component already made
// one, reuse it only when the sample rate matches; silently accepting 44.1 kHz
// would make every stream play at the wrong speed.
func (s *EbitenSink) Init() error {
	s.initOnce.Do(func() {
		ctx := ebitenaudio.CurrentContext()
		if ctx == nil {
			ctx = ebitenaudio.NewContext(SampleRate)
		} else if ctx.SampleRate() != SampleRate {
			s.initErr = fmt.Errorf("audio context already exists at %d Hz, want %d Hz", ctx.SampleRate(), SampleRate)
			return
		}
		s.factory = func(r io.Reader) (pcmPlayer, error) {
			player, err := ctx.NewPlayerF32(r)
			if err != nil {
				return nil, err
			}
			return player, nil
		}
	})
	return s.initErr
}

// Play consumes src until it ends or ctx is canceled. On a natural end it
// returns only after the samples still buffered in the player were heard.
//
// The player asks the ffmpeg pipe for data on its own goroutine. On teardown we
// close the source first: a read blocked on a stalled network pipe must return
// before PauseAndStopReading is allowed to wait for it.
func (s *EbitenSink) Play(ctx context.Context, src Source) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.Init(); err != nil {
		return err
	}

	s.mu.Lock()
	factory := s.factory
	startPaused := s.pausePending
	s.pausePending = false
	eqSettings := s.eqSettings
	balance := s.balance
	vis := s.visRing
	s.mu.Unlock()
	if factory == nil {
		return errors.New("audio context is not initialized")
	}

	if vis != nil {
		vis.Reset()
	}
	eqReader := NewEQReader(src, eqSettings)
	eqReader.SetBalance(balance)
	tap := NewVisTapReader(eqReader, vis)

	player, err := factory(tap)
	if err != nil {
		return fmt.Errorf("creating audio player: %w", err)
	}

	// Publish the player before starting it so a pause arriving immediately
	// after a click cannot race past the pending Play call. A pause requested
	// while yt-dlp was resolving is applied here instead of being lost.
	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		_ = src.Close()
		player.PauseAndStopReading()
		if vis != nil {
			vis.Reset()
		}
		return err
	}
	s.player = player
	s.src = src
	s.eqReader = eqReader
	s.lastPos = 0
	vol := ClampVolume(s.volume)
	if s.bufferSize > 0 {
		if bs, ok := player.(pcmBufferSizer); ok {
			bs.SetBufferSize(s.bufferSize)
		}
	}
	player.SetVolume(vol)
	paused := startPaused || s.pausePending
	s.pausePending = false
	s.paused = paused
	if paused {
		player.Pause()
	} else {
		player.Play()
	}
	s.mu.Unlock()

	select {
	case <-ctx.Done():
		slog.Debug("audio sink canceled", "err", ctx.Err(), "frames", src.Frames())
		s.teardown(player, src, false)
		return ctx.Err()
	case <-src.Done():
		slog.Debug("audio source done", "err", src.Err(), "frames", src.Frames())
		err := s.drain(ctx, player)
		s.teardown(player, src, false)
		return err
	}
}

// drain waits until player has played everything it buffered before the source
// ended. The player reads ahead by its whole buffer (0.5s by default), so
// tearing it down right at source EOF would cut off the end of the track. A
// user pause simply extends the wait.
func (s *EbitenSink) drain(ctx context.Context, player pcmPlayer) error {
	ticker := time.NewTicker(drainPollInterval)
	defer ticker.Stop()
	for {
		s.mu.Lock()
		done := s.player != player || (!s.paused && !player.IsPlaying())
		s.mu.Unlock()
		if done {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Begin clears pause intent and cached position left over from a previous
// session. The playback layer calls it once per new play attempt.
func (s *EbitenSink) Begin() {
	s.mu.Lock()
	s.pausePending = false
	s.paused = false
	s.lastPos = 0
	s.mu.Unlock()
}

// SetVolume clamps volume to [0, 1] and applies it to the active player as well
// as future players created by Play.
func (s *EbitenSink) SetVolume(volume float64) {
	volume = ClampVolume(volume)
	s.mu.Lock()
	s.volume = volume
	player := s.player
	s.mu.Unlock()

	if player != nil {
		player.SetVolume(volume)
	}
}

// Volume returns the configured output volume in [0, 1].
func (s *EbitenSink) Volume() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.volume
}

// SetBufferSize configures the audio player buffer duration (0 restores default).
func (s *EbitenSink) SetBufferSize(d time.Duration) {
	if d < 0 {
		d = 0
	} else if d > 5*time.Second {
		d = 5 * time.Second
	}
	s.mu.Lock()
	s.bufferSize = d
	player := s.player
	s.mu.Unlock()

	if player != nil {
		if bs, ok := player.(pcmBufferSizer); ok {
			bs.SetBufferSize(d)
		}
	}
}

// BufferSize returns the configured audio player buffer duration (0 = default).
func (s *EbitenSink) BufferSize() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bufferSize
}

// Position returns the playback position of the active stream (or the final
// position captured before teardown until the next Begin).
func (s *EbitenSink) Position() time.Duration {
	s.mu.Lock()
	player := s.player
	lastPos := s.lastPos
	s.mu.Unlock()

	if player != nil {
		return player.Position()
	}
	return lastPos
}

// Pause stops the clock but keeps ffmpeg and the buffered pipe alive. If the
// player has not been created yet (resolution is still running), the request is
// remembered and applied before the first Play call.
func (s *EbitenSink) Pause() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pausePending = true
	s.paused = true
	if s.player != nil {
		s.player.Pause()
	}
}

// Resume continues a paused player without recreating the stream.
func (s *EbitenSink) Resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pausePending = false
	s.paused = false
	if s.player != nil {
		s.player.Play()
	}
}

// SetEQ updates the equalizer settings for the active stream and future streams.
func (s *EbitenSink) SetEQ(settings EQSettings) {
	settings = ClampEQSettings(settings)
	s.mu.Lock()
	s.eqSettings = settings
	eq := s.eqReader
	s.mu.Unlock()

	if eq != nil {
		eq.SetEQ(settings)
	}
}

// EQ returns the current equalizer settings.
func (s *EbitenSink) EQ() EQSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.eqSettings
}

// SetBalance clamps balance to [-1, 1] (0 = center) and applies it to the
// active stream and future streams.
func (s *EbitenSink) SetBalance(balance float64) {
	balance = ClampBalance(balance)
	s.mu.Lock()
	s.balance = balance
	eq := s.eqReader
	s.mu.Unlock()

	if eq != nil {
		eq.SetBalance(balance)
	}
}

// Balance returns the current stereo balance in [-1, 1].
func (s *EbitenSink) Balance() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.balance
}

// ReadVisSamples copies up to len(dst) recent mono PCM samples for visualization.
func (s *EbitenSink) ReadVisSamples(dst []float32) int {
	if s.visRing == nil {
		return 0
	}
	return s.visRing.Latest(dst)
}

// ReadVisSamplesWithSeq atomically copies recent samples and returns the matching
// visualizer sequence counter.
func (s *EbitenSink) ReadVisSamplesWithSeq(dst []float32) (int, uint64) {
	if s.visRing == nil {
		return 0, 0
	}
	return s.visRing.LatestWithSeq(dst)
}

// VisSeq returns the monotonic visualizer ring sequence counter, or 0 if unset.
func (s *EbitenSink) VisSeq() uint64 {
	if s.visRing == nil {
		return 0
	}
	return s.visRing.Seq()
}

// Close stops the current player and releases ffmpeg. It is safe to call more
// than once and while Play is unwinding.
func (s *EbitenSink) Close() {
	s.mu.Lock()
	player := s.player
	src := s.src
	s.player = nil
	s.src = nil
	s.eqReader = nil
	vis := s.visRing
	s.mu.Unlock()

	if player != nil {
		s.teardown(player, src, true)
	} else if vis != nil {
		vis.Reset()
	}
}

func (s *EbitenSink) teardown(player pcmPlayer, src Source, forceReset bool) {
	s.teardownMu.Lock()
	defer s.teardownMu.Unlock()

	pos := player.Position()
	if src != nil {
		_ = src.Close()
	}
	player.PauseAndStopReading()

	s.mu.Lock()
	if s.player == player || (forceReset && s.player == nil) {
		s.lastPos = pos
		s.player = nil
		s.src = nil
		s.eqReader = nil
		s.pausePending = false
		if s.visRing != nil {
			s.visRing.Reset()
		}
	}
	s.mu.Unlock()
}
