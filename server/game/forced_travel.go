package game

import "time"

// ForcedTravel follows the clipped segment while the client plays its jump arc.
// Build 103 9E9BFC initializes travel separately from the reaction outro.
type ForcedTravel struct {
	Origin, Destination Vec3
	StartedAt           time.Time
	Duration            time.Duration
}

func (e ForcedTravel) PositionAt(at time.Time) Vec3 {
	elapsed := at.Sub(e.StartedAt)
	if elapsed >= e.Duration || e.Duration <= 0 {
		return e.Destination
	}
	if elapsed <= 0 {
		return e.Origin
	}
	return e.Origin.Add(e.Destination.Sub(e.Origin).Scale(float32(elapsed) / float32(e.Duration)))
}
