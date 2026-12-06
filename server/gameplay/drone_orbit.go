package gameplay

import (
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// advanceNativeOrbit projects build 103 A2F2F0, not a walking path. The native
// actor initializes its direction on its first client update; our clock remains
// the semantic controller start, so transport/frame phase is not synchronized.
func (e *campaignDroneFollowStep) advanceNativeOrbit(
	session *zonenpc.Session, owner, drone zonenpc.Snapshot, at time.Time,
) error {
	interval := max(time.Duration(0), at.Sub(e.advancedAt))
	plan := drone.Plan
	plan.InvincitronRage = zonenpc.InvincitronRage{}
	seconds := interval.Seconds() * float64(1+zonenpc.EffectiveMovementSpeedBuffAt(plan, at))
	rage := drone.Plan.InvincitronRage
	// Retain the preceding modifier long enough to integrate its last fraction
	// even if the expiry callback cleared the live plan between orbit samples.
	if rage.ExpiresAt.IsZero() {
		rage = e.orbitRage
	}
	if rage.StartedAt == e.orbitRage.StartedAt {
		seconds += campaignOrbitRageSeconds(rage, e.advancedAt, at)
	} else {
		previousEnd := at
		if rage.StartedAt.Before(previousEnd) {
			previousEnd = rage.StartedAt
		}
		seconds += campaignOrbitRageSeconds(e.orbitRage, e.advancedAt, previousEnd)
		seconds += campaignOrbitRageSeconds(rage, e.advancedAt, at)
	}
	if !rage.ExpiresAt.IsZero() {
		e.orbitRage = rage
	}
	radius := e.orbitDefinition.Radius
	if radius == 0 {
		// A2F2F0 uses one for both the angular divisor and radial scale.
		radius = 1
	}
	angle := float64(e.orbitDefinition.Speed/radius) * seconds
	e.orbitDirection = campaignRotateOrbit(e.orbitDirection, owner.OrbitUp(), angle)
	e.advancedAt = at
	position := owner.Plan.Position.Add(e.orbitDirection.Scale(radius))
	position.Z += e.orbitDefinition.Height
	err := session.SetOrbit(e.objectID, position, e.orbitDirection)
	if err != nil {
		return fmt.Errorf("orbitPosition: %w", err)
	}
	return nil
}

func campaignOrbitRageSeconds(rage zonenpc.InvincitronRage, start, end time.Time) float64 {
	if rage.ExpiresAt.IsZero() || !end.After(start) {
		return 0
	}
	if rage.StartedAt.After(start) {
		start = rage.StartedAt
	}
	if rage.ExpiresAt.Before(end) {
		end = rage.ExpiresAt
	}
	return max(0, end.Sub(start).Seconds()) * float64(rage.MovementBuff)
}

// Rodrigues' rotation is the quaternion-vector operation used by 44BE50.
// Keep the vertical radial component and rotate about the owner's current up.
func campaignRotateOrbit(direction, up game.Vec3, angle float64) game.Vec3 {
	sine, cosine := math.Sincos(angle)
	s := float32(sine)
	c := float32(cosine)
	cross := game.Vec3{
		X: up.Y*direction.Z - up.Z*direction.Y,
		Y: up.Z*direction.X - up.X*direction.Z,
		Z: up.X*direction.Y - up.Y*direction.X,
	}
	dot := up.X*direction.X + up.Y*direction.Y + up.Z*direction.Z
	return direction.Scale(c).Add(cross.Scale(s)).Add(up.Scale(dot * (1 - c)))
}
