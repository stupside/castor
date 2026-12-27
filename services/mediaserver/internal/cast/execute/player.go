package execute

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// player has the device play what was prepared and watches it until it ends. Only its loop starts, replaces and reads watches.
type player struct {
	device     playback.Device
	maxBitrate media.Bitrate
	climb      time.Duration
	shown      presentation

	ctx     context.Context
	stop    context.CancelFunc
	running sync.WaitGroup

	// encoding and reading watch what makes the delivery, and settling what the device took of it; a seek starts them anew.
	encoding, reading, settling *watch
	// starting is the device being asked to play, and ending what it says of its end once it does.
	starting, ending *watch
	health           *watch
	// draining is a device that took the whole stream and plays out what it holds, nil otherwise.
	draining *watch

	// followed is the device's seeks, as far as the watches were started anew for them.
	followed followedSeeks

	observer *health.Observer
}

// watch is one thing awaited while the device plays; a nil one never ends.
type watch struct {
	callOff context.CancelFunc
	done    chan struct{}
	err     error
}

func (w *watch) ended() <-chan struct{} {
	if w == nil {
		return nil
	}
	return w.done
}

func newPlayer(parent context.Context, c Cast, a recovery.Attempt, shown presentation) *player {
	ctx, stop := context.WithCancel(parent)
	p := &player{device: c.Device, maxBitrate: c.MaxBitrate, climb: a.Climb, shown: shown, ctx: ctx, stop: stop}
	if d := shown.local(); d != nil && d.seeks != nil {
		p.followed = followSeeks(d.seeks.last)
	}
	return p
}

func (p *player) watch(work func(ctx context.Context) error) *watch {
	ctx, callOff := context.WithCancel(p.ctx)
	w := &watch{callOff: callOff, done: make(chan struct{})}
	p.running.Go(func() {
		defer close(w.done)
		w.err = work(ctx)
	})
	return w
}

// play returns once the playback ended and nothing it started still runs.
func (p *player) play() (ran, error) {
	p.watchProduction()
	p.starting = p.watch(p.start)
	last := p.untilEnded()

	var starvation error
	if last != nil && last == p.ending && last.err == nil {
		// Read before cleanup changes the producer's completion.
		starvation = p.starvation()
	}
	p.stop()
	p.running.Wait()
	if p.observer != nil {
		p.shown.reached.seen = p.observer.Latest()
	}
	return p.shown.reached, p.outcome(last, starvation)
}

// untilEnded is the watch the playback ended on, nil where it was stopped from outside.
func (p *player) untilEnded() *watch {
	for {
		var ended *watch
		select {
		case <-p.ctx.Done():
		case <-p.sought():
		case <-p.encoding.ended():
			ended = p.encoding
		case <-p.reading.ended():
			ended = p.reading
		case <-p.starting.ended():
			ended = p.starting
		case <-p.settled():
			ended = p.settling
		case <-p.health.ended():
			ended = p.health
		case <-p.draining.ended():
			ended = p.draining
		case <-p.ending.ended():
			ended = p.ending
		}
		// A stop takes precedence over whatever ended with it.
		if p.ctx.Err() != nil {
			return nil
		}

		switch {
		case ended == nil:
			p.followSeek()
		case ended.err != nil, ended == p.ending, ended == p.draining:
			return ended
		case ended == p.starting:
			p.starting = nil
			p.observe()
		case ended == p.settling:
			p.playOut()
		// What makes the delivery may be done long before the device is.
		case ended == p.encoding:
			p.encoding = nil
		case ended == p.reading:
			p.reading = nil
		case ended == p.health:
			p.health = nil
		}
	}
}

// outcome is what the playback ended on, with whatever else failed as it stopped.
func (p *player) outcome(last *watch, starvation error) error {
	var err error
	if last == nil {
		err = p.ctx.Err()
	}
	for _, w := range []*watch{p.encoding, p.reading, p.starting, p.ending, p.settling, p.health, p.draining} {
		switch {
		case w == nil:
		case w == last:
			err = errors.Join(err, w.err)
		default:
			err = errors.Join(err, teardown.Failures(p.ctx, w.err))
		}
	}
	d := p.shown.local()
	if err != nil || d == nil {
		return err
	}
	if d.seeks != nil {
		// A device refused its seek stops, which says nothing of the program having ended.
		if err := d.seeks.refusal(); err != nil {
			return fmt.Errorf("serving the position the device asked for: %w", err)
		}
	}
	// Only the delivery as made last counts, however the device's end raced it.
	if p.settling != nil && p.settling.err == nil {
		return d.sink.Settled(d.output.Progress())
	}
	return starvation
}

