package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
)

// LifeTempestPetBurrow, chunk 130: immobilize, animate, wait two seconds,
// then MarkForDelete from Deactivate. Distance deletion is a separate branch.
const sageBurrowDuration = 2 * time.Second
const sageBurrowAnimation = "lifetempest_pet_burrow"

type sageBurrowStep struct {
	runtime gameplaySwitchRuntime
	zone    *zone.Zone
	actor   zonecompanion.Actor
}

func (e *sagePassivePoll) stopOwner(member *gameplayPeerSession) ([][]byte, error) {
	requests, err := e.run.Stop()
	member.sagePassive = nil
	member.sagePassiveSchedule = nil
	if err != nil {
		return nil, fmt.Errorf("sageStop: %w", err)
	}
	at := e.runtime.now()
	packets := make([][]byte, 0)
	for _, objectID := range e.burrowIDs {
		recallPackets, err := e.burrowPet(member, objectID, at)
		if err != nil {
			return packets, fmt.Errorf("sagePendingBurrow: %w", err)
		}
		packets = append(packets, recallPackets...)
	}
	e.burrowIDs = nil
	for _, req := range requests {
		recallPackets, err := e.burrowPet(member, req.ObjectID, at)
		if err != nil {
			return packets, fmt.Errorf("sageStopBurrow: %w", err)
		}
		packets = append(packets, recallPackets...)
	}
	return packets, nil
}

func (e *sagePassivePoll) burrowPet(member *gameplayPeerSession, objectID uint32, at time.Time) ([][]byte, error) {
	activation := member.sagePassiveActivations[objectID]
	if activation.Attack != nil {
		activation.Attack.Stop()
	}
	delete(member.sagePassiveActivations, objectID)
	delete(e.spawnReleases, objectID)
	actor, isFound := e.zone.Companion().Snapshot(objectID)
	if !isFound || actor.HitPoint <= 0 || actor.OwnerObjectID != e.ownerObjectID ||
		actor.UserID != e.userID || actor.PeerGeneration != e.generation {
		return nil, nil
	}
	stopPacket, err := raknet.MarshalApplication(raknet.ObjectPlayerMoveMessage{
		ObjectID: objectID, GoalFlags: 0x20,
	})
	if err != nil {
		return nil, fmt.Errorf("sageRecallStop: %w", err)
	}
	animation, err := raknet.MarshalApplication(raknet.SetAnimationStateMessage{
		ObjectID: objectID, State: util.HashID(sageBurrowAnimation),
		Timestamp: advanceHeroArrivalTimestamp(e.sourceTime, e.startedAt, at), Scale: 1,
	})
	if err != nil {
		return nil, fmt.Errorf("sageRecallAnimation: %w", err)
	}
	step := sageBurrowStep{runtime: e.runtime, zone: e.zone, actor: actor}
	cancel, err := e.runtime.npc.timer.Schedule(sageBurrowDuration, step.execute)
	if err != nil {
		return nil, fmt.Errorf("sageRecallTimer: %w", err)
	}
	if cancel == nil {
		return nil, fmt.Errorf("sageRecallCancel: unavailable")
	}
	err = e.zone.Companion().Recall(objectID, at, at.Add(sageBurrowDuration), sageBurrowAnimation)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("sageRecall: %w", err)
	}
	return [][]byte{stopPacket, animation}, nil
}

func (e sageBurrowStep) execute() {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	actor, isFound := e.zone.Companion().Snapshot(e.actor.ObjectID)
	if !isFound || actor.UserID != e.actor.UserID || actor.PeerGeneration != e.actor.PeerGeneration ||
		actor.OwnerObjectID != e.actor.OwnerObjectID || actor.AbilityAnimation != sageBurrowAnimation ||
		actor.HitPoint <= 0 || actor.DeathRevision != e.actor.DeathRevision {
		// A pet killed during its burrow now belongs to corpse cleanup. The
		// earlier recall timer must not delete it before its death animation,
		// then send a second deletion when the corpse lifetime ends.
		return
	}
	request := summonPassiveWorldRequest{ObjectID: actor.ObjectID, OwnerObjectID: actor.OwnerObjectID, IsDespawn: true}
	packets, activation, err := marshalSummonPassiveWorldRequest(request, raknet.Vector3{}, raknet.Vector3{})
	if err != nil {
		e.runtime.logger.Printf("RakNet Sage burrow deletion failed object=%d: %v", actor.ObjectID, err)
		return
	}
	if activation != nil {
		e.runtime.logger.Printf("RakNet Sage burrow deletion produced activation object=%d", actor.ObjectID)
		return
	}
	e.zone.Companion().Remove(actor.ObjectID)
	for sessionKey, member := range e.runtime.registry.sessions {
		if member.zone != e.zone || member.isRejoinPending || member.isZoneTerminal() {
			continue
		}
		member.cancelPetPlasmaBurn(actor.ObjectID)
		member.queueCampaignPackets(packets)
		e.runtime.registry.sessions[sessionKey] = member
	}
}
