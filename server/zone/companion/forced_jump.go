package companion

import (
	"errors"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
)

func (e Actor) isForcedJumpActive(at time.Time) bool {
	return at.Before(e.forcedJumpUntil)
}

func (e *Actor) clearForcedJump() {
	e.forcedTravel = nil
	e.forcedJumpUntil = time.Time{}
	e.forcedJumpRevision = 0
}

func (e *Session) BeginForcedJump(objectID uint32, travel game.ForcedTravel, outro time.Duration) (uint64, error) {
	if e == nil || objectID == 0 || !isFinitePosition(travel.Destination) || !isFinitePosition(travel.Origin) || travel.Duration < 0 {
		return 0, errors.New("companion jump invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound || actor.HitPoint <= 0 {
		return 0, errors.New("companion jumper unavailable")
	}
	actor.Position = travel.Destination
	actor.forcedTravel = &travel
	actor.clearPursuit()
	actor.clearFollow()
	actor.TargetObjectID = 0
	actor.AttackReleaseEnd = time.Time{}
	actor.FollowRevision = e.nextFollowRevision()
	actor.forcedJumpRevision = actor.FollowRevision
	actor.forcedJumpUntil = travel.StartedAt.Add(travel.Duration + outro)
	e.actors[objectID] = actor
	return actor.forcedJumpRevision, nil
}

func (e *Session) IsCurrentForcedJump(objectID uint32, revision uint64) bool {
	if e == nil || revision == 0 {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	actor, isFound := e.actors[objectID]
	return isFound && actor.HitPoint > 0 && actor.forcedJumpRevision == revision &&
		actor.TargetObjectID == 0 && actor.PursuitObjectID == 0 && !actor.IsFollowing
}
