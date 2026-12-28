package health

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// simulation is a whole cast: a read, maybe an encoder, a link, and a device that fills a buffer and plays it. Media is in seconds.
type simulation struct {
	start time.Time
	ran   float64
	// link is how much of a cast at weight the device's link carries a second, and read how much of the program is read.
	link, read func(at float64) float64
	// encoder is the share of real time an encoder makes, zero for one that keeps up; chained keeps it ten seconds ahead of the device.
	encoder float64
	chained bool
	scenes  []scene

	// The device stops asking with full in hand, and asks again at refill.
	full, refill float64
	saysPosition bool
	viewerHolds  func(at float64) bool

	taken, played   float64
	asking, stalled bool
	lastByte        time.Time
	playback        Playback
	finished        chan struct{}
	// lifted is when a heavier rate went on trial.
	lifted float64
}

// scene is where in the program the cast begins to weigh share of weight.
type scene struct{ from, share float64 }

const (
	fastLink = 3
	readLead = 90
)

func steady(share float64) func(float64) float64 { return func(float64) float64 { return share } }

func newSimulation() *simulation {
	return &simulation{
		start: time.Now(), link: steady(fastLink), read: func(at float64) float64 { return at + readLead },
		scenes: []scene{{0, 1}}, full: 10, refill: 9.9, asking: true, stalled: true,
		viewerHolds: func(float64) bool { return false }, finished: make(chan struct{}), lifted: 1e9,
	}
}

// networkDown stops the link from from on for length, and the read with it where shared.
func (s *simulation) networkDown(from, length float64, shared bool) {
	link, read := s.link, s.read
	s.link = func(at float64) float64 {
		if at > from && at < from+length {
			return 0
		}
		return link(at)
	}
	if shared {
		s.read = func(at float64) float64 { return read(at) - max(0, min(at-from, length)) }
	}
}

func (s *simulation) made(at float64) float64 {
	made := s.read(at)
	if s.encoder > 0 {
		made = min(made, 10+s.encoder*at)
	}
	if s.chained {
		made = min(made, s.taken+10)
	}
	return made
}

func (s *simulation) share(position float64) float64 {
	share := 1.0
	for _, c := range s.scenes {
		if c.from <= position {
			share = c.share
		}
	}
	return share
}

func (s *simulation) bytesTo(position float64) int64 {
	var seconds float64
	for i, c := range s.scenes {
		to := position
		if i+1 < len(s.scenes) {
			to = min(to, s.scenes[i+1].from)
		}
		seconds += max(0, to-c.from) * c.share
	}
	return int64(seconds * weight)
}

