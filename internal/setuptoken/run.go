package setuptoken

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/tokens"
)

const (
	lookEvery = 50 * time.Millisecond
	drainFor  = 2 * time.Second
	readSize  = 32 << 10
	// Bounds the reads once the drain is over, so what draws as fast as Make reads
	// can't hold it.
	readsAtDrain = 4
	// One for each step, so StepMade must stay the last: a send then never waits on
	// Report.
	reportsHeld = int(StepMade)
)

type run struct {
	signing Signing
	shim    shim
	screen  *screen
	master  *os.File
	stop    context.CancelFunc
	group   int
	// Each is nil once it's done.
	output   <-chan []byte
	exited   <-chan error
	done     chan struct{}
	reports  chan Event
	reported Step
	wg       sync.WaitGroup

	ended <-chan struct{}
	// Each timer is nil until it's started, and once it's no longer waited on.
	looking, handOver, graceOver, drained <-chan time.Time
	waits                                 waits

	made, shown bool
	showBy      time.Time
	// madeScreen is the fullest drawing that said the token's made.
	madeScreen string
	madeDrawn  int
	// exit is nil while setup-token runs, and where it exited 0. stopped is Make
	// having killed it, its grace over, before ctx ended.
	exit    error
	stopped bool

	over  bool
	token tokens.Token
	err   error
}

func begin(ctx context.Context, path string, env environ, s Signing) (*run, error) {
	sh, err := newShim()
	if err != nil {
		return nil, fmt.Errorf("make setup-token's browser: %w", err)
	}
	r := &run{signing: s, shim: sh, screen: newScreen(columns, rows), done: make(chan struct{}), reports: make(chan Event, reportsHeld)}
	r.wg.Go(r.tell)
	if err := r.start(ctx, path, env); err != nil {
		r.close()
		return nil, err
	}
	return r, nil
}

// The end of ctx doesn't kill setup-token by itself: Make stops it, in cancel.
func (r *run) start(ctx context.Context, path string, env environ) error {
	if ctx.Err() != nil {
		return cancelled(ctx)
	}
	master, tty, err := openTerminal(columns, rows)
	if err != nil {
		return fmt.Errorf("open a pseudo-terminal for setup-token: %w", err)
	}
	r.master = master
	runs, stop := context.WithCancel(context.WithoutCancel(ctx))
	r.stop = stop
	cmd, err := start(runs, path, []string{claude.Command, claude.SetupTokenCommand}, env.forSetupToken(path, r.shim.browser()), tty)
	// From here setup-token alone holds its terminal open, so what it draws ends once
	// it, and all it started there, are gone.
	_ = tty.Close()
	if err != nil {
		return fmt.Errorf("start claude %s at %s: %w", claude.SetupTokenCommand, path, err)
	}
	r.group = cmd.Process.Pid
	output := make(chan []byte)
	// It holds one, so the wait never waits on Make.
	exited := make(chan error, 1)
	r.output, r.exited = output, exited
	r.wg.Go(func() { r.read(output) })
	r.wg.Go(func() { exited <- exitOf(cmd) })
	return nil
}

// exitOf also kills the group, so nothing left in it holds the terminal open.
func exitOf(cmd *exec.Cmd) error {
	err := waitOn(cmd)
	_ = killGroup(cmd.Process.Pid)
	return err
}

// Wait can report the context's end, or a failed Cancel, for a program that exited
// 0 by itself.
func waitOn(cmd *exec.Cmd) error {
	err := cmd.Wait()
	if state := cmd.ProcessState; state != nil && state.Success() {
		return nil
	}
	return err
}

