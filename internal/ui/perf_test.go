package ui

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"

	"github.com/rroy-ar/ytm-wmp/internal/audio"
	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/playback"
	"github.com/rroy-ar/ytm-wmp/internal/skin"
)

func TestDrawSkipsUnchangedFramesAndRedrawsOnStateChange(t *testing.T) {
	s, err := skin.Open(filepath.Join("..", "..", "assets", "dev-skin"))
	if err != nil {
		t.Fatalf("Open(dev skin) = %v", err)
	}
	ctrl := newFakeController()
	ctrl.setSnapshot(playback.Snapshot{
		State:    playback.StatePaused,
		Track:    model.Track{ID: "0wRYvsfhsR8", Title: "Something About Us", Artist: "Daft Punk", Duration: 232 * time.Second},
		Position: 10 * time.Second,
		Duration: 232 * time.Second,
		Volume:   0.75,
		Queue:    []model.Track{{ID: "0wRYvsfhsR8", Title: "Something About Us", Artist: "Daft Punk", Duration: 232 * time.Second}},
		Index:    0,
	})

	g := NewGame(context.Background(), s, ctrl, &fakeAudioLifecycle{})
	defer g.Close()
	if err := g.Update(); err != nil {
		t.Fatalf("Update = %v", err)
	}

	screen := ebiten.NewImage(WindowWidth, g.canvasHeight())
	g.Draw(screen)
	if g.drawCount != 1 {
		t.Fatalf("initial drawCount = %d, want 1", g.drawCount)
	}

	// Repeated Draw with identical state skips rendering.
	for i := 0; i < 10; i++ {
		g.Draw(screen)
	}
	if g.drawCount != 1 {
		t.Fatalf("drawCount after unchanged draws = %d, want 1", g.drawCount)
	}

	// Advancing position across a 1-second boundary triggers redraw.
	ctrl.setSnapshot(playback.Snapshot{
		State:    playback.StatePaused,
		Track:    model.Track{ID: "0wRYvsfhsR8", Title: "Something About Us", Artist: "Daft Punk", Duration: 232 * time.Second},
		Position: 11 * time.Second,
		Duration: 232 * time.Second,
		Volume:   0.75,
		Queue:    []model.Track{{ID: "0wRYvsfhsR8", Title: "Something About Us", Artist: "Daft Punk", Duration: 232 * time.Second}},
		Index:    0,
	})
	if err := g.Update(); err != nil {
		t.Fatalf("Update pos = %v", err)
	}
	g.Draw(screen)
	if g.drawCount != 2 {
		t.Fatalf("drawCount after position second change = %d, want 2", g.drawCount)
	}

	// Pointer press triggers redraw.
	g.pointer.Update(MainPlayBounds().X, MainPlayBounds().Y, true, g.activeWidgets())
	g.Draw(screen)
	if g.drawCount != 3 {
		t.Fatalf("drawCount after pointer press = %d, want 3", g.drawCount)
	}
	g.pointer.Update(0, 0, false, g.activeWidgets())
	g.Draw(screen)
	if g.drawCount != 4 {
		t.Fatalf("drawCount after pointer release = %d, want 4", g.drawCount)
	}

	// Visualizer epoch change triggers redraw.
	g.visEpoch++
	g.Draw(screen)
	if g.drawCount != 5 {
		t.Fatalf("drawCount after visEpoch change = %d, want 5", g.drawCount)
	}

	// Debug toggle triggers redraw.
	g.toggleDebug()
	g.Draw(screen)
	if g.drawCount != 6 {
		t.Fatalf("drawCount after debug toggle = %d, want 6", g.drawCount)
	}
	g.toggleDebug()
	g.Draw(screen)
	if g.drawCount != 7 {
		t.Fatalf("drawCount after debug off = %d, want 7", g.drawCount)
	}

	// Passing a fresh offscreen image forces redraw even if state matches.
	screen2 := ebiten.NewImage(WindowWidth, g.canvasHeight())
	g.Draw(screen2)
	if g.drawCount != 8 {
		t.Fatalf("drawCount with new screen = %d, want 8", g.drawCount)
	}
}

