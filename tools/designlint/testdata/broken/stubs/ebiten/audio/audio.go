// Package audio is a stub.
package audio

import "time"

type Player struct{}

func (*Player) Close() error                    { return nil }
func (*Player) SetPosition(time.Duration) error { return nil }
func (*Player) PauseAndStopReading()            {}
