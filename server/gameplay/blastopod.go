package gameplay

import (
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const blastopodSetupHit = time.Second
const blastopodSetupRelease = 1600 * time.Millisecond
const blastopodPackRelease = 860 * time.Millisecond
const blastopodRecheck = 100 * time.Millisecond
const blastopodAttackDistance = 20

type blastopodPositionStep struct {
	selection campaignNPCFirstActionStep
}

func (e blastopodPositionStep) resume(timestamp uint64) ([][]byte, error) {
	runtime := e.selection.runtime
	runtime.registry.mutex.RLock()
	member, isFound := runtime.registry.sessions[e.selection.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.selection.generation, e.selection.objectID, e.selection.actionGeneration)
	runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	packets, err := runtime.produceZelemShot(e.selection.packet, e.selection.sessionKey,
		e.selection.generation, e.selection.objectID, timestamp)
	if err != nil {
		return nil, fmt.Errorf("blastopodResume: %w", err)
	}
	return packets, nil
}

func (e blastopodPositionStep) produce() ([][]byte, error) {
	packets, err := e.resume(e.selection.timestamp)
	if err != nil {
		return nil, fmt.Errorf("blastopodPositionNext: %w", err)
	}
	return packets, nil
}

func blastopodFacingWithin(source zonenpc.Snapshot, target game.Vec3, angle float32) bool {
	delta := target.Sub(source.Plan.Position)
	distance := math.Hypot(float64(delta.X), float64(delta.Y))
	facingLength := math.Hypot(float64(source.Facing.X), float64(source.Facing.Y))
	if distance == 0 {
		return true
	}
	if facingLength == 0 {
		return false
	}
	dot := float64(delta.X*source.Facing.X+delta.Y*source.Facing.Y) / (distance * facingLength)
	return dot >= math.Cos(float64(angle)*math.Pi/180)
}

func blastopodStanceAngle(plan zonenpc.SpawnPlan) float32 {
	rank := zonenpc.EffectiveNPCRank(plan)
	return [...]float32{20, 30, 40}[min(max(rank, 1), 3)-1]
}

// The 25-degree phase gate can require turning even while the current
// position ability's wider ranked stance remains valid.
func (e blastopodPositionStep) position(member gameplayPeerSession, source zonenpc.Snapshot, target zone.NPCTarget,
	profile zonenpc.ActionProfile, isInRange, isClear bool) ([][]byte, error) {
	stanceAngle := blastopodStanceAngle(source.Plan)
	isWithinStance := isInRange && isClear && blastopodFacingWithin(source, target.Position, stanceAngle)
	if source.IsBlastopodDeployed && !isWithinStance {
		packets, err := e.pack()
		if err != nil {
			return nil, fmt.Errorf("blastopodPack: %w", err)
		}
		return packets, nil
	}
	if !isInRange || !isClear {
		profile.Range = blastopodAttackDistance
		if !isClear {
			profile.Range = blockedPositionRange
		}
		action, err := campaignNPCActionWithProfile(source.Plan, target.ObjectID, target.Position, profile, target.ActorFootprintRadius)
		if err != nil {
			return nil, fmt.Errorf("blastopodPursuitPlan: %w", err)
		}
		if !action.IsPursuitNeeded {
			err = e.retry(blastopodRecheck)
			if err != nil {
				return nil, fmt.Errorf("blastopodPursuitWait: %w", err)
			}
			return nil, nil
		}
		packets, err := npcraknet.Pursuit(action)
		if err != nil {
			return nil, fmt.Errorf("blastopodMove: %w", err)
		}
		err = e.selection.runtime.pursuit.schedule(e.selection.packet, e.selection.sessionKey, e.selection.generation,
			e.selection.objectID, e.selection.timestamp, action.TargetPosition, action.Profile, e.resume)
		if err != nil {
			return nil, fmt.Errorf("blastopodPursuit: %w", err)
		}
		return packets, nil
	}
	if !blastopodFacingWithin(source, target.Position, min(stanceAngle, 25)) {
		// The bolt itself never turns the actor. The position script turns it on
		// its own (TurnToFaceTargetObject), so the turn must not inherit the
		// facing policy of the bolt, or the actor waits for a turn that never comes.
		plan := zonenpc.AttackPlan{SourceObjectID: e.selection.objectID, TargetObjectID: target.ObjectID,
			ActionGeneration: e.selection.actionGeneration, SourcePosition: source.Plan.Position, TargetPosition: target.Position}
		packets, err := npcraknet.FaceTarget(plan, false)
		if err != nil {
			return nil, fmt.Errorf("blastopodTurn: %w", err)
		}
		if !member.zone.NPCs().CommitFacing(plan) {
			return nil, nil
		}
		err = e.retry(blastopodRecheck)
		if err != nil {
			return nil, fmt.Errorf("blastopodTurnWait: %w", err)
		}
		return packets, nil
	}
	if !source.IsBlastopodDeployed {
		return e.animate(source, "ctd_minn_tc_x4_attack1_intro", blastopodSetupRelease)
	}
	err := e.retry(blastopodRecheck)
	if err != nil {
		return nil, fmt.Errorf("blastopodCooldown: %w", err)
	}
	return nil, nil
}

func (e blastopodPositionStep) retry(delay time.Duration) error {
	e.selection.timestamp += uint64(delay / time.Millisecond)
	err := scheduleNPCProducer(e.selection.runtime.registry, e.selection.packet, delay, e.produce)
	if err != nil {
		return fmt.Errorf("blastopodRetry: %w", err)
	}
	return nil
}

func (e blastopodPositionStep) animate(source zonenpc.Snapshot, animationName string, releaseDelay time.Duration) ([][]byte, error) {
	packets, err := npcraknet.StopAtPose(e.selection.objectID, source.Plan.Position, source.Facing)
	if err != nil {
		return nil, fmt.Errorf("blastopodStop: %w", err)
	}
	animation, err := npcraknet.AnimationState(e.selection.objectID, animationName, e.selection.timestamp)
	if err != nil {
		return nil, fmt.Errorf("blastopodAnimation: %w", err)
	}
	release := e
	release.selection.timestamp += uint64(releaseDelay / time.Millisecond)
	var producers []raknet.ScheduledPacketProducer
	if releaseDelay == blastopodSetupRelease {
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: blastopodSetupHit, Produce: e.deploy})
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: releaseDelay, Produce: release.finishSetup})
	} else {
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: releaseDelay, Produce: release.produce})
	}
	cancel, err := scheduleNPCProducers(e.selection.runtime.registry, e.selection.packet, producers)
	if err != nil {
		return nil, fmt.Errorf("blastopodTimeline: %w", err)
	}
	if cancel == nil {
		return nil, fmt.Errorf("blastopod timeline cancellation unavailable")
	}
	return append(packets, animation), nil
}