func TestPlaylistClockRedrawsOnTheMainClockSecond(t *testing.T) {
	s, err := skin.Open(filepath.Join("..", "..", "assets", "dev-skin"))
	if err != nil {
		t.Fatalf("Open(dev skin) = %v", err)
	}
	ctrl := newFakeController()
	g := NewGame(context.Background(), s, ctrl, &fakeAudioLifecycle{})
	defer g.Close()
	var screen *ebiten.Image

	redrawsAt := func(pos time.Duration) uint64 {
		t.Helper()
		ctrl.setSnapshot(playback.Snapshot{State: playback.StatePaused, Position: pos, Duration: time.Minute})
		if err := g.Update(); err != nil {
			t.Fatalf("Update = %v", err)
		}
		if screen == nil {
			screen = ebiten.NewImage(WindowWidth, g.canvasHeight())
		}
		g.Draw(screen)
		return g.plCache.redraws
	}

	start := redrawsAt(10 * time.Second)
	if got := redrawsAt(10*time.Second + 900*time.Millisecond); got != start {
		t.Fatalf("playlist redraws within one second = %d, want %d", got, start)
	}
	if got := redrawsAt(11 * time.Second); got != start+1 {
		t.Fatalf("playlist redraws on the next second = %d, want %d", got, start+1)
	}
}

func MainPlayBounds() struct{ X, Y int } {
	return struct{ X, Y int }{X: 45, Y: 95}
}

func TestMinimizedWindowSkipsDrawAndVisualizer(t *testing.T) {
	s, err := skin.Open(filepath.Join("..", "..", "assets", "dev-skin"))
	if err != nil {
		t.Fatalf("Open(dev skin) = %v", err)
	}
	samples := make([]float32, audio.VisFFTSize)
	for i := range samples {
		samples[i] = float32(math.Sin(2 * math.Pi * 1000.0 * float64(i) / float64(audio.SampleRate)))
	}
	sink := &fakeSeqVisSink{
		fakeEQVisSink: fakeEQVisSink{samples: samples},
		seq:           1,
	}
	ctrl := newFakeController()
	ctrl.setSnapshot(playback.Snapshot{
		State:    playback.StatePlaying,
		Duration: 120 * time.Second,
	})

	pollCount := 0
	focused := true
	minimized := false
	g := NewGame(
		context.Background(),
		s,
		ctrl,
		sink,
		WithWindowStatePoller(func() (bool, bool) {
			pollCount++
			return focused, minimized
		}),
	)
	defer g.Close()

	if err := g.Update(); err != nil {
		t.Fatalf("Update 1 = %v", err)
	}
	if pollCount != 1 {
		t.Fatalf("pollCount on tick 1 = %d, want 1", pollCount)
	}
	screen := ebiten.NewImage(WindowWidth, g.canvasHeight())
	g.Draw(screen)
	if g.drawCount != 1 {
		t.Fatalf("drawCount = %d, want 1", g.drawCount)
	}

	// Minimize window on next polling tick (tick 7 -> 7%6 == 1).
	minimized = true
	sink.seq = 2
	for i := 0; i < 6; i++ {
		if err := g.Update(); err != nil {
			t.Fatalf("Update %d = %v", i, err)
		}
	}
	if pollCount != 2 {
		t.Fatalf("pollCount after 7 ticks = %d, want 2 (throttled)", pollCount)
	}
	if !g.windowMinimized {
		t.Fatal("expected windowMinimized=true after poller update")
	}
	fftBefore := g.visFFTCount
	sink.seq = 3
	for i := 0; i < 4; i++ {
		if err := g.Update(); err != nil {
			t.Fatalf("Update minimized %d = %v", i, err)
		}
		g.Draw(screen)
	}
	if g.visFFTCount != fftBefore {
		t.Fatalf("FFT ran while minimized: %d -> %d", fftBefore, g.visFFTCount)
	}
	if g.drawCount != 1 {
		t.Fatalf("Draw rendered while minimized: drawCount=%d, want 1", g.drawCount)
	}
}