// run carries the simulation on to now.
func (s *simulation) run() {
	const step = 0.02
	for s.ran < time.Since(s.start).Seconds() {
		s.ran += step
		now := s.start.Add(seconds(s.ran))
		inHand := s.taken - s.played
		s.asking = inHand < s.full-0.05 && (s.asking || inHand <= s.refill)
		if s.asking {
			if took := min(s.link(s.ran)*step/s.share(s.taken), s.full-inHand, s.made(s.ran)-s.taken); took > 0 {
				s.taken += took
				s.lastByte = now
			}
		}
		// It plays again two seconds after it ran out.
		inHand = s.taken - s.played
		s.stalled = inHand <= step || s.stalled && inHand < 2
		held := s.viewerHolds(s.ran)
		s.playback.Viewer = held
		s.playback.Stopped.Set(held, now)
		if !held && !s.stalled {
			s.played += step
		}
		if s.saysPosition && int(s.ran/5) != int((s.ran-step)/5) {
			s.playback.At, s.playback.Asked = seconds(s.played), now
		}
	}
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

func (s *simulation) Transfer() Transfer {
	s.run()
	return Transfer{Bytes: s.bytesTo(s.taken), Last: s.lastByte}
}

func (s *simulation) Playback() Playback {
	s.run()
	return s.playback
}

func (s *simulation) Progress() media.Progress {
	return media.Progress{Position: seconds(s.read(time.Since(s.start).Seconds())), Speed: 1}
}

func (s *simulation) Err() error { return nil }

func (s *simulation) Done() <-chan struct{} { return s.finished }

func (s *simulation) Evidence() []string { return nil }

func (s *simulation) delivery() makingFor {
	return makingFor{start: s.start, making: func(at time.Duration) media.Progress {
		s.run()
		made := s.made(at.Seconds())
		return media.Progress{Position: seconds(made), Bytes: s.bytesTo(made), Speed: 1}
	}}
}

// asked is one change of rate, what the device held then, and what it was put down to.
type asked struct {
	rated
	inHand float64
	limit  limit
}

func (a asked) String() string {
	return fmt.Sprintf("%s to %s at %v with %.1fs in hand for %s", a.move, a.target, a.after, a.inHand, a.limit)
}

// watch has o decide the simulation's rate until ctx ends; a device asked to pause refuses.
func (s *simulation) watch(ctx context.Context, rate media.Bitrate) (*Observer, []asked) {
	o := Observe(Monitor{
		Subject:    "the playing cast",
		Phase:      Playing,
		Producer:   s,
		Telemetry:  s,
		Served:     s.delivery(),
		Audience:   s,
		Player:     s,
		Holdable:   true,
		Switchable: true,
		Asked:      rate,
	})
	unasked := rate
	if unasked == 0 {
		unasked = weight * 8
	}
	var changes []asked
	for {
		decision, err := o.Next(ctx)
		if err != nil {
			return o, changes
		}
		if decision != ChangeRate {
			o.Applied(ctx, decision, errors.New("unsupported"))
			continue
		}
		at := time.Since(s.start)
		changes = append(changes, asked{
			rated{o.pending.move, o.Target(), at},
			s.taken - s.played,
			o.Latest().limitedBy(),
		})
		if o.pending.move == rateLifted {
			s.lifted = at.Seconds()
		}
		s.scenes = append(s.scenes, scene{s.taken, float64(o.Target()) / float64(unasked)})
		if err := o.Rated(ctx, s.bytesTo(s.taken), nil); err != nil {
			return o, changes
		}
	}
}

// Whatever leaves the device short but its own link says nothing of what the link carries.
func TestACastKeepsItsRateWhereTheLinkCarriesIt(t *testing.T) {
	type cause struct {
		name string
		set  func(*simulation)
	}
	causes := []cause{
		{"the source delivers 0.6 of playback to a device that will not pause", func(s *simulation) {
			s.saysPosition = true
			s.read = func(at float64) float64 { return 30 + 0.6*at }
		}},
		{"the network stops for 8s, and the device comes back 6s after the read", func(s *simulation) {
			s.full, s.refill, s.saysPosition = 6, 5.9, true
			s.networkDown(60, 8, true)
			s.networkDown(68, 6, false)
		}},
		{"the network stopped for 30s, and a light scene comes minutes later", func(s *simulation) {
			s.networkDown(60, 30, true)
			s.scenes = []scene{{0, 1}, {300, 0.7}, {360, 1}}
		}},
	}
	for _, length := range []float64{1.5, 4, 6} {
		causes = append(causes, cause{fmt.Sprintf("the device alone is cut off for %vs", length), func(s *simulation) {
			s.networkDown(60, length, false)
		}})
	}
	for _, buffer := range []struct{ full, refill float64 }{{20, 5}, {30, 10}, {40, 12}} {
		causes = append(causes, cause{fmt.Sprintf(
			"a device fills to %vs and asks again at %vs", buffer.full, buffer.refill,
		), func(s *simulation) {
			s.full, s.refill = buffer.full, buffer.refill
		}})
	}
	for _, from := range []float64{60, 68, 76} {
		causes = append(causes, cause{fmt.Sprintf("the viewer pauses at %vs", from), func(s *simulation) {
			s.full, s.refill, s.saysPosition = 30, 10, true
			s.viewerHolds = func(at float64) bool { return at >= from && at < from+30 }
		}})
	}
	for _, length := range []float64{1.5, 2, 3, 5, 6, 7, 7.5, 9, 30} {
		for _, saysPosition := range []bool{false, true} {
			causes = append(causes, cause{fmt.Sprintf(
				"the network stops for %vs, position said %t", length, saysPosition,
			), func(s *simulation) {
				s.full, s.refill, s.saysPosition = 3, 2.9, saysPosition
				s.networkDown(60, length, true)
			}})
		}
	}
	for _, tt := range causes {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newSimulation()
				tt.set(s)
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Minute)
				defer cancel()
				if _, changes := s.watch(ctx, 0); len(changes) != 0 {
					t.Errorf("the cast was changed: %v", changes)
				}
			})
		})
	}
}

func TestACastIsLightenedForALinkThatTurnsSlow(t *testing.T) {
	for _, share := range []float64{0.4, 0.6, 0.85} {
		for _, saysPosition := range []bool{false, true} {
			for _, chained := range []bool{false, true} {
				t.Run(fmt.Sprintf(
					"%v of the cast, position said %t, encoded %t", share, saysPosition, chained,
				), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						s := newSimulation()
						s.saysPosition, s.chained = saysPosition, chained
						s.link = func(at float64) float64 {
							if at > 60 {
								return share
							}
							return fastLink
						}
						ctx, cancel := context.WithTimeout(t.Context(), 200*time.Second)
						defer cancel()
						_, changes := s.watch(ctx, 0)
						if len(changes) == 0 || changes[0].move != rateLightened || changes[0].limit != theLink {
							t.Fatalf("changes = %v, want the cast lightened for the link", changes)
						}
						// Ten seconds in hand last this long; what it says of its position shows only a picture that stopped.
						dry := time.Minute + seconds(10/(1-share))
						if by := dry + 25*time.Second; changes[0].after > by {
							t.Errorf("lightened at %v, want it by %v", changes[0].after, by)
						}
						if !saysPosition && changes[0].inHand < 1 {
							t.Errorf(
								"lightened with %.1fs in hand, want it before the device runs dry", changes[0].inHand,
							)
						}
						if last := changes[len(changes)-1]; float64(last.target) > share*weight*8 {
							t.Errorf("left at %s, more than the link carries: %v", last.target, changes)
						}
					})
				})
			}
		}
	}
}

