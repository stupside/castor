package receiver

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stupside/castor/e2e/strategy"
	"github.com/stupside/castor/e2e/timecode"
)

// Playback is where a session is, in the terms every device protocol reports.
type Playback int

const (
	Idle Playback = iota
	Playing
	// Ended is the media playing out; Stopped is the viewer ending it first; Starved is the device running dry.
	Ended
	Stopped
	Starved
)

// Over reports whether playback has ended either way.
func (p Playback) Over() bool { return p == Ended || p == Stopped || p == Starved }

// ResponseCheck holds the response to the receiver's fetch to a protocol's demands; it returns violations.
type ResponseCheck func(declared string, h http.Header) []string

// Setup is what a session plays with, bound at the composition root.
type Setup struct {
	Tools   Tools
	Players strategy.Registry[Player]
	Viewer  Viewer
	Live    bool
}

type Received struct {
	// HandOffs counts every hand-off, refused ones included; what follows is of the last one taken.
	HandOffs int
	URL      string
	HandedAt time.Time
	// ContentType is what castor declared the handed media to be.
	ContentType string
	Played      Measured
	// Playback is how it ended; Ended is when.
	Playback Playback
	Ended    time.Time
	// Captions are the text tracks the sender handed over, as the receiver fetched them.
	Captions []string
	// Problems are protocol violations the receiver saw.
	Problems []string
	// Holds is how often the sender paused playback, and Held for how long in all.
	Holds int
	Held  time.Duration
	// Seek is the viewer's jump, nil when it meant none or playback ended first.
	Seek *Seek
	// Resumed is the hand-off that ended a pause castor made by stopping the device, nil when there was none.
	Resumed *Resumption
}

// Resumption is a device handed its stream again after castor stopped it for the viewer's pause.
type Resumption struct {
	// From is the position it was stopped at, and Stopped how long it was left so.
	From, Stopped time.Duration
}

// Seek is a viewer's jump to another position, and what the device's fetch from there got.
type Seek struct {
	// To is where the viewer jumped to; Offered is whether the hand-off offered a jump at all.
	To      time.Duration
	Offered bool
	// Status is the jump fetch's response code, and Answer the range its header states.
	Status int
	Answer string
	// Before and After are the first picture's presentation time on the tapes played before and after the jump.
	Before, After time.Duration
}

// Begins is where in the media Played begins: where the viewer resumed, or jumped to once castor served the jump.
func (r Received) Begins() time.Duration {
	if r.Resumed != nil {
		return r.Resumed.From
	}
	if r.Seek != nil && r.Seek.Status == http.StatusOK {
		return r.Seek.To
	}
	return 0
}

// Session takes a hand-off and plays it; families drive it from their protocol handlers.
type Session struct {
	setup  Setup
	dir    string
	checks []ResponseCheck
	// headers are what the device puts on its taped fetch, beyond the user agent.
	headers map[string]string

	// ctx and wg bound every goroutine the session runs; ctx ends before the test's cleanup joins them.
	ctx context.Context
	wg  sync.WaitGroup

	mu       sync.Mutex
	received Received
	first    chan struct{}
	// playback is of the last hand-off: stopPlayback ends it, and done closes once what it played is measured.
	playback     context.Context
	stopPlayback context.CancelCauseFunc
	done         chan struct{}
	// stopped is when the sender stopped the playback, and stoppedAt the position it was at.
	stopped   time.Time
	stoppedAt time.Duration

	// clock is the handed playback's clock, which the family's transport holds and releases.
	clock    clock
	realtime bool
	// seekHeader and seekAt are how the device asks for its stream from a position, unset when the hand-off offers no jump.
	seekHeader string
	seekAt     func(time.Duration) string
	// leaveFetch ends the device's fetch of its stream, for one from where the viewer jumps to.
	leaveFetch context.CancelCauseFunc
}

var (
	errSenderStopped = errors.New("sender stopped playback")
	errJumped        = errors.New("the viewer jumped")
)

func NewSession(t *testing.T, setup Setup) *Session {
	// The tape lands in the artifact directory, so `go test -artifacts` keeps what the receiver played.
	s := &Session{setup: setup, dir: t.ArtifactDir(), ctx: t.Context(), first: make(chan struct{})}
	t.Cleanup(s.wg.Wait)
	return s
}

