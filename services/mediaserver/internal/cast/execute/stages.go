package execute

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/ffmpeg"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// cutWait bounds the wait for the next usable keyframe.
const cutWait = 30 * time.Second

// stage is one encoder reading the read's buffer from a place in it.
type stage struct {
	proc *ffmpeg.Process
	in   *splice.Cursor
	// src is the read whose buffer it reads, and opts how it makes what it passes.
	src  *pull
	opts encoding.EncodeOptions
	// made is the encoder's raw output; out buffers it.
	made *production.Output
	out  *bufio.Reader
	// passed is the bytes of its output the delivery took.
	passed int64
	// carry is what a failed hardware encoder is carried on from.
	carry *carryState
}

func newStage(proc *ffmpeg.Process, in *splice.Cursor, src *pull, opts encoding.EncodeOptions) *stage {
	made := &production.Output{Reader: proc.Stdout}
	return &stage{proc: proc, in: in, src: src, opts: opts, made: made, out: bufio.NewReaderSize(made, 64<<10), carry: newCarried(opts)}
}

func (f *stage) kill() {
	f.proc.Kill()
	_ = f.in.Close()
	_ = f.proc.Stdout.Close()
}

// close kills an encoder no chain will reap, and reaps it.
func (f *stage) close() {
	f.kill()
	_ = f.proc.Wait()
}

// stageSpec is how a delivery makes its stages: what each is to do over a read for a ceiling on the rate, and how it is started on an input.
type stageSpec struct {
	plan    func(src *pull, ceiling media.Bitrate) (encoding.EncodeOptions, error)
	probe   func(src *pull) media.ProbeInfo
	encoder production.Encoder
	pool    Encoders
	// ladder moves the read between the source's rungs, nil where it has one.
	ladder *ladder
	warm   *production.Warmup
	// soft plans what plan would in software, for a hardware encoder that fails; nil where nothing carries one on.
	soft func(src *pull, ceiling media.Bitrate) (encoding.EncodeOptions, error)
}

// stages is a chain of encoders over one buffer, each cut in where the last stopped, served as one stream no more than lead ahead of the device.
type stages struct {
	ctx  context.Context
	read *programRead
	out  splice.Joiner
	// after is the bytes the stream was served before the chain carried it on, zero for one it makes from its start.
	after int64
	// from is how far past where the cast began the first encoder starts, which the chain's weight is counted from.
	from time.Duration
	// handed is the bytes of the stream as served that the device took.
	handed func() int64
	done   chan struct{}
	scope  *teardown.Scope
	err    error

	mu        sync.Mutex
	cur, next *stage
	retired   []*stage
	// base is the bytes the retired stages made.
	base int64

	lead     production.Lead
	passed   atomic.Int64
	withheld atomic.Bool

	// spec and ceiling, the rate asked now, are what software that carries the chain on is made by.
	spec    stageSpec
	ceiling func() media.Bitrate
}

// startStages starts the chain at first, carrying the stream on after a byte of it, and writes what it makes through write; run releases it.
func startStages(
	parent context.Context,
	run *teardown.Scope,
	read *programRead,
	first *stage,
	from time.Duration,
	after int64,
	handed func() int64,
	spec stageSpec,
	ceiling func() media.Bitrate,
	write func(context.Context, io.Reader) error,
) *stages {
	ctx, cancel := context.WithCancel(parent)
	f := &stages{ctx: ctx, read: read, from: from, after: after, handed: handed, spec: spec, ceiling: ceiling, cur: first, done: make(chan struct{})}
	f.out = first.opts.Format.Cuts.Joiner(first.out)
	f.scope = run.Child()
	stop := func() {
		cancel()
		f.killAll()
	}
	stopped := context.AfterFunc(ctx, f.killAll)
	go f.watchHang(ctx)
	go func() {
		defer close(f.done)
		defer cancel()
		defer stopped()
		packaging := write(ctx, f)
		if packaging != nil {
			f.killAll()
		}
		f.release()
		f.err = errors.Join(teardown.Failures(ctx, packaging), f.results())
	}()
	f.scope.Worker(stop, func() error {
		<-f.done
		return f.err
	})
	return f
}

func (f *stages) all() []*stage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(append(slices.Clone(f.retired), f.cur, f.next), func(st *stage) bool { return st == nil })
}

func (f *stages) killAll() {
	for _, each := range f.all() {
		each.kill()
	}
}

func (f *stages) release() {
	for _, each := range f.all() {
		_ = each.in.Close()
		_ = each.proc.Stdout.Close()
	}
}

func (f *stages) results() error {
	var err error
	for _, each := range f.all() {
		err = errors.Join(err, each.result(f.ctx))
	}
	return err
}

// gate holds the delivery back while it is further ahead of the device than lead.
func (f *stages) gate() error {
	defer f.withheld.Store(false)
	for {
		handed := max(0, f.handed()-f.after)
		if f.passed.Load()-handed <= f.lead.Allowance(f.made(), f.from, handed) {
			return nil
		}
		f.withheld.Store(true)
		select {
		case <-time.After(20 * time.Millisecond):
		case <-f.ctx.Done():
			return context.Cause(f.ctx)
		}
	}
}

// Withheld says the delivery is waiting for the device, so a device that took all it had been given did not outrun it.
func (f *stages) Withheld() bool { return f.withheld.Load() }

