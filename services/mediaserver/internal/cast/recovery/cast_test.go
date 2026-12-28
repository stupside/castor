package recovery

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/compose"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

// scriptedRunner answers attempts in sequence and records what it was asked to run.
type scriptedRunner struct {
	outcomes []Outcome
	seen     []Attempt
}

func (r *scriptedRunner) Run(_ context.Context, a Attempt) Outcome {
	r.seen = append(r.seen, a)
	if len(r.seen) > len(r.outcomes) {
		return Outcome{Err: errors.New("the loop ran an attempt nothing was scripted for")}
	}
	// An attempt's playback begins where it was asked to, unless the script says otherwise.
	out := r.outcomes[len(r.seen)-1]
	if out.Evidence.Began == 0 {
		out.Evidence.Began = a.Program.Start
	}
	return out
}

// fakeProgram publishes scripted answers per link and every other link unchanged.
type fakeProgram struct {
	answers map[string]published
}

type published struct {
	url    string
	origin source.Origin
	rung   source.Rendition
	err    error
}

func (p *fakeProgram) Resolve(
	_ context.Context,
	s *source.Stream,
	_ source.Rendition,
	_ media.Bitrate,
) (source.Resolution, error) {
	answer, ok := p.answers[s.URL.String()]
	switch {
	case !ok:
		program, err := source.ProgramFor(s)
		return source.Resolution{Program: program}, err
	case answer.err != nil:
		return source.Resolution{}, answer.err
	}
	link := *s
	if answer.url != "" {
		u, err := url.Parse(answer.url)
		if err != nil {
			panic(err)
		}
		link.URL = u
	}
	program, err := source.ProgramFor(&link)
	if err == nil {
		program.Inputs[0].Fetch = media.Fetch{
			Segmented: answer.origin.Segmented,
			Framing:   answer.origin.Framing,
			Live:      answer.origin.Live,
		}
	}
	return source.Resolution{Program: program, Origin: answer.origin, Rendition: answer.rung}, err
}

func publishing(head *source.Stream, origin source.Origin, chosen source.Rendition) *fakeProgram {
	return &fakeProgram{answers: map[string]published{head.URL.String(): {origin: origin, rung: chosen}}}
}

// judged is an outcome the watch ended, revisable only before playback.
func judged(k health.Kind, reached health.Phase, h health.Vitals) Outcome {
	return Outcome{
		Err:      &health.Fault{Kind: k, Subject: "the cast under watch", Revise: reached < health.Playing, Vitals: h},
		Evidence: Evidence{Reached: reached, Verdict: k, Vitals: h},
	}
}

var delivered = Outcome{Evidence: Evidence{Reached: health.Delivered}}

// observed is a run that got little done: 33KB and 1s of media in 30s.
var observed = health.Vitals{Landed: 33088, Position: time.Second, Samples: 4}

func link(t *testing.T, raw string) *source.Stream {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return &source.Stream{URL: u, ContentType: media.HLS, Headers: http.Header{"Referer": {"https://player.example/"}}}
}

func primaryInput(t *testing.T, program media.Program) media.Input {
	t.Helper()
	input, ok := program.PrimaryInput()
	if !ok {
		t.Fatalf("program has no primary input: %+v", program)
	}
	return input
}

func ladder(rungs ...source.Rendition) source.Origin {
	return source.Origin{Renditions: rungs, Segmented: true, Duration: 2 * time.Hour}
}

func rung(t *testing.T, raw string, bitrate media.Bitrate, height int) source.Rendition {
	t.Helper()
	return source.Rendition{URL: link(t, raw).URL, Bitrate: bitrate, Height: height}
}

func candidates(t *testing.T, raws ...string) []*source.Stream {
	t.Helper()
	var out []*source.Stream
	for _, raw := range raws {
		out = append(out, link(t, raw))
	}
	return out
}

func mustFault(t *testing.T, err error) *fault {
	t.Helper()
	f, ok := errors.AsType[*fault](err)
	if !ok {
		t.Fatalf("cast error = %v, want a fault", err)
	}
	return f
}

func TestOnlyADeviceHandedWhatItFetchesItselfIsServedInstead(t *testing.T) {
	refusal := errors.New("SOAP 714")
	for _, tc := range []struct {
		name    string
		handoff bool
		want    string
	}{
		{"handed the source", true, string(serveInstead.action)},
		{"already served", false, string(switchCandidate.action)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := Intent{
				Turns:      unheard{},
				Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
				Deadline:   30 * time.Second,
			}
			refused := Outcome{
				Err:      refusal,
				Evidence: Evidence{Reached: health.Opening, PlayErr: refusal, Handoff: tc.handoff},
			}
			run := &scriptedRunner{outcomes: []Outcome{refused, delivered}}
			if err := Cast(t.Context(), in, run, &fakeProgram{}); err != nil || len(run.seen) != 2 {
				t.Fatalf("Cast error = %v after %d attempts, want the second attempt to deliver", err, len(run.seen))
			}
			got := string(switchCandidate.action)
			if next := run.seen[1]; next.candidate == 0 && next.Delivery == compose.DeliveryServe {
				got = string(serveInstead.action)
			}
			if got != tc.want {
				t.Errorf("the refusal was answered by %s, want %s", got, tc.want)
			}
		})
	}
}

func TestUnreadableLinksAreMovedPastInRankOrder(t *testing.T) {
	in := Intent{Turns: unheard{}, Candidates: candidates(t,
		"https://cdn.example/expired.m3u8",
		"https://other.example/two.m3u8",
		"https://third.example/403.m3u8",
		"https://fourth.example/four.m3u8",
	), Deadline: 30 * time.Second}
	prog := &fakeProgram{answers: map[string]published{
		"https://cdn.example/expired.m3u8": {err: errors.New("HTTP 403")},
		"https://third.example/403.m3u8":   {err: errors.New("HTTP 403")},
	}}
	run := &scriptedRunner{outcomes: []Outcome{judged(health.Dead, health.Reading, health.Vitals{}), delivered}}

	if err := Cast(t.Context(), in, run, prog); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if len(run.seen) != 2 || run.seen[0].candidate != 1 || run.seen[1].candidate != 3 {
		t.Fatalf("attempts = %+v, want candidates 1 then 3", run.seen)
	}
}

