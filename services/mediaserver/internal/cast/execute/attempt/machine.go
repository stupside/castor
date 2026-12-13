// Package attempt defines the legal transitions of a playback attempt.
package attempt

import (
	"context"

	"github.com/stupside/castor/internal/machine"
)

// Event keeps this machine's events distinct at Go call sites.
type Event uint8

const (
	InspectionStarted Event = iota
	InspectionFinished
	ProductionStarted
	PresentationReady
	PlaybackRequested
	PlaybackStarted
	PlaybackEnded
	DeliverySettled
	HealthEnded
	DrainElapsed
	DeliverySought
	Cancelled
	Failed
	CleanupFinished
)

func (e Event) String() string {
	return [...]string{
		InspectionStarted:  "inspection-started",
		InspectionFinished: "inspection-finished",
		ProductionStarted:  "production-started",
		PresentationReady:  "presentation-ready",
		PlaybackRequested:  "playback-requested",
		PlaybackStarted:    "playback-started",
		PlaybackEnded:      "playback-ended",
		DeliverySettled:    "delivery-settled",
		HealthEnded:        "health-ended",
		DrainElapsed:       "drain-elapsed",
		DeliverySought:     "delivery-sought",
		Cancelled:          "cancelled",
		Failed:             "failed",
		CleanupFinished:    "cleanup-finished",
	}[e]
}

type State uint8

const (
	Preparing State = iota
	Inspecting
	Planning
	Producing
	Ready
	StartingPlayback
	PlayingBack
	// draining is a device that took the whole stream and plays out what it holds.
	Draining
	Stopping
	Finished
)

func (s State) String() string {
	return [...]string{
		Preparing:        "preparing",
		Inspecting:       "inspecting",
		Planning:         "planning",
		Producing:        "producing",
		Ready:            "ready",
		StartingPlayback: "starting-playback",
		PlayingBack:      "playing",
		Draining:         "draining",
		Stopping:         "stopping",
		Finished:         "finished",
	}[s]
}

// New constructs the transition graph for one playback attempt.
func New(after map[Event]func(context.Context)) *machine.Machine[State, Event] {
	active := []State{Preparing, Inspecting, Planning, Producing, Ready, StartingPlayback, PlayingBack, Draining}
	return machine.New("attempt", Preparing, []State{Finished}, []machine.Edge[State, Event]{
		{On: InspectionStarted, From: []State{Preparing}, To: Inspecting},
		{On: InspectionFinished, From: []State{Inspecting}, To: Planning},
		{On: ProductionStarted, From: []State{Planning}, To: Producing},
		{On: PresentationReady, From: []State{Planning, Producing}, To: Ready},
		{On: PlaybackRequested, From: []State{Ready}, To: StartingPlayback},
		{On: PlaybackStarted, From: []State{StartingPlayback}, To: PlayingBack},
		{On: PlaybackEnded, From: []State{PlayingBack, Draining}, To: Stopping},
		{On: DeliverySettled, From: []State{PlayingBack}, To: Draining},
		{On: HealthEnded, From: []State{PlayingBack}, To: Stopping},
		{On: DrainElapsed, From: []State{Draining}, To: Stopping},
		{On: DeliverySought, From: []State{PlayingBack, Draining}, To: PlayingBack},
		{On: Cancelled, From: active, To: Stopping},
		{On: Failed, From: active, To: Stopping},
		{On: CleanupFinished, From: []State{Stopping}, To: Finished},
	}, after)
}