func TestPanelCachesHitOnVisualizerOnlyUpdates(t *testing.T) {
	s, err := skin.Open(filepath.Join("..", "..", "assets", "dev-skin"))
	if err != nil {
		t.Fatalf("Open(dev skin) = %v", err)
	}
	queue := make([]model.Track, 15)
	for i := range queue {
		queue[i] = model.Track{
			ID:       fmt.Sprintf("track%02d", i),
			Title:    fmt.Sprintf("Long Song Title Number %02d For Ellipsis Cache", i),
			Artist:   "Artist Name",
			Duration: time.Duration(180+i) * time.Second,
		}
	}
	ctrl := newFakeController()
	ctrl.setSnapshot(playback.Snapshot{
		State:    playback.StatePlaying,
		Track:    queue[0],
		Position: 10 * time.Second,
		Duration: queue[0].Duration,
		Queue:    queue,
		Index:    0,
	})

	g := NewGame(context.Background(), s, ctrl, &fakeAudioLifecycle{})
	defer g.Close()
	g.panels[panelEQ].visible = true
	if err := g.Update(); err != nil {
		t.Fatalf("Update = %v", err)
	}

	screen := ebiten.NewImage(WindowWidth, g.canvasHeight())
	g.Draw(screen)
	if g.plCache.dirty || g.eqCache.dirty {
		t.Fatalf("expected panel caches clean after first Draw: plDirty=%v eqDirty=%v", g.plCache.dirty, g.eqCache.dirty)
	}
	plRedraws := g.plCache.redraws
	eqRedraws := g.eqCache.redraws

	// Simulate visualizer-only update while staying within the same second.
	g.visEpoch++
	g.Draw(screen)
	if g.drawCount != 2 {
		t.Fatalf("drawCount = %d, want 2", g.drawCount)
	}
	if g.plCache.dirty || g.plCache.redraws != plRedraws {
		t.Fatalf("playlist cache was unexpectedly invalidated by visualizer update: redraws %d -> %d", plRedraws, g.plCache.redraws)
	}
	if g.eqCache.dirty || g.eqCache.redraws != eqRedraws {
		t.Fatalf("EQ cache was unexpectedly invalidated by visualizer update: redraws %d -> %d", eqRedraws, g.eqCache.redraws)
	}
}

func newBenchGame(b *testing.B) (*Game, *fakeSeqVisSink, *fakeController, *ebiten.Image) {
	b.Helper()
	s, err := skin.Open(filepath.Join("..", "..", "assets", "dev-skin"))
	if err != nil {
		b.Fatalf("Open(dev skin) = %v", err)
	}
	queue := make([]model.Track, 20)
	for i := range queue {
		queue[i] = model.Track{
			ID:       fmt.Sprintf("benchTrack%02d", i),
			Title:    fmt.Sprintf("Track Title %02d - Something About Us (Album Version)", i),
			Artist:   "Daft Punk",
			Duration: time.Duration(200+i) * time.Second,
		}
	}
	samples := make([]float32, audio.VisFFTSize)
	for i := range samples {
		samples[i] = float32(math.Sin(2 * math.Pi * 1000.0 * float64(i) / float64(audio.SampleRate)))
	}
	sink := &fakeSeqVisSink{
		fakeEQVisSink: fakeEQVisSink{samples: samples},
		seq:           1,
	}
	ctrl := newFakeController()
	ctrl.setSnapshot(playback.Snapshot{
		State:    playback.StatePlaying,
		Track:    queue[0],
		Position: 45 * time.Second,
		Duration: queue[0].Duration,
		Volume:   0.8,
		Queue:    queue,
		Index:    0,
	})
	g := NewGame(context.Background(), s, ctrl, sink)
	g.panels[panelEQ].visible = true
	if err := g.Update(); err != nil {
		b.Fatalf("Update = %v", err)
	}
	screen := ebiten.NewImage(WindowWidth, g.canvasHeight())
	g.Draw(screen)
	return g, sink, ctrl, screen
}

func BenchmarkGameUpdate(b *testing.B) {
	g, sink, _, _ := newBenchGame(b)
	defer g.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink.seq = uint64(i + 1)
		if err := g.Update(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGameDrawSkipped(b *testing.B) {
	g, _, _, screen := newBenchGame(b)
	defer g.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		g.Draw(screen)
	}
}

func BenchmarkGameDrawActive(b *testing.B) {
	g, _, _, screen := newBenchGame(b)
	defer g.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		g.visEpoch = uint64(i + 1)
		g.Draw(screen)
	}
}