func TestRecoveryTriesSameURLWithDifferentReplayHeaders(t *testing.T) {
	first := link(t, "https://cdn.example/movie.m3u8")
	first.Headers.Set("Referer", "https://one.example/")
	second := link(t, first.URL.String())
	second.Headers.Set("Referer", "https://two.example/")
	in := Intent{Turns: unheard{}, Candidates: []*source.Stream{first, second}, Deadline: 30 * time.Second}
	run := &scriptedRunner{outcomes: []Outcome{judged(health.Dead, health.Reading, health.Vitals{}), delivered}}
	if err := Cast(t.Context(), in, run, &fakeProgram{}); err != nil {
		t.Fatal(err)
	}
	if len(run.seen) != 2 || run.seen[0].candidate != 0 || run.seen[1].candidate != 1 {
		t.Fatalf("attempts = %+v, want each same-URL candidate", run.seen)
	}
	if got := primaryInput(t, run.seen[0].Program).Headers.Get("Referer"); got != "https://one.example/" {
		t.Errorf("first request Referer = %q", got)
	}
	if got := primaryInput(t, run.seen[1].Program).Headers.Get("Referer"); got != "https://two.example/" {
		t.Errorf("second request Referer = %q", got)
	}
}

func TestATimelineCastorCouldNotReadMovesToTheNextLink(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.mpd", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	unread := errors.New("HTTP 503")
	failed := Outcome{Err: unread, Evidence: Evidence{Reached: health.Reading, TimelineErr: unread}}
	run := &scriptedRunner{outcomes: []Outcome{failed, delivered}}

	if err := Cast(t.Context(), in, run, &fakeProgram{}); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if len(run.seen) != 2 || run.seen[1].candidate != 1 {
		t.Fatalf("attempts = %+v, want the second link after the first's timeline could not be read", run.seen)
	}
}

func TestACastWithNoReadableLinkRunsNothing(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8"),
		Deadline:   30 * time.Second,
	}
	prog := &fakeProgram{answers: map[string]published{"https://cdn.example/one.m3u8": {err: errors.New("HTTP 410")}}}
	run := &scriptedRunner{}

	if err := Cast(t.Context(), in, run, prog); err == nil || len(run.seen) != 0 {
		t.Fatalf("Cast error = %v, attempts = %d; want a refusal before anything ran", err, len(run.seen))
	}
}

func TestCastSwitchesToTheNextLinkOnItsOwnLadder(t *testing.T) {
	sole := source.Origin{
		Renditions: []source.Rendition{rung(t, "https://cdn.example/2160.m3u8", 6941000, 2160)},
		Segmented:  true,
	}
	other := ladder(
		rung(t, "https://other.example/1080.m3u8", 3000000, 1080),
		rung(t, "https://other.example/720.m3u8", 1200000, 720),
	)
	other.Framing = media.FramingInBand
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/2160.m3u8", "https://other.example/master.m3u8"),
		Deadline:   30 * time.Second,
	}
	prog := &fakeProgram{answers: map[string]published{
		"https://cdn.example/2160.m3u8": {origin: sole, rung: sole.Renditions[0]},
		"https://other.example/master.m3u8": {
			url:    "https://other.example/720.m3u8",
			origin: other,
			rung:   other.Renditions[1],
		},
	}}
	run := &scriptedRunner{outcomes: []Outcome{judged(health.Dead, health.Reading, health.Vitals{}), delivered}}

	if err := Cast(t.Context(), in, run, prog); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if len(run.seen) != 2 {
		t.Fatalf("ran %d attempts, want 2", len(run.seen))
	}
	second := run.seen[1]
	if second.candidate != 1 || primaryInput(t, second.Program).URL.String() != "https://other.example/720.m3u8" {
		t.Errorf(
			"second attempt = candidate %d reading %s, want candidate 1 on its narrowed rung", second.candidate,
			primaryInput(t, second.Program).URL,
		)
	}
	if second.Rendition.Bitrate != 1200000 || len(second.Origin.Renditions) != 2 {
		t.Errorf(
			"second attempt carries rung %d over %d renditions, want the new link's own ladder",
			second.Rendition.Bitrate, len(second.Origin.Renditions),
		)
	}
	if got := second.Fetch[second.Program.ClockInput].Deadline; got == 0 {
		t.Errorf("second attempt reads with no deadline, want the policy of the new link's own framing")
	}
}

func TestARefusalAfterARevisionStatesWhatPromptedTheRevision(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8"),
		Deadline:   30 * time.Second,
	}
	refusal := errors.New("the chromecast did not answer within 20s")
	stalled := judged(health.Stalled, health.Reading, health.Vitals{Landed: 33088})
	refused := Outcome{Err: refusal, Evidence: Evidence{Reached: health.Opening, PlayErr: refusal}}
	run := &scriptedRunner{outcomes: []Outcome{stalled, refused}}

	err := Cast(t.Context(), in, run, &fakeProgram{})
	if f := mustFault(t, err); f.kind != deviceRefused {
		t.Fatalf("ended on %s, want the device's refusal the second attempt met", f.kind)
	}
	if want := "already tried: " + string(relaxRead.action) +
		" after the source stopped delivering"; !strings.Contains(err.Error(), want) {
		t.Errorf("the refusal %q does not say the source stalled first: want %q", err, want)
	}
}

func TestCastRelaxesAStalledReadBeforeAbandoningTheLink(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	stalled := judged(health.Stalled, health.Reading, health.Vitals{Landed: 33088})
	run := &scriptedRunner{outcomes: []Outcome{stalled, stalled, delivered}}

	if err := Cast(
		t.Context(),
		in,
		run,
		publishing(in.Candidates[0], source.Origin{Segmented: true}, source.Rendition{}),
	); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if len(run.seen) != 3 {
		t.Fatalf("ran %d attempts, want 3: the same link politely, then the next", len(run.seen))
	}
	second := run.seen[1]
	if second.candidate != 0 {
		t.Errorf("the second attempt changed link before asking the first one politely")
	}
	if pace := second.Fetch[second.Program.ClockInput].Pace; pace.Realtime != 1 || pace.Burst != 0 {
		t.Errorf("the relaxed read is paced %+v, want playback pace with no burst", pace)
	}
	if run.seen[2].candidate != 1 {
		t.Errorf("third attempt reads candidate %d, want the next link", run.seen[2].candidate)
	}
}