// PlayInRealtime keeps finite buffered playback active for its measured duration.
// Configure before Hand for protocols whose polling must observe actual playback.
func (s *Session) PlayInRealtime() { s.realtime = true }

// TimeSeeks lets the viewer jump: the device fetches the stream again with header set to at(position).
func (s *Session) TimeSeeks(header string, at func(time.Duration) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seekHeader, s.seekAt = header, at
}

// Context ends when the test does.
func (s *Session) Context() context.Context { return s.ctx }

// Go runs f for as long as the session lives; the test does not end before f returns.
func (s *Session) Go(f func()) { s.wg.Go(f) }

// Done closes when the handed playback ends.
func (s *Session) Done() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

// Header puts a request header on the taped fetch, as a device's HTTP stack does.
func (s *Session) Header(key, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.headers == nil {
		s.headers = map[string]string{}
	}
	s.headers[key] = value
}

// Check adds a protocol's demands on the response to the receiver's fetch.
func (s *Session) Check(c ResponseCheck) { s.checks = append(s.checks, c) }

// Problem records a violation for the case to report, safe from any handler goroutine.
func (s *Session) Problem(format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.received.Problems = append(s.received.Problems, fmt.Sprintf(format, args...))
}

// Caption records a text track the receiver fetched.
func (s *Session) Caption(body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.received.Captions = append(s.received.Captions, body)
}

// Hand starts playing url, false where refused: a cast hands over once, and again only to end a pause made by stopping.
func (s *Session) Hand(url, declared string) bool {
	s.mu.Lock()
	s.received.HandOffs++
	tape := "tape"
	switch {
	case s.received.HandOffs == 1:
		close(s.first)
	case s.stoppedToPause():
		s.received.Resumed = &Resumption{From: s.stoppedAt, Stopped: time.Since(s.stopped)}
		before := s.done
		s.mu.Unlock()
		<-before
		s.clock.restart(0)
		s.mu.Lock()
		tape = "tape-resumed"
	default:
		s.mu.Unlock()
		s.Problem("handed another URL %s; a cast hands over once", url)
		return false
	}
	s.received.URL, s.received.ContentType, s.received.HandedAt = url, declared, time.Now()
	playback, stop := context.WithCancelCause(s.ctx)
	done := make(chan struct{})
	s.playback, s.stopPlayback, s.done = playback, stop, done
	s.mu.Unlock()
	s.Go(func() {
		defer stop(nil)
		ended := s.play(playback, url, tape)
		s.mu.Lock()
		s.received.Playback, s.received.Ended = ended, time.Now()
		s.mu.Unlock()
		close(done)
	})
	return true
}

// stoppedToPause is whether the sender stopped the first playback for the viewer's pause; its caller holds mu.
func (s *Session) stoppedToPause() bool {
	remote, ok := s.setup.Viewer.(Remote)
	return ok && remote.Pauses() > 0 && s.received.HandOffs == 2 &&
		errors.Is(context.Cause(s.playback), errSenderStopped)
}

// Stop models a receiver obeying a sender's STOP command, including during LOAD.
func (s *Session) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopPlayback == nil {
		return
	}
	if s.stopped.IsZero() {
		s.stopped = time.Now()
		s.stoppedAt = s.clock.played(s.stopped)
	}
	s.stopPlayback(errSenderStopped)
}

// Jump has the device fetch its stream again from to, false where the hand-off offered no seek; a playback jumps once.
func (s *Session) Jump(to time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.received.Seek != nil {
		s.received.Problems = append(
			s.received.Problems,
			fmt.Sprintf("told to jump to %v after jumping to %v; a playback jumps once", to, s.received.Seek.To),
		)
		return false
	}
	offered := s.seekAt != nil && s.leaveFetch != nil
	s.received.Seek = &Seek{To: to, Offered: offered}
	if offered {
		s.leaveFetch(errJumped)
	}
	return offered
}

func (s *Session) Reach(ctx context.Context, position time.Duration) bool {
	return s.clock.reach(ctx, position)
}

// Hold pauses or resumes the handed playback, as the device's transport is told to.
func (s *Session) Hold(on bool) { s.clock.hold(on) }