// Read is the stream the delivery writes: each encoder's output in turn, held back while the device is the lead behind.
func (f *stages) Read(p []byte) (int, error) {
	if err := f.gate(); err != nil {
		return 0, err
	}
	for {
		f.mu.Lock()
		cur := f.cur
		f.mu.Unlock()
		n, err := f.out.Read(p)
		if n > 0 {
			cur.passed += int64(n)
			cur.carry.saw(p[:n])
			f.passed.Add(int64(n))
			return n, nil
		}
		if errors.Is(err, io.EOF) && f.advance() {
			continue
		}
		if onward, failure := f.carryOn(cur); onward {
			continue
		} else if failure != nil {
			return 0, failure
		}
		return 0, err
	}
}

// advance takes up the encoder that was cut in for the one that ended, if there is one.
func (f *stages) advance() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.next == nil {
		return false
	}
	f.retired = append(f.retired, f.cur)
	f.base += f.cur.passed
	_ = f.cur.in.Close()
	if f.cur.src != f.next.src {
		f.cur.src.retire()
	}
	f.out.Next(f.next.out)
	f.next.carry.sound, f.next.carry.sounded = f.cur.carry.sound, f.cur.carry.sounded
	f.cur, f.next = f.next, nil
	return true
}

// cutIn has next take over from cur at byte at, refusing where cur moved on or cannot stop there; a cut still waiting for the device is replaced.
func (f *stages) cutIn(cur *stage, at int64, next *stage) bool {
	f.mu.Lock()
	if f.cur != cur || !cur.in.Stop(at) {
		f.mu.Unlock()
		return false
	}
	replaced := f.next
	f.next = next
	f.mu.Unlock()
	if replaced != nil {
		replaced.close()
		if replaced.src != cur.src && replaced.src != next.src {
			replaced.src.retire()
		}
	}
	return true
}

// keep has cur make the stream on, withdrawing a cut still waiting for the device; false where cur moved on or stopped at that cut already.
func (f *stages) keep(cur *stage) bool {
	f.mu.Lock()
	if f.cur != cur || f.next != nil && !cur.in.Unstop() {
		f.mu.Unlock()
		return false
	}
	withdrawn := f.next
	f.next = nil
	f.mu.Unlock()
	if withdrawn != nil {
		withdrawn.close()
	}
	return true
}

func (f *stages) current() *stage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cur
}

// cutStage starts an encoder on src's buffer from cut, less what skip drops, and waits for its first byte; life ends it, ctx the wait.
func cutStage(
	ctx, life context.Context,
	src *pull,
	spec stageSpec,
	opts encoding.EncodeOptions,
	cut splice.Cut,
	skip splice.Trimmer,
) (*stage, error) {
	in, err := splice.Open(life, src.spool, cut.Offset, cut.Tables, skip)
	if err != nil {
		return nil, fmt.Errorf("reading the buffer from the cut: %w", err)
	}
	proc, err := spec.encoder.Start(life, opts, in, nil)
	if err != nil {
		_ = in.Close()
		return nil, err
	}
	next := newStage(proc, in, src, opts)
	next.carry.begin(cut.PTS)
	began := time.Now()
	made := make(chan error, 1)
	go func() {
		_, err := next.out.Peek(1)
		made <- err
	}()
	select {
	case err := <-made:
		if err != nil {
			next.kill()
			failed := production.Result(life, proc, production.HardwareEncoder(opts.Video), true)
			// A failed cut never joins the chain. Retire its crashed encoder
			// here, before the watch logs the refusal and keeps playing.
			if own, ok := errors.AsType[*production.Failure](failed); ok {
				d := diagnosis{Cancelled: ctx.Err() != nil}
				d.checkFailures(own)
				d.retire(life, spec.pool)
				failed = own.WithLines()
			}
			return nil, fmt.Errorf("the encoder made nothing at the cut: %w", errors.Join(err, failed))
		}
		spec.warm.Observe(time.Since(began))
		return next, nil
	case <-time.After(health.Warmup):
		next.close()
		return nil, fmt.Errorf("the encoder made nothing at the cut within %s", health.Warmup)
	case <-ctx.Done():
		next.close()
		return nil, context.Cause(ctx)
	}
}

// Progress is the bytes of the stream as served, and how far past where the cast began the media they hold goes.
func (f *stages) Progress() media.Progress {
	made := f.made()
	made.Bytes += f.after
	return made
}

// made is Progress of what the chain alone made.
func (f *stages) made() media.Progress {
	f.mu.Lock()
	cur, base := f.cur, f.base
	f.mu.Unlock()
	made := cur.proc.Progress()
	// ffmpeg's out_time does not follow the media under -copyts, so the media is where the encoder has read the buffer to.
	pts, _ := cur.src.index.At(cur.in.Offset())
	return media.Progress{Position: f.read.at(pts), Bytes: base + made.Bytes, Speed: made.Speed}
}

func (f *stages) Done() <-chan struct{} { return f.done }

// Fed is castor waiting on the encoder with input left for it.
func (f *stages) Fed() bool {
	select {
	case <-f.done:
		return false
	default:
		cur := f.current()
		return cur.made.Waiting() && cur.in.Behind()
	}
}

func (f *stages) Err() error {
	select {
	case <-f.done:
		return f.err
	default:
		return nil
	}
}

func (f *stages) Evidence() []string {
	f.mu.Lock()
	cur := f.cur
	f.mu.Unlock()
	return cur.proc.Evidence().Lines
}

func (f *stages) HardwareEncoder() string { return production.HardwareEncoder(f.current().opts.Video) }