func TestCastDecodesTheAxisWhoseCopyBrokeUpstream(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8"),
		Deadline:   30 * time.Second,
	}
	run := &scriptedRunner{outcomes: []Outcome{broke(media.Axes{Video: true, Audio: true}), delivered}}

	if err := Cast(
		t.Context(),
		in,
		run,
		publishing(in.Candidates[0], source.Origin{Segmented: true}, source.Rendition{}),
	); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if len(run.seen) != 2 {
		t.Fatalf("ran %d attempts, want 2", len(run.seen))
	}
	if run.seen[0].Decode.Any() {
		t.Error("the first attempt decoded before any evidence asked it to")
	}
	if second := run.seen[1]; !second.Decode.Video || !second.Decode.Audio || second.candidate != 0 {
		t.Errorf(
			"second attempt decodes %s on candidate %d, want every copied axis on the same link", second.Decode,
			second.candidate,
		)
	}
}

// starvedAt is a cast that played for the given media and then outran its read.
func starvedAt(played time.Duration) Outcome {
	fault := health.DeviceStarved("the playing cast", media.Progress{Bytes: 1 << 20, Position: played}, 1<<20)
	return Outcome{
		Err:      fault,
		Evidence: Evidence{Reached: health.Playing, Verdict: health.Starved, Vitals: fault.Vitals},
	}
}

func TestAPlayingCastWhoseSourceGaveOutResumesOnTheNextLinkWhereItGotTo(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	run := &scriptedRunner{outcomes: []Outcome{starvedAt(816 * time.Second), delivered}}

	if err := Cast(t.Context(), in, run, &fakeProgram{}); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if len(run.seen) != 2 {
		t.Fatalf("ran %d attempts, want 2", len(run.seen))
	}
	second := run.seen[1]
	if second.Program.Start != 816*time.Second {
		t.Errorf("second attempt starts at %s, want where the viewer got to", second.Program.Start)
	}
	if second.Program.SelfFetchable() {
		t.Error("second attempt could be handed to a device, which would start it over")
	}
	if run.seen[0].Program.Start != 0 {
		t.Errorf("first attempt starts at %s, want the beginning", run.seen[0].Program.Start)
	}
}

func TestASeekRunsTheNextAttemptFromWhereTheViewerMovedTheCast(t *testing.T) {
	head := link(t, "https://cdn.example/one.m3u8")
	var mu sync.Mutex
	var turns []string
	turn := func(name string) { mu.Lock(); turns = append(turns, name); mu.Unlock() }
	helm := NewHelm(leftDevice{left: func() { turn("left") }})
	in := Intent{Turns: unheard{}, Candidates: []*source.Stream{head}, Deadline: 30 * time.Second, Helm: helm}
	var seen []Attempt
	run := runnerFunc(func(ctx context.Context, a Attempt) Outcome {
		seen = append(seen, a)
		turn("attempt")
		if len(seen) > 1 {
			return delivered
		}
		// The first attempt plays until the viewer moves it.
		<-ctx.Done()
		return Outcome{Err: context.Cause(ctx), Evidence: Evidence{Reached: health.Playing, Cancelled: true}}
	})
	cast := make(chan error, 1)
	go func() { cast <- Cast(t.Context(), in, run, publishing(head, ladder(), source.Rendition{})) }()

	if err := asked(t, helm, SeekTo{At: 3 * time.Hour}); !errors.Is(err, ErrNoPosition) {
		t.Errorf("seeking past the two hours of media: %v, want no such position", err)
	}
	if err := asked(t, helm, SeekTo{At: 40 * time.Minute}); err != nil {
		t.Fatalf("seeking within the media: %v", err)
	}
	if err := <-cast; err != nil {
		t.Fatalf("cast: %v", err)
	}
	if len(seen) != 2 || seen[1].Program.Start != 40*time.Minute || seen[1].Try != 2 {
		t.Errorf(
			"ran %d attempts, the last from %s on try %d; want a second from 40m", len(seen),
			seen[len(seen)-1].Program.Start, seen[len(seen)-1].Try,
		)
	}
	mu.Lock()
	defer mu.Unlock()
	if last := len(turns) - 1; len(turns) != 3 || turns[last] != "attempt" || !slices.Contains(turns[:last], "left") {
		t.Errorf("turns %v, want the stream left once the seek was taken, before the next attempt", turns)
	}
}

func TestResumesAccumulateAcrossAttempts(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	run := &scriptedRunner{outcomes: []Outcome{starvedAt(100 * time.Second), starvedAt(50 * time.Second), delivered}}

	if err := Cast(t.Context(), in, run, &fakeProgram{}); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if got := run.seen[2].Program.Start; got != 150*time.Second {
		t.Errorf("third attempt starts at %s, want the sum of what was played", got)
	}
}

func TestALiveCastThatPlayedIsTakenUpAtItsEdge(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	live := &fakeProgram{answers: map[string]published{
		in.Candidates[0].URL.String(): {origin: source.Origin{Segmented: true, Live: true}},
		in.Candidates[1].URL.String(): {origin: source.Origin{Segmented: true, Live: true}},
	}}
	run := &scriptedRunner{outcomes: []Outcome{starvedAt(time.Minute), delivered}}

	if err := Cast(t.Context(), in, run, live); err != nil {
		t.Fatalf("a live cast that starved after playing was not taken up again: %v", err)
	}
	if got := run.seen[1].Program.Start; got != 0 {
		t.Errorf("the live cast was taken up at %s, want its edge", got)
	}
}