// Held reports whether the handed playback is paused.
func (s *Session) Held() bool { return s.clock.holding() }

func (s *Session) Played() time.Duration { return s.clock.played(time.Now()) }

// Timed reports whether Played follows the media: only MPEG-TS states its presentation times to the clock.
func (s *Session) Timed() bool {
	_, timed := s.clock.buffered(time.Now())
	return timed
}

// State is where playback is now.
func (s *Session) State() Playback {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done == nil {
		return Idle
	}
	select {
	case <-s.done:
		return s.received.Playback
	default:
		return Playing
	}
}

// Received waits up to handOff for a hand-off, then for its playback to end; false when nothing was handed over.
func (s *Session) Received(t *testing.T, handOff time.Duration) (Received, bool) {
	t.Helper()
	select {
	case <-s.first:
	case <-time.After(handOff):
		s.mu.Lock()
		defer s.mu.Unlock()
		return Received{Problems: slices.Clone(s.received.Problems)}, false
	}
	select {
	case <-s.Done():
	case <-time.After(3 * time.Minute):
		t.Fatal("the receiver was still playing after 3 minutes")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	got := s.received
	got.Problems = slices.Clone(got.Problems)
	got.Captions = slices.Clone(got.Captions)
	got.Holds, got.Held = s.clock.paused()
	return got, true
}

// play fetches url, hands the response to the first player that takes it, and measures the tape.
func (s *Session) play(playback context.Context, url, name string) Playback {
	watched, cancel := s.setup.Viewer.Watch(playback)
	defer cancel()
	ctx, starve := context.WithCancelCause(watched)
	defer starve(nil)
	ended := func() Playback {
		switch {
		case errors.Is(context.Cause(ctx), errSenderStopped):
			return Stopped
		case errors.Is(context.Cause(ctx), errStarved):
			return Starved
		case s.setup.Viewer.Stopped(watched):
			return Stopped
		}
		return Ended
	}

	run, leave := context.WithCancelCause(ctx)
	defer leave(nil)
	s.mu.Lock()
	s.leaveFetch = leave
	s.mu.Unlock()
	jumped := func() bool { return ctx.Err() == nil && errors.Is(context.Cause(run), errJumped) }
	jumper, jumps := s.setup.Viewer.(Jumper)
	_, remote := s.setup.Viewer.(Remote)
	if jumps {
		after, to := jumper.Seeks()
		go func() {
			if s.clock.reach(run, after) {
				s.Jump(to)
			}
		}()
	}
	resp, err := s.fetch(run, url, nil)
	if err != nil {
		if outcome := ended(); outcome != Ended {
			return outcome
		}
		s.Problem("fetching %s: %v", url, err)
		return Ended
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		s.Problem("fetching %s: %s", url, resp.Status)
		return Ended
	}
	// The device plays what it took in at 1x and gives up on an empty buffer, so a sender late to pause it is caught.
	go s.clock.starve(ctx, starve)
	started := time.Now()
	tape, ok := s.record(run, resp, url, name, ended, jumps || remote)
	if !ok {
		return ended()
	}
	if jumped() {
		return s.playFromJump(ctx, url, tape, ended)
	}
	played, ok := s.measure(tape)
	outcome := ended()
	if ok && s.realtime && outcome == Ended {
		s.drain(run, started, played.Duration)
		if jumped() {
			return s.playFromJump(ctx, url, tape, ended)
		}
		outcome = ended()
	}
	return outcome
}

// playFromJump fetches url again from where the viewer jumped to and plays on to the end.
func (s *Session) playFromJump(ctx context.Context, url, before string, ended func() Playback) Playback {
	s.mu.Lock()
	header, at, to := s.seekHeader, s.seekAt, s.received.Seek.To
	s.mu.Unlock()
	s.clock.restart(to)
	resp, err := s.fetch(ctx, url, map[string]string{header: at(to)})
	if err != nil {
		if outcome := ended(); outcome != Ended {
			return outcome
		}
		s.Problem("jumping to %v on %s: %v", to, url, err)
		return Ended
	}
	defer resp.Body.Close()
	s.mu.Lock()
	s.received.Seek.Status, s.received.Seek.Answer = resp.StatusCode, resp.Header.Get(header)
	s.mu.Unlock()
	if resp.StatusCode != http.StatusOK {
		// A refused jump ends playback where it was, so what played before it is what played.
		s.measure(before)
		return Ended
	}
	tape, ok := s.record(ctx, resp, url, "tape-jumped", ended, true)
	if !ok {
		return ended()
	}
	if previous, err := measure(s.setup.Tools.FFmpeg, s.setup.Tools.FFprobe, before); err != nil {
		s.Problem("measuring what was played before the jump: %v", err)
	} else {
		s.mu.Lock()
		s.received.Seek.Before = previous.VideoStart
		s.mu.Unlock()
	}
	if played, ok := s.measure(tape); ok {
		s.mu.Lock()
		s.received.Seek.After = played.VideoStart
		s.mu.Unlock()
	}
	if ended() == Ended {
		s.clock.reach(ctx, s.clock.taken())
	}
	return ended()
}

// link is a device's connection to its media. Its kernel buffer is small, as megabytes of it would pass for media the device took.
var link = &http.Client{Transport: &http.Transport{DialContext: func(
	ctx context.Context,
	network, address string,
) (net.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetReadBuffer(64 << 10)
	}
	return conn, err
}}}