func (e blastopodPositionStep) deploy() ([][]byte, error) {
	runtime := e.selection.runtime
	runtime.registry.mutex.Lock()
	defer runtime.registry.mutex.Unlock()
	member, isFound := runtime.registry.sessions[e.selection.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.selection.generation, e.selection.objectID, e.selection.actionGeneration) ||
		!member.isCampaignNPCActionActiveAt(e.selection.generation, e.selection.objectID, runtime.now()) {
		return nil, nil
	}
	timestamp := e.selection.timestamp + uint64(blastopodSetupHit/time.Millisecond)
	packet, err := npcraknet.BlastopodStance(e.selection.objectID, timestamp, true)
	if err != nil {
		return nil, fmt.Errorf("blastopodDeployStance: %w", err)
	}
	if !member.zone.NPCs().SetBlastopodDeployed(e.selection.objectID, e.selection.actionGeneration, true) {
		return nil, nil
	}
	return [][]byte{packet}, nil
}

func (e blastopodPositionStep) pack() ([][]byte, error) {
	runtime := e.selection.runtime
	runtime.registry.mutex.Lock()
	defer runtime.registry.mutex.Unlock()
	member, isFound := runtime.registry.sessions[e.selection.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.selection.generation, e.selection.objectID, e.selection.actionGeneration) {
		return nil, nil
	}
	current, isCurrentFound := member.zone.NPCs().NPC(e.selection.objectID)
	if !isCurrentFound || !current.IsActionStarted || !current.IsBlastopodDeployed {
		return nil, nil
	}
	stance, err := npcraknet.BlastopodStance(e.selection.objectID, e.selection.timestamp, false)
	if err != nil {
		return nil, fmt.Errorf("blastopodPackStance: %w", err)
	}
	packets, err := e.animate(current, "ctd_minn_tc_x4_attack1_end", blastopodPackRelease)
	if err != nil {
		return nil, fmt.Errorf("blastopodPackAnimate: %w", err)
	}
	if !member.zone.NPCs().SetBlastopodDeployed(e.selection.objectID, e.selection.actionGeneration, false) {
		return nil, nil
	}
	return append([][]byte{stance}, packets...), nil
}

func (e blastopodPositionStep) finishSetup() ([][]byte, error) {
	runtime := e.selection.runtime
	runtime.registry.mutex.RLock()
	member, isFound := runtime.registry.sessions[e.selection.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.selection.generation, e.selection.objectID, e.selection.actionGeneration) {
		runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	actor, isActorFound := member.zone.NPCs().NPC(e.selection.objectID)
	runtime.registry.mutex.RUnlock()
	var packets [][]byte
	if isActorFound && !actor.IsDefeated && actor.IsBlastopodDeployed {
		animation, err := npcraknet.AnimationState(e.selection.objectID, zonenpc.BlastopodStanceIdleAnimation, e.selection.timestamp)
		if err != nil {
			return nil, fmt.Errorf("blastopodIdle: %w", err)
		}
		packets = append(packets, animation)
	}
	nextPackets, err := e.produce()
	if err != nil {
		return nil, fmt.Errorf("blastopodSetupNext: %w", err)
	}
	return append(packets, nextPackets...), nil
}