func TestAPlayingCastIsNotRevisedForAFaultOfTheDevice(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	claimed := Outcome{
		Err:      &health.Fault{Kind: health.Unfetched, Revise: true, Vitals: observed},
		Evidence: Evidence{Reached: health.Playing, Verdict: health.Unfetched, Vitals: observed},
	}
	run := &scriptedRunner{outcomes: []Outcome{claimed, delivered}}

	if err := Cast(t.Context(), in, run, &fakeProgram{}); err == nil || len(run.seen) != 1 {
		t.Fatalf("Cast error = %v after %d attempts, want a refusal after 1", err, len(run.seen))
	}
}

func TestAFailureNobodyJudgedIsAbandonedRatherThanRetried(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	readErr := errors.New("upstream pull: exit status 1")
	// Classifies as copy-broke-upstream, whose recovery would apply, so only the gate refuses it.
	unjudged := Outcome{
		Err:      readErr,
		Evidence: Evidence{Reached: health.Reading, ReadErr: readErr, ReadExit: 1, Copied: media.Axes{Video: true}},
	}
	run := &scriptedRunner{outcomes: []Outcome{unjudged, delivered}}

	err := Cast(t.Context(), in, run, publishing(in.Candidates[0], source.Origin{Segmented: true}, source.Rendition{}))
	if f := mustFault(t, err); f.kind != copyBrokeUpstream || len(run.seen) != 1 {
		t.Fatalf("classified %s after %d attempts, want %s after 1", f.kind, len(run.seen), copyBrokeUpstream)
	}
}

func TestADeviceThatIsGoneIsNotRetried(t *testing.T) {
	head := link(t, "https://cdn.example/2160.m3u8")
	in := Intent{
		Turns:      unheard{},
		Candidates: []*source.Stream{head, link(t, "https://cdn.example/two.m3u8")},
		Deadline:   30 * time.Second,
	}
	origin := ladder(
		rung(t, "https://cdn.example/2160.m3u8", 6941000, 2160), rung(t, "https://cdn.example/720.m3u8", 1000000, 720),
	)
	gone := &media.Gone{Device: "Living Room", Err: errors.New("connect: no route to host")}
	// Unstarted with a play error is revisable, so only the empty playbook entry refuses it.
	away := Outcome{
		Err:      gone,
		Evidence: Evidence{Reached: health.Unstarted, PlayErr: gone, DeviceGone: gone, Vitals: observed},
	}
	run := &scriptedRunner{outcomes: []Outcome{away, delivered}}

	err := Cast(t.Context(), in, run, publishing(head, origin, origin.Renditions[0]))
	f := mustFault(t, err)
	if f.kind != deviceGone || len(run.seen) != 1 || len(f.tried) != 0 {
		t.Fatalf(
			"classified %s after %d attempts having tried %v, want %s after 1 with nothing tried", f.kind,
			len(run.seen), f.tried, deviceGone,
		)
	}
	if !errors.Is(err, gone.Err) {
		t.Error("the refusal does not unwrap to the device's own failure")
	}
}

func TestTheLedgerStopsAStrategyRepeatingAnAttempt(t *testing.T) {
	sameAgain := strategy{action: RelaxRead, apply: func(_ context.Context, c change) (Attempt, bool) {
		return c.attempt, true
	}}
	shipped := playbook
	playbook = map[kind][]strategy{sourceStalled: {sameAgain}}
	t.Cleanup(func() { playbook = shipped })

	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8"),
		Deadline:   30 * time.Second,
	}
	stalled := judged(health.Stalled, health.Reading, health.Vitals{})
	run := &scriptedRunner{outcomes: []Outcome{stalled, stalled, stalled}}

	if err := Cast(t.Context(), in, run, &fakeProgram{}); err == nil || len(run.seen) != 1 {
		t.Fatalf("Cast error = %v after %d attempts, want a refusal after 1", err, len(run.seen))
	}
}

func TestCastEndsWithTheCancellationRatherThanAFault(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	run := &scriptedRunner{outcomes: []Outcome{{
		Err:      context.Canceled,
		Evidence: Evidence{Reached: health.Reading, Cancelled: true, Verdict: health.Stalled},
	}, delivered}}

	err := Cast(ctx, in, run, &fakeProgram{})
	if _, isFault := errors.AsType[*fault](err); !errors.Is(err, context.Canceled) || isFault || len(run.seen) != 0 {
		t.Fatalf("Cast error = %v after %d attempts, want cancellation without starting an attempt", err, len(run.seen))
	}
}

func TestTheRefusalNamesWhatWasTried(t *testing.T) {
	sole := source.Origin{
		Renditions: []source.Rendition{rung(t, "https://cdn.example/2160.m3u8", 6941000, 2160)},
		Segmented:  true,
		Duration:   2*time.Hour + time.Minute + 55*time.Second,
	}
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/2160.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	run := &scriptedRunner{
		outcomes: []Outcome{
			judged(health.Dead, health.Reading, health.Vitals{}),
			judged(health.Dead, health.Reading, health.Vitals{}),
		},
	}
	prog := &fakeProgram{answers: map[string]published{
		"https://cdn.example/2160.m3u8":  {origin: sole, rung: sole.Renditions[0]},
		"https://other.example/two.m3u8": {origin: sole, rung: sole.Renditions[0]},
	}}

	err := Cast(t.Context(), in, run, prog)
	f := mustFault(t, err)
	asked := revised{action: switchCandidate.action, why: "the link delivered nothing"}
	if f.kind != unreachable || !slices.Equal(f.tried, []revised{asked}) || f.attempt.candidate != 1 {
		t.Errorf("refused %s on candidate %d having tried %v, want %s on candidate 1 having tried [%s]",
			f.kind, f.attempt.candidate, f.tried, unreachable, asked)
	}
	for _, want := range []string{"already tried: " + asked.String()} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not carry %q", err, want)
		}
	}
}

func broke(copied media.Axes) Outcome {
	dead := errors.New("upstream pull: exit status 183")
	measured := health.Vitals{Landed: 4 << 20, Samples: 12}
	return Outcome{
		Err: &health.Fault{Kind: health.Dead, Revise: true, Vitals: measured, Err: dead},
		Evidence: Evidence{
			Reached:  health.Reading,
			Verdict:  health.Dead,
			Vitals:   measured,
			ReadErr:  dead,
			ReadExit: 183,
			Copied:   copied,
		},
	}
}