// fetch opens url as the device does, with extra headers on its own, and holds a 200 to the protocol's demands.
func (s *Session) fetch(ctx context.Context, url string, extra map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	s.mu.Lock()
	for key, value := range s.headers {
		req.Header.Set(key, value)
	}
	declared := s.received.ContentType
	s.mu.Unlock()
	for key, value := range extra {
		req.Header.Set(key, value)
	}
	resp, err := link.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	for _, check := range s.checks {
		for _, v := range check(declared, resp.Header) {
			s.Problem("%s", v)
		}
	}
	return resp, nil
}

// record plays resp onto the named tape through the first player that takes it; one cut short by a stop or a jump keeps what landed.
func (s *Session) record(
	ctx context.Context,
	resp *http.Response,
	url, name string,
	ended func() Playback,
	paced bool,
) (string, bool) {
	body := bufio.NewReader(resp.Body)
	head, _ := body.Peek(512)
	player, ok := s.setup.Players.First(func(p Player) bool { return p.Plays(head) })
	if !ok {
		s.Problem("no player takes what %s serves", url)
		return "", false
	}
	var taken io.Reader = &timed{r: body, clock: &s.clock}
	if paced {
		taken = ahead{r: taken, ctx: ctx, clock: &s.clock}
	}
	tape, err := player.Record(ctx, Recording{
		URL: url, Body: taken, Tape: filepath.Join(s.dir, name), FFmpeg: s.setup.Tools.FFmpeg, Viewer: s.setup.Viewer,
	})
	if err != nil && ended() == Ended && !errors.Is(context.Cause(ctx), errJumped) {
		s.Problem("%s player on %s: %v", player.Name(), url, err)
		return "", false
	}
	return tape, true
}

// measure reads the tape as what was played.
func (s *Session) measure(tape string) (Measured, bool) {
	played, err := measure(s.setup.Tools.FFmpeg, s.setup.Tools.FFprobe, tape)
	if err != nil {
		s.Problem("measuring what was played: %v", err)
		return Measured{}, false
	}
	if s.setup.Live && !s.setup.Viewer.WillStop() {
		ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
		defer cancel()
		if played.AudioPackets > 0 {
			played.AudioEnd, _, err = packetTimes(ctx, s.setup.Tools.FFprobe, tape, "a:0")
			if err != nil {
				s.Problem("measuring live audio: %v", err)
				return Measured{}, false
			}
		}
		played.Duration = played.liveDuration()
		played.Source, err = timecode.Read(ctx, s.setup.Tools.FFmpeg, tape)
		if err != nil {
			s.Problem("reading the live recording: %v", err)
			return Measured{}, false
		}
	}

	s.mu.Lock()
	s.received.Played = played
	s.mu.Unlock()
	return played, true
}

// drain waits for downloaded media to play, honoring pause and STOP. Reading a
// finite file into the tape is faster than displaying it on a receiver.
func (s *Session) drain(ctx context.Context, started time.Time, duration time.Duration) {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		_, held := s.clock.paused()
		if !s.Held() && time.Since(started)-held >= duration {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
