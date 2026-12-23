package screen

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"

	tea "charm.land/bubbletea/v2"
)

type job func(ctx context.Context) tea.Msg

// jobs runs setup's long work off Update. Writes run one at a time, as setup keeps what they've
// changed unguarded.
type jobs struct {
	ctx context.Context
	// mu guards stopped, set once wait has begun.
	mu      sync.Mutex
	stopped bool
	running sync.WaitGroup
	// writing is a channel, not a mutex, so a write waiting its turn can stop once ctx is done.
	writing chan struct{}
}

func newJobs(ctx context.Context) *jobs {
	return &jobs{ctx: ctx, writing: make(chan struct{}, 1)}
}

// A job's panic is raised again in the command: Bubble Tea recovers that and restores the
// terminal, which it can't for a panic on a goroutine of ours.
func (js *jobs) read(j job) tea.Cmd {
	return func() tea.Msg {
		outcome := make(chan tea.Msg, 1)
		if !js.start(j, outcome) {
			return nil
		}
		select {
		case msg := <-outcome:
			return js.given(msg)
		case <-js.ctx.Done():
			return nil
		}
	}
}

func (js *jobs) given(msg tea.Msg) tea.Msg {
	switch p, panicked := msg.(jobPanic); {
	case js.ctx.Err() != nil:
		return nil
	case panicked:
		panic(p)
	}
	return msg
}

func (js *jobs) write(j job) tea.Cmd {
	return js.read(js.held(j))
}

func (js *jobs) held(j job) job {
	return func(ctx context.Context) tea.Msg {
		done, ok := js.turn(ctx)
		if !ok {
			return nil
		}
		defer done()
		return j(ctx)
	}
}

func (js *jobs) turn(ctx context.Context) (done func(), ok bool) {
	select {
	case js.writing <- struct{}{}:
	case <-ctx.Done():
		return nil, false
	}
	if ctx.Err() != nil {
		<-js.writing
		return nil, false
	}
	return func() { <-js.writing }, true
}

// ended must have room for one.
func (js *jobs) begin(j job, ended chan<- tea.Msg) tea.Cmd {
	return func() tea.Msg {
		js.start(j, ended)
		return nil
	}
}

func (js *jobs) writes() bool {
	return len(js.writing) > 0
}

// outcome must have room for one. A panic is logged here, as Bubble Tea writes its own where the
// screen hides it.
func (js *jobs) start(j job, outcome chan<- tea.Msg) bool {
	js.mu.Lock()
	defer js.mu.Unlock()
	if js.stopped {
		return false
	}
	js.running.Go(func() {
		defer func() {
			if r := recover(); r != nil {
				p := jobPanic{value: r, stack: debug.Stack()}
				logger.Error("a job of setup's panicked", "panic", fmt.Sprint(p.value), "stack", string(p.stack))
				outcome <- p
			}
		}()
		outcome <- j(js.ctx)
	})
	return true
}

// Cancel the jobs' context before calling wait.
func (js *jobs) wait() {
	js.mu.Lock()
	js.stopped = true
	js.mu.Unlock()
	js.running.Wait()
}

type jobPanic struct {
	value any
	stack []byte
}

func (p jobPanic) String() string {
	return fmt.Sprintf("%v\n\n%s", p.value, p.stack)
}