// unheard is the Turns of a cast nobody follows.
type unheard struct{}

func (unheard) Attempting(int) {}

func (unheard) Revising(Action, string) {}

func (unheard) Parked(time.Duration) {}

func (unheard) Resumed() {}

// leftDevice makes no seek, tells left each time it is told to leave its stream, and parks at once.
type leftDevice struct{ left func() }

func (d leftDevice) Leave(context.Context) {
	if d.left != nil {
		d.left()
	}
}

func (leftDevice) Seek(context.Context, time.Duration) bool { return false }

func (leftDevice) ViewerHolds() bool { return false }

func (leftDevice) Park(context.Context) error { return nil }

// parkedDevice counts the times it was stopped, and refuses with refusal.
type parkedDevice struct {
	leftDevice
	refusal error
	parked  int
}

func (d *parkedDevice) Park(context.Context) error {
	if d.refusal == nil {
		d.parked++
	}
	return d.refusal
}

// asked has the loop take c, once an attempt is there to take it.
func asked(t *testing.T, h *Helm, c Command) error {
	t.Helper()
	for {
		if err := h.Ask(t.Context(), c); !errors.Is(err, ErrIdle) {
			return err
		}
		time.Sleep(time.Millisecond)
	}
}

// A resolver can finish after cancellation; recovery must not start another
// resolver or an attempt using a late successful result.
type cancellingResolver struct {
	cancel  context.CancelCauseFunc
	cause   error
	calls   int
	succeed bool
}

func (r *cancellingResolver) Resolve(
	ctx context.Context,
	s *source.Stream,
	chosen source.Rendition,
	ceiling media.Bitrate,
) (source.Resolution, error) {
	r.calls++
	r.cancel(r.cause)
	if r.succeed {
		return (&fakeProgram{}).Resolve(ctx, s, chosen, ceiling)
	}
	return source.Resolution{}, ctx.Err()
}

func TestCancellationDuringResolutionStartsNoFurtherWork(t *testing.T) {
	for _, success := range []bool{false, true} {
		ctx, cancel := context.WithCancelCause(t.Context())
		cause := errors.New("cast cancelled while resolving")
		resolver := &cancellingResolver{cancel: cancel, cause: cause, succeed: success}
		runner := &scriptedRunner{}
		err := Cast(
			ctx,
			Intent{
				Candidates: candidates(t, "https://example.test/a.mp4", "https://example.test/b.mp4"),
				Turns:      unheard{},
			},
			runner,
			resolver,
		)
		cancel(nil)
		if !errors.Is(err, cause) || resolver.calls != 1 || len(runner.seen) != 0 {
			t.Fatalf(
				"late success=%v error=%v resolutions=%d attempts=%d", success, err, resolver.calls, len(runner.seen),
			)
		}
	}
}

type runnerFunc func(context.Context, Attempt) Outcome

func (f runnerFunc) Run(ctx context.Context, a Attempt) Outcome { return f(ctx, a) }

func TestCancellationDoesNotEraseAnAttemptsCleanupFailure(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	cause, cleanup := errors.New("cast stopped"), errors.New("storage cleanup failed")
	calls := 0
	run := runnerFunc(func(context.Context, Attempt) Outcome {
		calls++
		cancel(cause)
		return Outcome{Err: &Interrupted{Cause: cause, Failure: cleanup}, Evidence: Evidence{Cancelled: true}}
	})
	err := Cast(
		ctx,
		Intent{Candidates: candidates(t, "https://cdn.example/one.mp4"), Turns: unheard{}},
		run,
		&fakeProgram{},
	)
	if calls != 1 || !errors.Is(err, cause) || !errors.Is(err, cleanup) {
		t.Fatalf("attempts=%d result=%v", calls, err)
	}
}

// outrankedAt is a cast that played well for the given media on a link another outranks.
func outrankedAt(played time.Duration) Outcome {
	vitals := health.DeviceStarved("the playing cast", media.Progress{Bytes: 1 << 20, Position: played}, 1<<20).Vitals
	fault := &health.Fault{Kind: health.Outranked, Subject: "the playing cast", Revise: true, Vitals: vitals}
	return Outcome{Err: fault, Evidence: Evidence{Reached: health.Playing, Verdict: health.Outranked, Vitals: vitals}}
}

func TestACastOnALowerRankedLinkIsAskedToClimbOnlyThere(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	run := &scriptedRunner{outcomes: []Outcome{judged(health.Dead, health.Opening, observed), delivered}}

	if err := Cast(t.Context(), in, run, &fakeProgram{}); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if run.seen[0].Climb != 0 {
		t.Errorf("the best ranked link plays with a climb of %s, want none", run.seen[0].Climb)
	}
	if run.seen[1].Climb != climbAfter {
		t.Errorf("a lower ranked link plays with a climb of %s, want %s", run.seen[1].Climb, climbAfter)
	}
}

func TestACastThatPlayedWellMovesBackToTheBetterLink(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	run := &scriptedRunner{
		outcomes: []Outcome{judged(health.Dead, health.Opening, observed), outrankedAt(700 * time.Second), delivered},
	}

	if err := Cast(t.Context(), in, run, &fakeProgram{}); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if len(run.seen) != 3 {
		t.Fatalf("ran %d attempts, want 3", len(run.seen))
	}
	back := run.seen[2]
	if back.Stream.URL.String() != in.Candidates[0].URL.String() {
		t.Errorf("third attempt plays %s, want the best ranked link", back.Stream.URL)
	}
	if back.Program.SelfFetchable() {
		t.Error("third attempt could be handed to a device, which would start it over")
	}
	if back.Climb != 0 {
		t.Errorf("the best ranked link plays with a climb of %s, want none", back.Climb)
	}
	if back.Program.Start != 700*time.Second {
		t.Errorf("third attempt starts at %s, want where the viewer got to", back.Program.Start)
	}
}

