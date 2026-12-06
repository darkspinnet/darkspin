package npc

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

// SetOrbit retains the mode-5 radial direction with its authoritative position.
// The direction includes its vertical component; removing it changes the orbit.
func (e *Session) SetOrbit(objectID uint32, position, direction game.Vec3) error {
	if e == nil || objectID == 0 || !zonegeometry.IsFinite(position) ||
		!zonegeometry.IsFinite(direction) || direction.Length() <= 0 {
		return errors.New("npc orbit invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || actor.Plan.OwnerObjectID == 0 {
		return fmt.Errorf("orbitActor: missing %d", objectID)
	}
	actor.Plan.Position = position
	actor.OrbitDirection = direction
	actor.Plan.ActionProfile.IsNativeOrbitControlled = true
	actor.PositionRevision++
	e.npcs[objectID] = actor
	return nil
}

// OrbitUp follows the installed owner's physical orientation, independently
// of the 3D direction retained for targeting.
func (e Snapshot) OrbitUp() game.Vec3 {
	if e.Plan.NPCProfile.NativeNavigationMode == game.NativeNavigationGround {
		// Build 103 9EA1A0 writes the +704 mover's actor quaternion with
		// X=Y=0 (1404323..1404339). Ground movement preserves yaw only;
		// pitching toward a target must not tilt an owned mode-5 orbit.
		return game.Vec3{Z: 1}
	}
	// Non-ground owners retain the existing 5389B0 Euler convention.
	rotation := e.FacingSpawnPlan().Rotation
	sx, cx := math.Sincos(float64(rotation.X) * math.Pi / 360)
	sy, cy := math.Sincos(float64(rotation.Y) * math.Pi / 360)
	sz, cz := math.Sincos(float64(rotation.Z) * math.Pi / 360)
	x := cz*sx*cy - sz*cx*sy
	y := sz*sx*cy + cz*cx*sy
	z := sz*cx*cy - cz*sx*sy
	w := sz*sx*sy + cz*cx*cy
	return game.Vec3{X: float32(2 * (x*z + w*y)),
		Y: float32(2 * (y*z - w*x)), Z: float32(1 - 2*(x*x+y*y))}
}
