package npc

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

const (
	NashiraSplitWindup          = 1700 * time.Millisecond
	NashiraSplitRelease         = 3060 * time.Millisecond
	NashiraSplitSpeed           = float32(20)
	NashiraSplitShader          = "shadow_boss_duplicate_shader_effect.ServerEventDef"
	NashiraSplitWindupAnimation = "shadowboss_split_a"
	NashiraSplitSlideAnimation  = "shadowboss_split_b"
)

type nashiraSplitState struct {
	token                uint32
	animationAt          time.Time
	endsAt               time.Time
	destination          game.Vec3
	slideEndsAt          time.Time
	isPostSplit          bool
	isShaderActive       bool
	isAvoidanceSuspended bool
}

func (e Snapshot) IsNashiraSplitActive(at time.Time) bool {
	return e.nashiraSplit.token != 0 && at.Before(e.nashiraSplit.endsAt) && !e.IsDefeated
}

func (e Snapshot) IsNashiraSplitReady() bool {
	return e.isNashiraSplitReady
}

// MarkNashiraSplitReady latches the threshold crossing until ability selection.
func (e *Session) MarkNashiraSplitReady(objectID uint32) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated {
		return
	}
	actor.isNashiraSplitReady = true
	e.npcs[objectID] = actor
}

func (e Snapshot) NashiraSplitAnimation(at time.Time) (string, time.Duration, bool) {
	if !e.IsNashiraSplitActive(at) {
		return "", 0, false
	}
	name := NashiraSplitWindupAnimation
	if e.nashiraSplit.isPostSplit {
		name = NashiraSplitSlideAnimation
	}
	return name, max(time.Duration(0), at.Sub(e.nashiraSplit.animationAt)), true
}

func (e Snapshot) IsNashiraSplitShaderActive(at time.Time) bool {
	return e.IsNashiraSplitActive(at) && e.nashiraSplit.isShaderActive
}

func (e Snapshot) IsNashiraSplitShaderOwned(token uint32, at time.Time) bool {
	return e.nashiraSplit.token == token && e.IsNashiraSplitShaderActive(at)
}

func (e Snapshot) NashiraSplitSlide(at time.Time) (game.Vec3, bool) {
	return e.nashiraSplit.destination, e.IsNashiraSplitShaderActive(at) && at.Before(e.nashiraSplit.slideEndsAt) &&
		e.Plan.Position != e.nashiraSplit.destination
}

// BeginNashiraSplit takes over an action-selection generation to reserve the
// windup. The token comes from the zone's reserved first clone object ID.
func (e *Session) BeginNashiraSplit(objectID uint32, token uint32, actionGeneration uint64, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || actor.HitPoint <= 0 || !actor.IsPublished ||
		!IsNashiraNoun(actor.Plan.NounName) || actor.Plan.OwnerObjectID != 0 || token == 0 ||
		!actor.IsActionStarted || actor.ActionGeneration != actionGeneration ||
		!actor.isNashiraSplitReady || actor.IsNashiraSplitActive(at) {
		return false
	}
	actor.ActionGeneration++
	actor.IsActionStarted = false
	actor.ActionOwner = ActionOwner{}
	actor.isNashiraSplitReady = false
	actor.nashiraSplit = nashiraSplitState{token: token, animationAt: at, endsAt: at.Add(NashiraSplitWindup + NashiraSplitRelease)}
	e.npcs[objectID] = actor
	return true
}

func (e *Session) AdmitNashiraSplit(objectID uint32, token uint32, plans []SpawnPlan, targetObjectID uint32, at time.Time) ([]SpawnPlan, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || !actor.IsNashiraSplitActive(at) || actor.HitPoint <= 0 || actor.nashiraSplit.token != token ||
		actor.nashiraSplit.isPostSplit || actor.IsActionStarted {
		return nil, false, nil
	}
	plans, err := e.admit(plans, targetObjectID)
	if err != nil {
		return nil, false, fmt.Errorf("nashiraSplitAdmit: %w", err)
	}
	state := nashiraSplitState{token: token, animationAt: at, endsAt: at.Add(NashiraSplitRelease), isPostSplit: true}
	for _, plan := range plans {
		clone := e.npcs[plan.ObjectID]
		clone.nashiraSplit = state
		clone.IsFirstActionStarted = true // IgnoreFirstAggro on the duplicate.
		e.npcs[plan.ObjectID] = clone
	}
	actor.nashiraSplit = state
	actor.nashiraSplit.isAvoidanceSuspended = actor.IsNavigationCollisionEnabled
	actor.IsNavigationCollisionEnabled = false
	e.npcs[objectID] = actor
	return plans, true, nil
}

func (e *Session) StartNashiraSplitSlide(objectID uint32, token uint32, destination game.Vec3, endsAt time.Time) (Snapshot, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || actor.nashiraSplit.token != token || actor.IsActionStarted || !zonegeometry.IsFinite(destination) {
		return Snapshot{}, false
	}
	if actor.nashiraSplit.isAvoidanceSuspended {
		actor.IsNavigationCollisionEnabled = true
		actor.nashiraSplit.isAvoidanceSuspended = false
	}
	actor.nashiraSplit.isShaderActive = true
	actor.nashiraSplit.destination = destination
	actor.nashiraSplit.slideEndsAt = endsAt
	if destination != actor.Plan.Position {
		actor.Facing = directionTo(actor.Plan.Position, destination)
	}
	e.npcs[objectID] = actor
	return actor, true
}

func (e *Session) MoveNashiraSplitActor(objectID uint32, token uint32, position game.Vec3) (Snapshot, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || actor.nashiraSplit.token != token || actor.IsActionStarted || !zonegeometry.IsFinite(position) {
		return Snapshot{}, false
	}
	actor.Plan.Position = position
	actor.PositionRevision++
	e.npcs[objectID] = actor
	return actor, true
}

func (e *Session) FinishNashiraSplitActor(objectID uint32, token uint32) (Snapshot, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.nashiraSplit.token != token {
		return Snapshot{}, false
	}
	if actor.nashiraSplit.isAvoidanceSuspended {
		actor.IsNavigationCollisionEnabled = true
	}
	before := actor
	actor.nashiraSplit = nashiraSplitState{}
	e.npcs[objectID] = actor
	return before, true
}
