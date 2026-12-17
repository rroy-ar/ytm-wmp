// Package discord shows the playing track as Discord Rich Presence, using the
// local socket of a running Discord desktop client.
package discord

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/rroy-ar/ytm-wmp/internal/playback"
)

const (
	// appID is the ytm-wmp application registered with Discord. It is public,
	// not a credential.
	appID = "1582953733267132488"

	// sendInterval keeps us within Discord's 5 updates per 20 seconds.
	sendInterval = 4 * time.Second
	// dialInterval is how often we look for a Discord client to connect to.
	dialInterval = 15 * time.Second
)

// Controller is the subset of playback.Controller used by Presence.
type Controller interface {
	Snapshot() playback.Snapshot
	Subscribe() (<-chan struct{}, func())
}

// Presence mirrors playback state to Discord until it is closed. Discord may
// start, quit or restart at any time meanwhile.
type Presence struct {
	ctrl   Controller
	dial   func(context.Context) (net.Conn, error)
	cancel context.CancelFunc
	done   chan struct{}

	enabled  atomic.Bool
	switched chan struct{} // signals a change of enabled

	// The run goroutine owns the fields below.
	conn     net.Conn     // nil while disconnected
	frames   <-chan frame // frames read from conn, closed when it breaks
	shown    *activity    // what Discord displays for us now
	nonce    uint64
	nextSend time.Time
	nextDial time.Time
}

// New mirrors ctrl's state in the background whenever it is enabled.
func New(ctrl Controller, enabled bool) *Presence {
	return start(ctrl, enabled, dialSocket)
}

func start(ctrl Controller, enabled bool, dial func(context.Context) (net.Conn, error)) *Presence {
	ctx, cancel := context.WithCancel(context.Background())
	p := &Presence{
		ctrl:     ctrl,
		dial:     dial,
		cancel:   cancel,
		done:     make(chan struct{}),
		switched: make(chan struct{}, 1),
	}
	p.enabled.Store(enabled)
	go p.run(ctx)
	return p
}

// SetEnabled shows or removes the presence. It never blocks.
func (p *Presence) SetEnabled(enabled bool) {
	p.enabled.Store(enabled)
	select {
	case p.switched <- struct{}{}:
	default:
	}
}

// Close disconnects, which makes Discord remove the presence.
func (p *Presence) Close() {
	p.cancel()
	<-p.done
}

func (p *Presence) run(ctx context.Context) {
	defer close(p.done)
	defer p.disconnect()
	changed, unsubscribe := p.ctrl.Subscribe()
	defer unsubscribe()

	retry := time.NewTimer(0)
	defer retry.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-p.switched:
		case <-retry.C:
		case f, ok := <-p.frames:
			if !ok {
				slog.Info("discord disconnected")
				p.disconnect()
			} else if err := p.handle(f); err != nil {
				slog.Info("discord connection lost", "err", err)
				p.disconnect()
			}
		}

		wait, err := p.sync(ctx)
		if errors.Is(err, errInvalidAppID) {
			slog.Warn("discord presence disabled", "err", err)
			return
		}
		if err != nil {
			slog.Debug("discord presence update failed", "err", err)
		}
		if wait > 0 {
			retry.Reset(wait)
		}
	}
}

// sync brings Discord in line with the current playback state. A positive wait
// means that it has to be called again after that time.
func (p *Presence) sync(ctx context.Context) (wait time.Duration, err error) {
	if !p.enabled.Load() {
		p.disconnect()
		p.nextDial = time.Time{} // connect at once when enabled again
		return 0, nil
	}
	now := time.Now()
	want, settled := activityFor(p.ctrl.Snapshot(), now)
	if !settled || sameActivity(want, p.shown) {
		return 0, nil
	}
	if p.conn == nil {
		if wait := p.nextDial.Sub(now); wait > 0 {
			return wait, nil
		}
		p.nextDial = now.Add(dialInterval)
		if err := p.connect(ctx); err != nil {
			return dialInterval, err
		}
	}
	if wait := p.nextSend.Sub(now); wait > 0 {
		return wait, nil
	}
	p.nextSend = now.Add(sendInterval)
	if err := p.send(want); err != nil {
		p.disconnect()
		return dialInterval, err
	}
	p.shown = want
	return 0, nil
}

func (p *Presence) connect(ctx context.Context) error {
	conn, err := p.dial(ctx)
	if err != nil {
		return err
	}
	// Let Close interrupt a handshake with an unresponsive client.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := handshake(conn, appID); err != nil {
		_ = conn.Close()
		return err
	}
	slog.Info("discord connected")

	frames := make(chan frame)
	go func() {
		defer close(frames)
		for {
			f, err := readFrame(conn)
			if err != nil {
				return
			}
			frames <- f
		}
	}()
	p.conn, p.frames = conn, frames
	return nil
}

func (p *Presence) disconnect() {
	if p.conn == nil {
		return
	}
	_ = p.conn.Close()
	for range p.frames { // until the reader has exited
	}
	p.conn, p.frames, p.shown = nil, nil, nil
}

func (p *Presence) handle(f frame) error {
	switch f.op {
	case opPing:
		return writeFrame(p.conn, opPong, f.payload)
	case opClose:
		return closeError(f.payload)
	case opFrame:
		var msg message
		if err := json.Unmarshal(f.payload, &msg); err != nil {
			return err
		}
		if msg.Evt == "ERROR" {
			slog.Warn("discord rejected the presence", "err", msg.Data.Message)
		}
	}
	return nil
}

// send replaces the presence; a nil activity removes it.
func (p *Presence) send(act *activity) error {
	p.nonce++
	return writeJSON(p.conn, opFrame, map[string]any{
		"cmd":   "SET_ACTIVITY",
		"nonce": strconv.FormatUint(p.nonce, 10),
		"args": map[string]any{
			"pid":      os.Getpid(),
			"activity": act,
		},
	})
}
