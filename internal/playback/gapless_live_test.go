package playback

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/rroy-ar/ytm-wmp/internal/audio"
	"github.com/rroy-ar/ytm-wmp/internal/deps"
	"github.com/rroy-ar/ytm-wmp/internal/model"
)

// capturingSink records the PCM stream at several times real-time speed and
// reports what it has read as its position.
type capturingSink struct {
	*fakeSink
	mu  sync.Mutex
	pcm []byte
}

func (s *capturingSink) Play(ctx context.Context, src audio.Source) error {
	stop := context.AfterFunc(ctx, func() { _ = src.Close() })
	defer stop()
	buf := make([]byte, 100*audio.SampleRate/1000*audio.FrameSize)
	for {
		n, err := src.Read(buf)
		s.mu.Lock()
		s.pcm = append(s.pcm, buf[:n]...)
		s.mu.Unlock()
		if err != nil {
			return ctx.Err()
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (s *capturingSink) Position() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Duration(len(s.pcm)/audio.FrameSize) * time.Second / audio.SampleRate
}

// TestLiveGaplessIsSampleExact cuts one continuous tone into two tracks and
// checks that real ffmpeg processes put it back together without a seam.
func TestLiveGaplessIsSampleExact(t *testing.T) {
	if os.Getenv("YTM_WMP_LIVE_TEST") != "1" {
		t.Skip("set YTM_WMP_LIVE_TEST=1 to run the ffmpeg gapless test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ffmpeg, err := deps.Check(ctx, "ffmpeg")
	if err != nil {
		t.Skipf("ffmpeg unavailable: %v", err)
	}

	const frames, cut = 6 * audio.SampleRate, 3*audio.SampleRate + 12345
	tone := make([]byte, frames*audio.FrameSize)
	for i := range frames {
		v := math.Float32bits(float32(0.5 * math.Sin(2*math.Pi*440*float64(i)/audio.SampleRate)))
		binary.LittleEndian.PutUint32(tone[i*audio.FrameSize:], v)
		binary.LittleEndian.PutUint32(tone[i*audio.FrameSize+4:], v)
	}
	files := map[string][]byte{
		"/a": floatWAV(tone[:cut*audio.FrameSize]),
		"/b": floatWAV(tone[cut*audio.FrameSize:]),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.ServeContent(w, req, "t.wav", time.Time{}, bytes.NewReader(files[req.URL.Path]))
	}))
	defer srv.Close()

	resolver := newFakeResolver()
	resolver.onResolve = func(_ context.Context, id string) (model.StreamInfo, error) {
		return model.StreamInfo{URL: srv.URL + "/" + id}, nil
	}
	sink := &capturingSink{fakeSink: newFakeSink()}
	ctrl := NewController(resolver, audio.Opener{FFmpeg: ffmpeg.Path}, sink, WithTickInterval(10*time.Millisecond))
	runCtx, stop := context.WithCancel(ctx)
	go ctrl.Run(runCtx)
	defer func() {
		stop()
		waitDone(t, ctrl)
	}()

	ctrl.Send(SetQueue{AutoPlay: true, Tracks: []model.Track{
		{ID: "a", Duration: 3 * time.Second},
		{ID: "b", Duration: 3 * time.Second},
	}})
	deadline := time.Now().Add(20 * time.Second)
	for ctrl.Snapshot().State != StateEnded {
		if snap := ctrl.Snapshot(); snap.State == StateError || time.Now().After(deadline) {
			t.Fatalf("playback did not finish: state=%s err=%q", snap.State, snap.LastError)
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, ev := range drainAll(ctrl.Events()) {
		if sc, ok := ev.(StateChanged); ok && sc.From == StateEnded {
			t.Fatal("tracks were played by separate pipelines, not gaplessly")
		}
	}

	if len(sink.pcm) != len(tone) {
		t.Fatalf("captured %d frames, want %d", len(sink.pcm)/audio.FrameSize, frames)
	}
	if !bytes.Equal(sink.pcm, tone) {
		t.Fatal("captured PCM differs from the uncut tone")
	}
}

func drainAll(ch <-chan Event) (events []Event) {
	for {
		select {
		case ev := <-ch:
			events = append(events, ev)
		default:
			return events
		}
	}
}

// floatWAV wraps f32le stereo PCM in a WAV header.
func floatWAV(pcm []byte) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+len(pcm)))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, struct {
		Size                    uint32
		Format, Channels        uint16
		Rate, ByteRate          uint32
		BlockAlign, BitsPerSamp uint16
	}{16, 3, audio.Channels, audio.SampleRate, audio.SampleRate * audio.FrameSize, audio.FrameSize, 32})
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(pcm)))
	b.Write(pcm)
	return b.Bytes()
}
