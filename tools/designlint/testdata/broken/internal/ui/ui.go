package ui

import (
	"os"
	"slices"

	"github.com/hajimehoshi/ebiten/v2"

	"github.com/rroy-ar/ytm-wmp/internal/audio"
	"github.com/rroy-ar/ytm-wmp/internal/playback"
	"github.com/rroy-ar/ytm-wmp/internal/ytdlp" // want layering
)

var _ = ytdlp.Resolve

var concrete *audio.EbitenSink // want ui-audio

type AudioLifecycle interface{ Close() }

type panel interface{ render() }

type Game struct {
	sink  AudioLifecycle
	snap  playback.Snapshot
	panel panel
	tex   *ebiten.Image
}

func (g *Game) Draw(screen *ebiten.Image) {
	g.drawMain()
	g.panel.render()
}

func (g *Game) drawMain() {
	g.tex = ebiten.NewImage(1, 1) // want draw-pure
}

type playlist struct{}

// render is only reachable through the panel interface.
func (playlist) render() {
	_, _ = os.ReadFile("playlist.m3u") // want draw-pure
}

func (g *Game) Update() error {
	g.tex = ebiten.NewImage(1, 1)
	go func() {
		g.tex = ebiten.NewImage(1, 1) // want texture-thread
	}()
	if s, ok := g.sink.(interface{ SetEQ(int) }); ok {
		s.SetEQ(1)
	}
	if s, ok := g.sink.(interface{ Play() }); ok { // want ui-audio
		s.Play()
	}
	ebiten.SetWindowMousePassthrough(true) // want rejected-api
	ebiten.SetCursorShape(1)               // want rejected-api
	ebiten.SetCursorMode(1)                // want rejected-api
	return nil
}

func (g *Game) sort() {
	mine := slices.Clone(g.snap.Queue)
	mine[0].Title = "x"
	g.snap.Queue[0].Title = "x"           // want snapshot-readonly
	slices.Reverse(g.snap.Queue)          // want snapshot-readonly
	_ = append(g.snap.Queue[:0], mine[0]) // want snapshot-readonly
	g.snap = playback.Snapshot{Queue: mine}
}
