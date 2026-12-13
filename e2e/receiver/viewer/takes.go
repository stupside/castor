// Package viewer defines how a receiver consumes media over time.
package viewer

import (
	"fmt"
	"io"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/stupside/castor/e2e/receiver"
	"github.com/stupside/castor/e2e/strategy"
)

// Takes builds a viewer whose link is capped for a while: `takes: {rate: 2M, burst: 32M, for: 25s}`.
type Takes struct{}

func (Takes) Name() string { return "takes" }

func (Takes) Build(settings yaml.Node) (receiver.Viewer, error) {
	var in struct {
		Rate  string        `yaml:"rate"`
		Burst string        `yaml:"burst"`
		For   time.Duration `yaml:"for"`
	}
	if err := strategy.Decode(settings, &in); err != nil {
		return nil, err
	}
	rate, err := strategy.Rate(in.Rate)
	if err != nil {
		return nil, fmt.Errorf("takes.rate: %w", err)
	}
	burst, err := strategy.Rate(in.Burst)
	if err != nil {
		return nil, fmt.Errorf("takes.burst: %w", err)
	}
	if in.For <= 0 {
		return nil, fmt.Errorf("takes.for: want a positive duration such as 40s")
	}
	return limited{rate: rate, burst: burst / 8, lasts: in.For}, nil
}

type limited struct {
	receiver.ToTheEnd
	// rate is bits a second; burst is the bytes taken before it applies; lasts is how long the link stays so.
	rate, burst int
	lasts       time.Duration
}

func (limited) Name() string { return "takes" }

func (l limited) Pace(r io.Reader) io.Reader {
	return &paced{
		source:  r,
		rate:    int64(l.rate),
		charged: -int64(l.burst),
		window:  l.lasts,
	}
}

// paced limits the average bitrate after a burst. A zero window lasts until EOF.
type paced struct {
	source  io.Reader
	start   time.Time
	window  time.Duration
	rate    int64 // bits per second
	charged int64 // bytes counted against the limit, initially negative for a burst
}

func (p *paced) Read(b []byte) (int, error) {
	n, err := p.source.Read(b[:min(len(b), 16<<10)])
	if p.start.IsZero() {
		p.start = time.Now()
	}

	p.charged += int64(n)
	if p.charged <= 0 {
		return n, err
	}

	due := time.Duration(p.charged) * 8 * time.Second / time.Duration(p.rate)
	if p.window > 0 {
		due = min(due, p.window)
	}
	time.Sleep(due - time.Since(p.start))
	return n, err
}