func TestAClimbThatFailsWalksDownToWhereTheCastWas(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	run := &scriptedRunner{
		outcomes: []Outcome{
			judged(health.Dead, health.Opening, observed),
			outrankedAt(700 * time.Second),
			judged(health.Dead, health.Opening, observed),
			delivered,
		},
	}

	if err := Cast(t.Context(), in, run, &fakeProgram{}); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if got := run.seen[3].Stream.URL.String(); got != in.Candidates[1].URL.String() {
		t.Errorf("fourth attempt plays %s, want the link the cast climbed from", got)
	}
	if got := run.seen[3].Climb; got != 2*climbAfter {
		t.Errorf("fourth attempt waits %s to climb again, want it doubled to %s", got, 2*climbAfter)
	}
	if got := run.seen[3].Program.Start; got != 700*time.Second {
		t.Errorf("fourth attempt starts at %s, want where the viewer got to, not the beginning", got)
	}
}

func TestAClimbWhoseBetterLinkFailsUnjudgedGoesBackToTheAttemptItLeft(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	unjudged := Outcome{Err: errors.New("the muxer exited"), Evidence: Evidence{Reached: health.Opening}}
	run := &scriptedRunner{outcomes: []Outcome{
		judged(health.Dead, health.Opening, observed),
		broke(media.Axes{Video: true}),
		outrankedAt(700 * time.Second),
		unjudged,
		delivered,
	}}

	if err := Cast(t.Context(), in, run, &fakeProgram{}); err != nil || len(run.seen) != 5 {
		t.Fatalf("Cast error = %v after %d attempts, want the fifth attempt to deliver", err, len(run.seen))
	}
	back := run.seen[4]
	if back.candidate != 1 || !back.Decode.Video {
		t.Errorf(
			"fifth attempt plays candidate %d decoding %s, want the link it climbed from on the terms it played on",
			back.candidate, back.Decode,
		)
	}
	if back.Program.Start != 700*time.Second {
		t.Errorf("fifth attempt starts at %s, want where the viewer got to", back.Program.Start)
	}
	if back.Climb != 2*climbAfter {
		t.Errorf("fifth attempt waits %s to climb again, want it doubled to %s", back.Climb, 2*climbAfter)
	}
}

func TestAClimbFromTheThirdLinkThatFailsGoesStraightBackToIt(t *testing.T) {
	in := Intent{
		Turns: unheard{},
		Candidates: candidates(
			t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8", "https://third.example/three.m3u8",
		),
		Deadline: 30 * time.Second,
	}
	failed := judged(health.Dead, health.Opening, observed)
	run := &scriptedRunner{outcomes: []Outcome{failed, failed, outrankedAt(700 * time.Second), failed, delivered}}

	if err := Cast(t.Context(), in, run, &fakeProgram{}); err != nil || len(run.seen) != 5 {
		t.Fatalf("Cast error = %v after %d attempts, want the fifth attempt to deliver", err, len(run.seen))
	}
	if got := run.seen[3].candidate; got != 0 {
		t.Fatalf("the climb went to candidate %d, want the best ranked link", got)
	}
	if got := run.seen[4]; got.candidate != 2 || got.Program.Start != 700*time.Second {
		t.Errorf(
			"fifth attempt plays candidate %d from %s, want candidate 2 from where the viewer got to", got.candidate,
			got.Program.Start,
		)
	}
}

func TestStartingAndResumingSkipLinksWithoutTheRequestedPosition(t *testing.T) {
	const at = 20 * time.Minute
	links := candidates(
		t, "https://cdn.example/first", "https://cdn.example/short", "https://cdn.example/live",
		"https://cdn.example/film",
	)
	resolver := &fakeProgram{answers: map[string]published{
		links[1].URL.String(): {origin: source.Origin{Duration: at}},
		links[2].URL.String(): {origin: source.Origin{Live: true}},
		links[3].URL.String(): {origin: source.Origin{Duration: time.Hour}},
	}}
	unavailable := judged(health.Dead, health.Opening, observed)
	for _, tt := range []struct {
		name     string
		start    time.Duration
		links    []*source.Stream
		outcomes []Outcome
	}{
		{"initial position", at, links[1:], []Outcome{delivered}},
		{"resuming", 0, links, []Outcome{starvedAt(at), unavailable, delivered}},
		{
			"climbing",
			0,
			[]*source.Stream{links[1], links[3], links[0]},
			[]Outcome{unavailable, unavailable, outrankedAt(at), delivered},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := Intent{Turns: unheard{}, Candidates: tt.links, Start: tt.start, Deadline: 30 * time.Second}
			run := &scriptedRunner{outcomes: tt.outcomes}
			if err := Cast(t.Context(), in, run, resolver); err != nil {
				t.Fatal(err)
			}
			if got := run.seen[len(run.seen)-1]; got.Stream != links[3] || got.Program.Start != at {
				t.Errorf("last attempt at %v on %v, want the film at %v", got.Program.Start, got.Stream.URL, at)
			}
		})
	}
}

func TestAResumeThatFailsBeforePlayingStillResumesOnTheNextLink(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	run := &scriptedRunner{
		outcomes: []Outcome{starvedAt(100 * time.Second), judged(health.Dead, health.Opening, observed), delivered},
	}

	if err := Cast(t.Context(), in, run, &fakeProgram{}); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if got := run.seen[2]; got.candidate != 1 || got.Program.Start != 100*time.Second {
		t.Errorf(
			"third attempt plays candidate %d from %s, want the next link from where the viewer got to", got.candidate,
			got.Program.Start,
		)
	}
}

func TestACastAskedToBeginLaterResumesFromThere(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
		Start:      time.Minute,
	}
	run := &scriptedRunner{outcomes: []Outcome{starvedAt(100 * time.Second), delivered}}

	if err := Cast(t.Context(), in, run, &fakeProgram{}); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if got := run.seen[0].Program.Start; got != time.Minute {
		t.Errorf("first attempt starts at %s, want the 1m asked", got)
	}
	if got := run.seen[1].Program.Start; got != 160*time.Second {
		t.Errorf("second attempt starts at %s, want the 1m asked and the 100s played", got)
	}
}