// start asks the device to play, unless what makes the stream failed since it was checked.
func (p *player) start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d := p.shown.local(); d != nil {
		if err := d.output.Err(); err != nil {
			return err
		}
	}
	if buf := p.shown.feed.buffered; buf != nil {
		if err := buf.reader.Err(); err != nil {
			return err
		}
	}
	return p.shown.hand(ctx, p.device)
}

// observe watches the device, which plays from here on.
func (p *player) observe() {
	p.shown.reached.reached = health.Playing
	p.ending = p.watch(p.device.AwaitEnd)
	if d := p.shown.local(); d != nil {
		p.settle(d)
		p.watchHealth(d)
	}
}

// watchProduction watches what makes the delivery fail, since a clean end leaves the device playing.
func (p *player) watchProduction() {
	d := p.shown.local()
	if d == nil {
		return
	}
	p.encoding = p.watch(func(ctx context.Context) error { return failed(ctx, d.output) })
	if buf := p.shown.feed.buffered; buf != nil && d.output != buf.reader {
		p.reading = p.watch(func(ctx context.Context) error { return failed(ctx, buf.reader) })
	}
}

// settle waits for the device to take the whole of what is made, once it is made.
func (p *player) settle(d *delivery) {
	p.settling = p.watch(func(ctx context.Context) error {
		watching, stop := context.WithCancel(ctx)
		produced := make(chan struct{})
		var producing sync.WaitGroup
		producing.Go(func() {
			if lastDone(watching, d.output) != nil {
				close(produced)
			}
		})
		err := d.sink.Wait(ctx, produced)
		// A sink can return before the producer finishes.
		stop()
		producing.Wait()
		return err
	})
}

// settled is the device having taken the whole stream, heard once.
func (p *player) settled() <-chan struct{} {
	if p.draining != nil {
		return nil
	}
	return p.settling.ended()
}

// watchHealth judges the playing cast until nothing is left to judge.
func (p *player) watchHealth(d *delivery) {
	aud := d.sink.Audience()
	if aud == nil {
		return
	}
	observer := health.Observe(playingMonitor(p.shown.feed, *d, aud, p.maxBitrate, p.climb, p.device))
	p.observer = observer
	p.health = p.watch(func(ctx context.Context) error {
		return wedgedOn(observeHealth(ctx, observer, p.device, d.rate), *d)
	})
}

// playOut lets the device play what it holds; its health is over, since it asks for nothing more.
func (p *player) playOut() {
	if p.health != nil {
		p.health.callOff()
		p.health = nil
	}
	d := p.shown.local()
	p.draining = p.watch(func(ctx context.Context) error { return drain(ctx, p.device, d.output) })
}

// sought hears the device ask for the stream from elsewhere, once it plays.
func (p *player) sought() <-chan struct{} {
	if p.ending == nil {
		return nil
	}
	return p.followed.changed
}

// followSeek watches the delivery made anew from where the device asked, which no longer plays out what it held.
func (p *player) followSeek() {
	d := p.shown.local()
	if !p.followed.moved() {
		// The seek was refused, so the delivery is the one being watched.
		return
	}
	for _, w := range []*watch{p.encoding, p.reading, p.settling, p.draining} {
		if w != nil {
			w.callOff()
		}
	}
	p.encoding, p.reading = nil, nil
	p.watchProduction()
	p.settle(d)
	if p.draining != nil {
		p.draining = nil
		p.watchHealth(d)
	}
}

// starvation is a device that ended having taken everything an unfinished read had made, nil otherwise.
func (p *player) starvation() error {
	d := p.shown.local()
	if d == nil {
		return nil
	}
	if made, sent, ok := starved(p.shown.feed, *d); ok {
		return health.DeviceStarved("the playing cast", made, sent)
	}
	return nil
}

// failed is how what makes p failed, nil where it ended well or ctx ended first.
func failed(ctx context.Context, p producer) error {
	if lastDone(ctx, p) == nil {
		return nil
	}
	return p.Err()
}

// lastDone is p's Done once what makes p ended, followed through changes of rate or rung; nil once ctx ends first.
func lastDone(ctx context.Context, p producer) <-chan struct{} {
	for done := p.Done(); ; done = p.Done() {
		select {
		case <-done:
			if p.Done() == done {
				return done
			}
		case <-ctx.Done():
			return nil
		}
	}
}
