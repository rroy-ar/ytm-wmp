package playback

import (
	"context"
	"sync"

	"github.com/rroy-ar/ytm-wmp/internal/model"
)

type Sink interface {
	Play()
	Stop()
}

type Snapshot struct{ Queue []model.Track }

type queue struct{ items []model.Track }

func (q *queue) add(t model.Track) {
	q.items = append(q.items, t) // want actor-state
}

type taskSlot struct{ done chan struct{} }

func (s *taskSlot) start(ctx context.Context, fn func(context.Context)) {
	s.done = make(chan struct{})
	go fn(ctx)
}

type actor struct {
	q       *queue
	gen     uint64
	err     string
	slot    taskSlot
	workers sync.WaitGroup
	msgs    chan string
}

// startTrack runs on the actor goroutine and may write its state.
func (a *actor) startTrack(ctx context.Context) {
	a.gen++
	gen := a.gen
	a.slot.start(ctx, func(context.Context) {
		attempt := 0
		attempt++
		a.msgs <- "done"
		a.gen = gen // want actor-state
		a.fail()
	})
	a.workers.Go(func() { a.q.add(model.Track{}) })
	go func() {
		a.q.items[0].Title = "x" // want actor-state
	}()
}

func (a *actor) fail() {
	a.err = "failed" // want actor-state
}