// Nothing left to read leaves only the link to blame.
func TestASlowLinkIsSeenBeforeTheDeviceRunsDryAfterTheReadFinished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSimulation()
		s.read = func(at float64) float64 { return min(150, at+readLead) }
		time.AfterFunc(time.Minute, func() { close(s.finished) })
		s.link = func(at float64) float64 {
			if at > 85 {
				return 0.5
			}
			return fastLink
		}
		ctx, cancel := context.WithTimeout(t.Context(), 130*time.Second)
		defer cancel()
		if _, changes := s.watch(ctx, 0); len(changes) == 0 || changes[0].move != rateLightened ||
			changes[0].inHand < 2 {
			t.Errorf("changes = %v, want the cast lightened while the device still holds media", changes)
		}
	})
}

func TestASlowLinkIsSeenBehindAReadThatLandsWholeSegments(t *testing.T) {
	for _, length := range []float64{4, 6, 8, 10, 12} {
		synctest.Test(t, func(t *testing.T) {
			s := newSimulation()
			s.link = steady(0.6)
			s.read = func(at float64) float64 { return 30 + length*math.Floor(at/length) }
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			if _, changes := s.watch(ctx, 0); len(changes) == 0 || changes[0].move != rateLightened {
				t.Errorf("segments of %vs: changes = %v, want the cast lightened", length, changes)
			}
		})
	}
}

func TestASlowEncoderIsNotPutDownToTheLink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSimulation()
		s.encoder = 0.7
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		if _, changes := s.watch(ctx, 0); len(changes) != 1 || changes[0].move != rateLightened ||
			changes[0].limit != theProduction {
			t.Errorf("changes = %v, want one lighter cast put down to %s", changes, theProduction)
		}
	})
}

// A heavier rate stands or falls on what the device was measured to take of it.
func TestATrialIsDecidedByTheLinkAlone(t *testing.T) {
	const lifted = 1.25
	for _, tt := range []struct {
		name string
		set  func(*simulation)
		want rateEvent
	}{
		{"a link that carries it", func(*simulation) {}, rateHeld},
		{"a link that does not", func(s *simulation) { s.link = steady(1.05) }, rateGivenBack},
		{"a link that does not, with the read silent for 30s", func(s *simulation) {
			s.link = steady(1.05)
			s.read = func(at float64) float64 {
				if at > s.lifted && at < s.lifted+30 {
					return s.lifted + readLead
				}
				return at + readLead
			}
		}, rateGivenBack},
		{"the network stops for 4s", func(s *simulation) { s.networkDown(45, 4, true) }, rateHeld},
		{"the source slows to 0.6 of playback for 20s", func(s *simulation) {
			s.full, s.refill = 10, 9.9
			s.read = func(at float64) float64 {
				if at < 35 {
					return at + 15
				}
				return 50 + 0.6*min(at-35, 20) + 2*max(0, at-55)
			}
		}, rateHeld},
		{"the device alone is cut off for a second and a half", func(s *simulation) {
			s.networkDown(45, 1.5, false)
		}, rateHeld},
		{"the device alone is cut off for 4s", func(s *simulation) { s.networkDown(45, 4, false) }, rateHeld},
		{"a device that fills to 40s and asks again at 12s", func(s *simulation) {
			s.full, s.refill = 40, 12
		}, rateHeld},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newSimulation()
				s.full, s.refill = 30, 29.9
				tt.set(s)
				ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
				defer cancel()
				o, changes := s.watch(ctx, weight*8)
				if len(changes) == 0 || changes[0].move != rateLifted || changes[0].target != lifted*weight*8 {
					t.Fatalf("changes = %v, want a heavier rate tried first", changes)
				}
				givenBack := slices.ContainsFunc(changes, func(a asked) bool { return a.move == rateGivenBack })
				if wantBack := tt.want == rateGivenBack; givenBack != wantBack ||
					!wantBack && !o.asked.machine.Is(rateProven) {
					t.Errorf("the heavier rate is %s after %v, want it %s", o.asked.machine.State(), changes, tt.want)
				}
			})
		})
	}
}

// Another rung of the source is read from behind where the last one got to, so its position stands still while its bytes land.
func TestAReadCatchingUpWithTheLastOneIsNotCutOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		read := &frozenProducer{done: make(chan struct{}), position: time.Minute}
		var landed int64
		o := Observe(Monitor{Phase: Playing, Producer: read, Telemetry: read, Landed: func() (int64, error) {
			return landed, nil
		}})
		sample := func(landing int64) Vitals {
			t.Helper()
			time.Sleep(pollInterval)
			landed += landing
			h, err := o.read(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			return h
		}
		for range 100 {
			if h := sample(1 << 10); h.silent {
				t.Fatal("a read landing bytes is silent")
			}
		}
		for range int(falterSpan / pollInterval) {
			sample(0)
		}
		if h := sample(0); !h.silent {
			t.Error("a read landing nothing is not silent")
		}
		if h := sample(1); h.silent {
			t.Error("a read landing bytes again is silent")
		}
	})
}