func TestALiveCastIsNotAskedToClimb(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	live := &fakeProgram{answers: map[string]published{
		in.Candidates[0].URL.String(): {origin: source.Origin{Segmented: true, Live: true}},
		in.Candidates[1].URL.String(): {origin: source.Origin{Segmented: true, Live: true}},
	}}
	run := &scriptedRunner{outcomes: []Outcome{judged(health.Dead, health.Opening, observed), delivered}}

	if err := Cast(t.Context(), in, run, live); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if got := run.seen[1].Climb; got != 0 {
		t.Errorf("a live cast on a lower ranked link plays with a climb of %s, want none", got)
	}
}

func TestACastWhoseBetterLinkCannotBeReadPlaysOn(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	broken := &fakeProgram{answers: map[string]published{in.Candidates[0].URL.String(): {err: errors.New("gone")}}}
	run := &scriptedRunner{outcomes: []Outcome{outrankedAt(700 * time.Second), delivered}}

	// The first link cannot be read, so the cast starts on the second and the climb has nowhere to go.
	if err := Cast(t.Context(), in, run, broken); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if len(run.seen) != 2 || run.seen[1].Stream.URL.String() != in.Candidates[1].URL.String() {
		t.Fatalf("ran %d attempts, want the cast to play on with the link it was on", len(run.seen))
	}
	if got := run.seen[1].Program.Start; got != 700*time.Second {
		t.Errorf("second attempt starts at %s, want where the viewer got to", got)
	}
	if got := run.seen[1].Climb; got != 0 {
		t.Errorf("the cast waits %s to climb again, want never: no better link could be read", got)
	}
}

// neverFetched is a cast whose device took the URL and never came for a byte of it.
func neverFetched() Outcome {
	fault := &health.Fault{Kind: health.Unfetched, Subject: "the playing cast"}
	return Outcome{Err: fault, Evidence: Evidence{Reached: health.Playing, Verdict: health.Unfetched}}
}

func TestAPlayingDeviceThatNeverFetchesTheSourceItselfEndsTheCast(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
	}
	run := &scriptedRunner{outcomes: []Outcome{neverFetched(), delivered}}
	if err := Cast(t.Context(), in, run, &fakeProgram{}); err == nil || len(run.seen) != 1 {
		t.Fatalf("Cast error = %v after %d attempts, want the cast to end with the first", err, len(run.seen))
	}
}

func TestACastResumesFromWhereItsPlaybackReallyBegan(t *testing.T) {
	in := Intent{
		Turns:      unheard{},
		Candidates: candidates(t, "https://cdn.example/one.m3u8", "https://other.example/two.m3u8"),
		Deadline:   30 * time.Second,
		Start:      time.Minute,
	}
	segmented := starvedAt(100 * time.Second)
	// A device handed whole segments began at the 56s one holding the minute asked for.
	segmented.Evidence.Began = 56 * time.Second
	run := &scriptedRunner{outcomes: []Outcome{segmented, delivered}}

	if err := Cast(t.Context(), in, run, &fakeProgram{}); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if got := run.seen[1].Program.Start; got != 156*time.Second {
		t.Errorf("second attempt starts at %s, want the 56s the playback began at and the 100s played", got)
	}
}

// A viewer tapping along the timeline sends seek after seek; each one alone would start the cast over and read the
// source again, so a run of them moves the cast once, to the last.
func TestARunOfSeeksMovesTheCastOnceToTheLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		head := link(t, "https://cdn.example/one.m3u8")
		helm := NewHelm(leftDevice{})
		in := Intent{Turns: unheard{}, Candidates: []*source.Stream{head}, Deadline: 30 * time.Second, Helm: helm}
		finish := make(chan struct{})
		var seen []Attempt
		run := runnerFunc(func(ctx context.Context, a Attempt) Outcome {
			seen = append(seen, a)
			select {
			case <-ctx.Done():
				return Outcome{Err: context.Cause(ctx), Evidence: Evidence{Reached: health.Playing, Cancelled: true}}
			case <-finish:
				return delivered
			}
		})
		cast := make(chan error, 1)
		go func() { cast <- Cast(t.Context(), in, run, publishing(head, ladder(), source.Rendition{})) }()

		for _, at := range []time.Duration{81 * time.Second, 102 * time.Second, 82 * time.Second, 162 * time.Second} {
			if err := asked(t, helm, SeekTo{At: at}); err != nil {
				t.Fatalf("seek to %s: %v", at, err)
			}
			time.Sleep(300 * time.Millisecond)
		}
		time.Sleep(2 * time.Second)
		close(finish)
		if err := <-cast; err != nil {
			t.Fatalf("cast: %v", err)
		}
		var starts []time.Duration
		for _, a := range seen {
			starts = append(starts, a.Program.Start)
		}
		if len(seen) != 2 || seen[1].Program.Start != 162*time.Second || seen[1].Try != 2 {
			t.Errorf("attempts started at %v, want the first and one from the last seek, 2m42s", starts)
		}
	})
}

func TestACommandWaitsForTheOneBeforeItAndIsIdleOnlyWithNoAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		helm := NewHelm(leftDevice{left: func() { time.Sleep(time.Second) }})
		run := runnerFunc(func(ctx context.Context, _ Attempt) Outcome {
			<-ctx.Done()
			return Outcome{Err: context.Cause(ctx)}
		})
		if err := helm.Ask(t.Context(), SeekTo{}); !errors.Is(err, ErrIdle) {
			t.Errorf("a command before any attempt: %v, want %v", err, ErrIdle)
		}
		done := make(chan *Attempt, 1)
		go func() {
			_, next, _ := steer(
				t.Context(),
				run,
				Attempt{Origin: source.Origin{Duration: time.Hour}},
				Intent{Turns: unheard{}, Helm: helm},
			)
			done <- next
		}()
		synctest.Wait()
		go func() { _ = helm.Ask(t.Context(), SeekTo{At: time.Minute}) }()
		synctest.Wait()
		if err := helm.Ask(t.Context(), SeekTo{At: 2 * time.Minute}); err != nil {
			t.Errorf("a command given while the device obeys another: %v", err)
		}
		if next := <-done; next == nil || next.Program.Start != 2*time.Minute {
			t.Errorf("next attempt %v, want one from 2m", next)
		}
		if err := helm.Ask(t.Context(), SeekTo{}); !errors.Is(err, ErrIdle) {
			t.Errorf("a command after the attempt: %v, want %v", err, ErrIdle)
		}
	})
}

