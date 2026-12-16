package audio

import (
	ebitenaudio "github.com/hajimehoshi/ebiten/v2/audio"
)

type Source interface {
	Read(p []byte) (int, error)
	Close() error
	Frames() int64
}

type pcmPlayer interface {
	PauseAndStopReading()
}

type badPlayer interface { // want rejected-api
	PauseAndStopReading()
	Close() error
}

type EbitenSink struct {
	player pcmPlayer
	bad    badPlayer
	src    Source
}

func (s *EbitenSink) Play()     {}
func (s *EbitenSink) SetEQ(int) {}

func (s *EbitenSink) Stop() {
	_ = s.src.Close()
	s.player.PauseAndStopReading()
}

func (s *EbitenSink) StopInWrongOrder() {
	s.player.PauseAndStopReading() // want audio-teardown
	_ = s.src.Close()
}

func (s *EbitenSink) StopDeferred() {
	defer s.src.Close()
	s.player.PauseAndStopReading() // want audio-teardown
}

func (s *EbitenSink) StopDeferredClosure() {
	defer func() { _ = s.src.Close() }()
	s.player.PauseAndStopReading() // want audio-teardown
}

func closePlayer(p *ebitenaudio.Player) {
	_ = p.Close() // want rejected-api
}

func ffmpegArgs() []string {
	return []string{"-fflags", "+nobuffer"} // want rejected-api
}
