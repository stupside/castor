package follow

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/source/timeline"
)

const (
	// parallel is how many segments are read from the origin at once, since an origin throttles each connection.
	parallel = 4

	// ahead is how much media past the reader's last request is read before it is asked for.
	ahead = 30 * time.Second

	// farthest and heldLimit bound reading ahead where an origin declares no duration, or segments far larger than their duration.
	farthest  = 64
	heldLimit = segmentLimit

	// attempts is how many requests one segment may have in flight, the first and its hedges.
	attempts = 3

	// hedgeFloor and hedgeDefault bound when a slow read is asked for again; recent reads set it in between.
	hedgeFloor   = 3 * time.Second
	hedgeDefault = 8 * time.Second

	// remembered is how many recent reads the hedge deadline is taken from.
	remembered = 8

	// retryAfter is the pause before a failed read is asked again, growing with each failure.
	retryAfter = 250 * time.Millisecond
)

// ring is the last few read durations.
type ring struct {
	buf   [remembered]time.Duration
	count int
}

func (r *ring) add(d time.Duration) {
	r.buf[r.count%remembered] = d
	r.count++
}

// median is the middle of what the ring holds, false when it holds nothing.
func (r *ring) median() (time.Duration, bool) {
	held := slices.Clone(r.buf[:min(r.count, remembered)])
	if len(held) == 0 {
		return 0, false
	}
	slices.Sort(held)
	return held[len(held)/2], true
}

// slot is one segment read ahead of the reader: its bytes once done closes.
type slot struct {
	done chan struct{}
	body []byte
	err  error
}

// failed is a read worth asking for again.
func (s *slot) failed() bool { return s.err != nil && !errors.Is(s.err, errTooLarge) }

// prefetcher reads segments ahead of the reader, several at once, each asked for again when it runs slow.
type prefetcher struct {
	// input names the feed in logs.
	input string
	// life bounds every read, which outlives the request that asked for it.
	life context.Context
	// listed is the segment published under a sequence, and read fetches one whole.
	listed func(sequence int64) (timeline.Segment, bool)
	read   func(ctx context.Context, s timeline.Segment) ([]byte, error)
	work   sync.WaitGroup

	// mu is never taken under the feed's: listed takes that one.
	mu sync.Mutex
	// reached is the furthest segment the reader asked for.
	reached  int64
	slots    map[int64]*slot
	inFlight int
	// took is how long the last few reads took, which sets when a slow one is asked for again.
	took ring
}

// extend reads on into what the origin listed since, once a reader has asked for a segment.
func (p *prefetcher) extend() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reached >= 0 {
		p.pump()
	}
}

// fetched is a segment's bytes, decrypted, read ahead when the reader asked for one before it; it reads ahead past it.
func (p *prefetcher) fetched(ctx context.Context, sequence int64, s timeline.Segment) ([]byte, error) {
	p.mu.Lock()
	p.reached = max(p.reached, sequence)
	sl, ok := p.slots[sequence]
	if !ok || sl.failed() {
		// The reader is waiting on it, so it does not wait for a free slot; a read ahead that failed is asked for afresh.
		sl = p.launch(sequence, s)
	}
	p.pump()
	p.mu.Unlock()

	select {
	case <-sl.done:
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for held := range p.slots {
		// One behind is kept for a reader that retries the segment it just failed to finish.
		if held < sequence-1 {
			delete(p.slots, held)
		}
	}
	if sl.failed() && p.slots[sequence] == sl {
		delete(p.slots, sequence)
	}
	return sl.body, sl.err
}

// pump starts reads past the reader, playhead order first, until the window is covered, enough is held or every slot is busy; p.mu is held.
func (p *prefetcher) pump() {
	if p.life.Err() != nil {
		return
	}
	held := 0
	for _, sl := range p.slots {
		held += len(sl.body)
	}
	if held >= heldLimit {
		return
	}
	var covered time.Duration
	for next := p.reached + 1; covered < ahead && next <= p.reached+farthest && p.inFlight < parallel; next++ {
		s, listed := p.listed(next)
		if !listed {
			return
		}
		covered += s.Duration
		if _, held := p.slots[next]; !held {
			p.launch(next, s)
		}
	}
}

// launch starts reading one segment under the prefetcher's lifetime; p.mu is held.
func (p *prefetcher) launch(sequence int64, s timeline.Segment) *slot {
	sl := &slot{done: make(chan struct{})}
	p.slots[sequence] = sl
	p.inFlight++
	p.work.Go(func() {
		began := time.Now()
		body, err := p.hedged(p.life, s)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.inFlight--
		sl.body, sl.err = body, err
		if err == nil {
			p.took.add(time.Since(began))
		}
		close(sl.done)
		p.pump()
	})
	return sl
}

// hedged reads s, asking again on a fresh connection when a read runs well past recent ones or fails, and keeps the first whole answer.
func (p *prefetcher) hedged(ctx context.Context, s timeline.Segment) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		body []byte
		err  error
	}
	answers := make(chan answer, attempts)
	asked, running := 0, 0
	ask := func() {
		asked++
		running++
		go func() {
			body, err := p.read(ctx, s)
			answers <- answer{body, err}
		}()
	}
	defer func() {
		cancel()
		for ; running > 0; running-- {
			<-answers
		}
	}()
	ask()
	hedge := time.NewTimer(p.hedgeAfter())
	defer hedge.Stop()
	// retry is the pause after a failure, nil while none is pending.
	var retry <-chan time.Time
	var failure error
	for {
		select {
		case a := <-answers:
			running--
			if a.err == nil {
				if asked > 1 {
					slog.DebugContext(ctx, "a hedged segment read answered", "input", p.input, "uri", s.URI, "asked", asked)
				}
				return a.body, nil
			}
			failure = a.err
			// The origin's final no is the same on every connection.
			if refusal(a.err) != 0 || errors.Is(a.err, errTooLarge) || ctx.Err() != nil {
				return nil, a.err
			}
			if asked < attempts {
				retry = time.After(retryAfter * time.Duration(asked))
			} else if running == 0 {
				return nil, failure
			}
		case <-retry:
			retry = nil
			if asked < attempts {
				ask()
			}
		case <-hedge.C:
			if asked < attempts {
				slog.DebugContext(ctx, "a segment read is running slow; asking again on a fresh connection", "input", p.input, "uri", s.URI, "asked", asked)
				ask()
				hedge.Reset(p.hedgeAfter())
			}
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
}

// hedgeAfter is twice the median of recent reads, within its floor and the origin's patience; with none yet, a default.
func (p *prefetcher) hedgeAfter() time.Duration {
	p.mu.Lock()
	median, any := p.took.median()
	p.mu.Unlock()
	if !any {
		return min(hedgeDefault, patience)
	}
	return min(max(2*median, hedgeFloor), patience)
}