func (r *run) read(output chan<- []byte) {
	defer close(output)
	buf := make([]byte, readSize)
	for {
		n, err := r.master.Read(buf)
		if n > 0 {
			select {
			case output <- bytes.Clone(buf[:n]):
			case <-r.done:
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (r *run) tell() {
	for e := range r.reports {
		if r.signing.Report != nil {
			r.signing.Report(e)
		}
	}
}

func (r *run) close() {
	if r.stop != nil {
		r.stop()
	}
	if r.group != 0 {
		// What ignores the hang-up could hold the terminal open, so kill the group before
		// waiting. Its leader may be gone, but the id is only reused once the group is
		// empty and every other pid has been handed out, which can't happen in the drain.
		_ = killGroup(r.group)
	}
	close(r.done)
	close(r.reports)
	if r.master != nil {
		// Before the wait: a killed setup-token's exit waits till what it drew is read, or
		// closed unread.
		_ = r.master.Close()
	}
	r.wg.Wait()
	r.shim.remove()
}

func (r *run) wait(ctx context.Context, w waits) (tokens.Token, error) {
	look := time.NewTicker(lookEvery)
	defer look.Stop()
	r.ended, r.looking, r.handOver, r.waits = ctx.Done(), look.C, time.After(w.handOver), w
	for !r.over {
		r.next(ctx)
	}
	if !r.made && r.stoppedByCancel(ctx) {
		return tokens.Token{}, cancelled(ctx)
	}
	return r.token, r.err
}

func (r *run) next(ctx context.Context) {
	select {
	case <-r.ended:
		r.cancel()
	case drawn, ok := <-r.output:
		r.draw(ctx, drawn, ok)
	case err := <-r.exited:
		r.exitedWith(ctx, err)
	case <-r.looking:
		r.lookForAddress(ctx)
	case <-r.handOver:
		r.judge(ctx, notHandedOver(r.screen.drawing().text()))
	case <-r.graceOver:
		r.stopped = ctx.Err() == nil
		r.halt()
	case <-r.drained:
		r.drawWaiting(ctx)
		if !r.over {
			r.conclude(ctx)
		}
	}
}

// The select that the drain won could have taken output instead, and it can hold
// the rest of a token.
func (r *run) drawWaiting(ctx context.Context) {
	for range readsAtDrain {
		if r.output == nil || r.over {
			return
		}
		select {
		case drawn, ok := <-r.output:
			r.draw(ctx, drawn, ok)
		default:
			return
		}
	}
}

// Before the token's made, the exit tells whether the cancel stopped setup-token
// or it failed first. After, it lasts a year on the account and dropping it would
// lose it, so Make reads on till it's shown whole or the grace is over.
func (r *run) cancel() {
	r.ended = nil
	if !r.made || r.shown {
		r.halt()
	}
}

func (r *run) halt() {
	r.stop()
	r.looking, r.handOver, r.graceOver = nil, nil, nil
	if r.drained == nil {
		r.drained = time.After(r.waits.drain)
	}
}

func cancelled(ctx context.Context) error {
	return fmt.Errorf("make a setup token: %w", context.Cause(ctx))
}

// The screen is followed before each control sequence, as a frame and what erases
// it can come in one read.
func (r *run) draw(ctx context.Context, drawn []byte, ok bool) {
	if !ok {
		r.output = nil
		if r.exited == nil {
			r.conclude(ctx)
		}
		return
	}
	wasShown := r.shown
	for len(drawn) > 0 && !r.shown && !r.over {
		piece := len(drawn)
		if at := bytes.IndexByte(drawn[1:], ansi.ESC); at >= 0 {
			piece = at + 1
		}
		r.screen.write(drawn[:piece])
		drawn = drawn[piece:]
		r.follow(ctx)
	}
	r.screen.write(drawn)
	r.pace(ctx, wasShown)
}

// pace restarts the grace as setup-token draws, never past the show-by, and not
// once the token's shown, so one that never stops drawing is still stopped. After
// ctx ends, it's stopped as soon as it has shown the token.
func (r *run) pace(ctx context.Context, wasShown bool) {
	switch {
	case !r.made || r.over || r.drained != nil || wasShown:
	case ctx.Err() == nil:
		r.graceOver = time.After(r.grace())
	case r.shown:
		r.halt()
	}
}

func (r *run) grace() time.Duration {
	if r.shown {
		return r.waits.grace
	}
	return min(r.waits.grace, time.Until(r.showBy))
}

func (r *run) follow(ctx context.Context) {
	d := r.screen.drawing()
	if !r.made && d.made() {
		r.made, r.showBy = true, time.Now().Add(r.waits.show)
		r.looking, r.handOver = nil, nil
		if r.drained == nil {
			r.graceOver = time.After(r.grace())
		}
		r.report(Event{Step: StepMade})
	}
	if !r.made {
		if d.failed() {
			r.judge(ctx, failedAt(d.text()))
		}
		return
	}
	if drawn := d.drawnSinceMade(); drawn >= r.madeDrawn {
		r.madeScreen, r.madeDrawn = d.text(), drawn
	}
	r.token, r.shown = d.token(false)
}

func (r *run) exitedWith(ctx context.Context, err error) {
	r.exited, r.exit = nil, err
	r.looking, r.handOver, r.graceOver = nil, nil, nil
	if r.output == nil {
		r.conclude(ctx)
		return
	}
	if r.drained == nil {
		r.drained = time.After(r.waits.drain)
	}
}

func (r *run) lookForAddress(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	raw, ok := r.shim.address()
	if !ok {
		return
	}
	r.looking, r.handOver = nil, nil
	address, ok := ParseAddress(raw)
	if !ok {
		r.judge(ctx, notAnAddress(r.screen.drawing().text()))
		return
	}
	opening, err := r.signing.Opener.Open(ctx, address)
	if ctx.Err() != nil {
		return
	}
	r.report(Event{Step: StepAddress, Address: address, Opening: opening, Unopened: err})
	r.report(Event{Step: StepWaiting})
}

func (r *run) conclude(ctx context.Context) {
	if r.made && !r.shown && r.drewAll() {
		r.token, r.shown = r.screen.drawing().token(true)
	}
	d := r.screen.drawing()
	switch {
	case r.shown:
		r.over = true
	case r.made:
		r.fail(unreadable(r.madeScreen, r.stoppedBy(ctx)))
	case d.failed():
		r.judge(ctx, failedAt(d.text()))
	case r.exited != nil:
		// Still running the waits' drain after ctx ended, which stops it.
		r.fail(cancelled(ctx))
	default:
		r.fail(exitedWithout(d.text(), r.exit))
	}
}

// Not where the drain ends first, as the last of the drawing could be on its way.
func (r *run) drewAll() bool {
	return r.output == nil && r.exited == nil && r.exit == nil
}

// The cancel wins over a failure that comes with it, as the end of ctx stops
// setup-token either way.
func (r *run) judge(ctx context.Context, err error) {
	if ctx.Err() != nil {
		err = cancelled(ctx)
	}
	r.fail(err)
}

func (r *run) stoppedBy(ctx context.Context) error {
	switch {
	case r.stoppedByCancel(ctx), ctx.Err() != nil && r.exited != nil:
		return context.Cause(ctx)
	case r.stopped && killed(r.exit):
		return nil
	}
	return r.exit
}

func (r *run) stoppedByCancel(ctx context.Context) bool {
	return ctx.Err() != nil && !r.stopped && killed(r.exit)
}

func killed(exit error) bool {
	status, ok := errors.AsType[*exec.ExitError](exit)
	return ok && !status.Exited()
}

func (r *run) fail(err error) {
	r.over, r.err = true, err
}

// A step already reported, or earlier than one that was, is dropped, so the send
// never blocks.
func (r *run) report(e Event) {
	if e.Step <= r.reported {
		return
	}
	r.reported = e.Step
	r.reports <- e
}