func TestAParkedCastStartsNoAttemptUntilItIsResumed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		head := link(t, "https://cdn.example/one.m3u8")
		refused := errors.New("stop refused")
		device := &parkedDevice{refusal: refused}
		helm := NewHelm(device)
		in := Intent{Turns: unheard{}, Candidates: []*source.Stream{head}, Deadline: 30 * time.Second, Helm: helm}
		var seen []Attempt
		run := runnerFunc(func(ctx context.Context, a Attempt) Outcome {
			seen = append(seen, a)
			if len(seen) > 1 {
				return delivered
			}
			<-ctx.Done()
			return Outcome{Err: context.Cause(ctx), Evidence: Evidence{Reached: health.Playing, Cancelled: true}}
		})
		cast := make(chan error, 1)
		go func() { cast <- Cast(t.Context(), in, run, publishing(head, ladder(), source.Rendition{})) }()

		if err := asked(t, helm, Resume{}); !errors.Is(err, ErrNotParked) {
			t.Fatalf("resumed a cast that plays: %v", err)
		}
		if err := asked(t, helm, Park{At: time.Minute}); !errors.Is(err, refused) {
			t.Fatalf("parked despite failed stop: %v", err)
		}
		device.refusal = nil
		for _, step := range []Command{
			Park{At: 10 * time.Minute},
			Park{At: 11 * time.Minute},
			SeekTo{At: 12 * time.Minute},
		} {
			if err := asked(t, helm, step); err != nil {
				t.Fatalf("%#v: %v", step, err)
			}
			time.Sleep(time.Minute)
		}
		if len(seen) != 1 || device.parked != 1 {
			t.Fatalf(
				"ran %d attempts and stopped the device %d times while the cast was parked, want the one attempt and one stop",
				len(seen), device.parked,
			)
		}
		if err := asked(t, helm, Resume{}); err != nil {
			t.Fatal(err)
		}
		if err := <-cast; err != nil {
			t.Fatalf("cast: %v", err)
		}
		if len(seen) != 2 || seen[1].Program.Start != 12*time.Minute || seen[1].Try != 2 {
			t.Errorf(
				"ran %d attempts, the last from %s; want a second from where the held cast was moved, 12m", len(seen),
				seen[len(seen)-1].Program.Start,
			)
		}
	})
}

func TestSeekSettlementJoinsTheAttemptAndHonorsCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		release := make(chan struct{})
		run := runnerFunc(func(ctx context.Context, _ Attempt) Outcome {
			<-ctx.Done()
			<-release
			return Outcome{Err: context.Cause(ctx)}
		})
		helm := NewHelm(leftDevice{})
		done := make(chan *Attempt, 1)
		go func() {
			_, next, _ := steer(
				ctx,
				run,
				Attempt{Origin: source.Origin{Duration: time.Hour}},
				Intent{Turns: unheard{}, Helm: helm},
			)
			done <- next
		}()
		for _, step := range []struct {
			at   time.Duration
			want error
			wait time.Duration
		}{
			{time.Minute, nil, 2 * seekSettle},
			{2 * time.Minute, nil, 0},
			{time.Hour, ErrNoPosition, 0},
		} {
			if err := asked(t, helm, SeekTo{At: step.at}); !errors.Is(err, step.want) {
				t.Fatalf("seek to %v: got %v, want %v", step.at, err, step.want)
			}
			time.Sleep(step.wait)
		}
		cancel()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("returned before the previous attempt stopped")
		default:
		}
		start := time.Now()
		close(release)
		next := <-done
		if next == nil || next.Program.Start != 2*time.Minute || time.Since(start) != 0 {
			t.Fatalf("next attempt %v, waited %v after cancellation", next, time.Since(start))
		}
	})
}

func TestSeekPreservesIndependentCleanupFailures(t *testing.T) {
	cleanup, stopped := errors.New("storage close failed"), errors.New("cast stopped")
	for _, tc := range []struct {
		name     string
		failure  error
		stop     bool
		attempts int
	}{
		{"clean interruption", nil, false, 2},
		{"clean interruption followed by stop", nil, true, 1},
		{"failed cleanup", cleanup, false, 1},
		{"failed cleanup followed by stop", cleanup, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancelCause(t.Context())
				defer cancel(nil)
				head := link(t, "https://cdn.example/one.m3u8")
				helm := NewHelm(leftDevice{})
				in := Intent{
					Turns:      unheard{},
					Candidates: []*source.Stream{head},
					Deadline:   30 * time.Second,
					Helm:       helm,
				}
				calls := 0
				run := runnerFunc(func(ctx context.Context, _ Attempt) Outcome {
					calls++
					if calls > 1 {
						return delivered
					}
					<-ctx.Done()
					if tc.stop {
						cancel(stopped)
					}
					return Outcome{
						Err:      &Interrupted{Cause: context.Cause(ctx), Failure: tc.failure},
						Evidence: Evidence{Cancelled: true},
					}
				})
				done := make(chan error, 1)
				go func() { done <- Cast(ctx, in, run, publishing(head, ladder(), source.Rendition{})) }()
				if err := asked(t, helm, SeekTo{At: time.Minute}); err != nil {
					t.Fatal(err)
				}
				err := <-done
				if calls != tc.attempts || errors.Is(err, stopped) != tc.stop ||
					errors.Is(err, cleanup) != (tc.failure != nil) {
					t.Fatalf("got %d attempts, error %v", calls, err)
				}
				if tc.failure != nil {
					interrupted, ok := errors.AsType[*Interrupted](err)
					if !ok || !errors.Is(interrupted.Failure, cleanup) {
						t.Fatalf("lost interruption detail: %v", err)
					}
				} else if !tc.stop && err != nil {
					t.Fatalf("clean seek failed: %v", err)
				}
			})
		})
	}
}
