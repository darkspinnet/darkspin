package companion

import (
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
)

type Orbit struct {
	Height, Radius, Speed float32
	Direction             game.Vec3
	UpdatedAt             time.Time
}

// OrbitPosition projects the build 103 mode 5 radial vector without advancing the actor.
func (e Actor) OrbitPosition(owner game.Vec3, at time.Time) game.Vec3 {
	e.advanceOrbit(owner, at)
	return e.Position
}

func (e *Actor) advanceOrbit(owner game.Vec3, at time.Time) {
	orbit := &e.Orbit
	if orbit.Radius <= 0 || at.Before(orbit.UpdatedAt) {
		return
	}
	angle := at.Sub(orbit.UpdatedAt).Seconds() * float64(orbit.Speed*movementScale(*e)/orbit.Radius)
	sine, cosine := math.Sincos(angle)
	x, y := orbit.Direction.X, orbit.Direction.Y
	orbit.Direction = game.Vec3{X: x*float32(cosine) - y*float32(sine), Y: x*float32(sine) + y*float32(cosine)}
	orbit.UpdatedAt = at
	e.Position = owner.Add(orbit.Direction.Scale(orbit.Radius))
	e.Position.Z += orbit.Height
}

// AdvanceOrbit samples the owner independently of walking routes and attack holds.
func (e *Session) AdvanceOrbit(id uint32, ownerID uint32, owner game.Vec3, at time.Time) (Actor, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[id]
	if !isFound || actor.OwnerObjectID != ownerID || actor.HitPoint <= 0 || actor.Orbit.Radius <= 0 {
		return Actor{}, false
	}
	actor = e.refreshMovementModifiersLocked(actor, at)
	actor.advanceOrbit(owner, at)
	e.actors[id] = actor
	return actor, true
}
