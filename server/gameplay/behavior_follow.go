package gameplay

import (
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

// Follow is Merak's authored combat idle. The idle caller passes no desired
// distance, so after the approach he moves sideways and tries the target again.
func (e *campaignNPCBehaviorRun) followLocked(member *gameplayPeerSession,
	source zonenpc.Snapshot, now time.Time,
) ([][]byte, bool, error) {
	random := member.zone.NPCRandom()
	if random == nil {
		return nil, true, nil
	}
	if e.followTargetID == 0 {
		e.followTargetID = source.TargetObjectID
		e.isFollowMirrored = random.Float64() < 0.5
	}
	target, isFound := member.campaignNPCTarget(e.generation, e.followTargetID)
	if !isFound {
		return nil, true, nil
	}
	if now.Before(e.pauseUntil) {
		return nil, false, nil
	}
	npcSession := member.zone.NPCs()
	speed := source.Plan.NPCProfile.BaseCombatSpeed *
		max(0, 1+zonenpc.EffectiveMovementSpeedBuff(source.Plan)) *
		npcSession.SlowMovementScale(source.Plan.ObjectID, now)
	if speed <= 0 {
		return nil, true, nil
	}
	destination, stopDistance := target.Position, max(float32(0.01), source.Plan.ActorFootprintRadius()+target.ActorFootprintRadius)
	isSideStep := !e.followStepUntil.IsZero()
	if isSideStep {
		destination, stopDistance = e.destination, 0.5
		if !now.Before(e.followStepUntil) {
			return e.finishFollowStep(source, now, random.Float64())
		}
	}
	step, err := npcSession.AdvancePursuit(member.zone.Navigation(), source.Plan.ObjectID, destination,
		stopDistance, speed, source.NavigationRadius(), campaignNPCBehaviorTick, &e.route)
	if err != nil {
		return nil, false, fmt.Errorf("followAdvance: %w", err)
	}
	source.Plan.Position = step.Position
	if step.IsBlocked || step.IsInRange {
		if isSideStep {
			return e.finishFollowStep(source, now, random.Float64())
		}
		next, isProjected, projectErr := e.followSideDestination(member, source)
		if projectErr != nil {
			return nil, false, fmt.Errorf("followProject: %w", projectErr)
		}
		if !isProjected {
			return e.finishFollowStep(source, now, random.Float64())
		}
		e.destination = next
		e.route = zoneaction.PursuitRoute{}
		e.followStepUntil = now.Add(4 * time.Second)
		return nil, false, nil
	}
	if step.IsWaypointKnown {
		destination = step.Waypoint
	}
	e.isMoving = true
	isFacingCommitted := npcSession.CommitFacing(zonenpc.AttackPlan{
		SourceObjectID: source.Plan.ObjectID, TargetObjectID: target.ObjectID,
		ActionGeneration: source.ActionGeneration, SourcePosition: step.Position, TargetPosition: target.Position,
	})
	if !isFacingCommitted {
		return nil, true, nil
	}
	packets, err := npcraknet.BoundedStrafe(source.Plan.ObjectID, step.Position, destination,
		target.ObjectID, target.Position, stopDistance)
	if err != nil {
		return nil, false, fmt.Errorf("followMove: %w", err)
	}
	return packets, false, nil
}

func (e *campaignNPCBehaviorRun) followSideDestination(member *gameplayPeerSession,
	source zonenpc.Snapshot,
) (game.Vec3, bool, error) {
	random := member.zone.NPCRandom()
	if random.Float64() < float64(float32(0.1)) {
		e.isFollowMirrored = !e.isFollowMirrored
	}
	var offset game.Vec3
	if random.Float64() < float64(float32(0.8)) {
		distance := float32(4 + int(random.Float64()*4))
		if e.isFollowMirrored {
			distance = -distance
		}
		offset = game.Vec3{X: source.Facing.Y * distance, Y: -source.Facing.X * distance}
	} else {
		radius := float32(2 + int(random.Float64()*3))
		angle := random.Float64() * 2 * math.Pi
		offset = game.Vec3{X: radius * float32(math.Cos(angle)), Y: radius * float32(math.Sin(angle))}
	}
	destination, isProjected, err := zoneaction.NPCProjectPosition(member.zone.Navigation(),
		source.Plan.Position.Add(offset), source.NavigationRadius(), source.Navigation)
	if err != nil {
		return game.Vec3{}, false, fmt.Errorf("followSidePosition: %w", err)
	}
	return destination, isProjected, nil
}

func (e *campaignNPCBehaviorRun) finishFollowStep(source zonenpc.Snapshot, now time.Time, pauseRoll float64) ([][]byte, bool, error) {
	e.followStepUntil = time.Time{}
	e.route = zoneaction.PursuitRoute{}
	e.pauseUntil = now.Add(500*time.Millisecond + time.Duration(pauseRoll*float64(time.Second)))
	e.isMoving = false
	packets, err := npcraknet.StopAtPose(source.Plan.ObjectID, source.Plan.Position, source.Facing)
	if err != nil {
		return nil, false, fmt.Errorf("followStop: %w", err)
	}
	return packets, false, nil
}
