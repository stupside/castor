package viewer

import (
	"errors"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/stupside/castor/e2e/receiver"
	"github.com/stupside/castor/e2e/strategy"
)

// Seeks builds a viewer who jumps to another position a while into playback: `seeks: {after: 8s, to: 30s}`.
type Seeks struct{}

func (Seeks) Name() string { return "seeks" }

func (Seeks) Build(settings yaml.Node) (receiver.Viewer, error) {
	var in struct {
		After time.Duration `yaml:"after"`
		To    time.Duration `yaml:"to"`
	}
	if err := strategy.Decode(settings, &in); err != nil {
		return nil, err
	}
	if in.After <= 0 || in.To <= 0 {
		return nil, errors.New("seeks: want positive durations such as {after: 8s, to: 30s}")
	}
	return jumper{after: in.After, to: in.To}, nil
}

type jumper struct {
	receiver.ToTheEnd
	after, to time.Duration
}

var _ receiver.Jumper = jumper{}

func (jumper) Name() string { return "seeks" }

func (j jumper) Seeks() (after, to time.Duration) { return j.after, j.to }
