package gameplay

import (
	"errors"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const campaignHopperMaxJumpDistance = float32(15)
const campaignHopperFlightStep = 50 * time.Millisecond

func (e campaignLeapSchedule) launchJump(
	enemy zonenpc.Snapshot, targetPosition game.Vec3, animationPacket []byte,
) ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	e.runtime.registry.mutex.RUnlock()
	if !isFound || peerSession.zone == nil {
		return nil, nil
	}
	forward := targetPosition.Sub(enemy.Plan.Position)
	if forward.Length() <= 0 {
		forward = game.Vec3{X: enemy.Facing.X, Y: enemy.Facing.Y}
	}
	if forward.Length() <= 0 {
		forward = game.Vec3{X: 1}
	}
	forward = forward.Scale(1 / forward.Length())
	direction := forward
	jumpDistance := e.hopperDistance
	desired := enemy.Plan.Position.Add(forward.Scale(e.hopperDistance))
	if e.plan.Profile.AbilityName == "NomadBioSpecialTwoJumpAttack" {
		// Build 103 chunk 611 samples the ground target once after the intro.
		desired = targetPosition
	} else if e.isHopperRetreat {
		random := peerSession.zone.NPCRandom()
		if random == nil {
			return e.fail("npcJumpRandom", errors.New("npc random unavailable"))
		}
		angle := random.Float64()*2 - 1
		jumpDistance = campaignHopperMaxJumpDistance * (0.3 + 0.4*float32(random.Float64()))
		sine, cosine := math.Sincos(angle)
		rotated := game.Vec3{
			X: -forward.X*float32(cosine) + forward.Y*float32(sine),
			Y: -forward.X*float32(sine) - forward.Y*float32(cosine),
			Z: -forward.Z,
		}
		direction = rotated
		desired = enemy.Plan.Position.Add(rotated.Scale(jumpDistance))
	}
	destination := desired
	isReachable := true
	var err error
	mesh := peerSession.zone.Navigation()
	if mesh != nil {
		// JumpInDirection is airborne travel, not a straight walking corridor.
		// A bend in the ground path must not cancel an otherwise valid landing.
		destination, isReachable, err = zoneaction.NPCProjectPosition(
			mesh, desired, enemy.NavigationRadius(), enemy.Navigation,
		)
	}
	if err != nil {
		return e.fail("npcJumpDestination", err)
	}
	landing := e
	landing.origin = enemy.Plan.Position
	landing.destination = enemy.Plan.Position
	landing.flightDuration = 0
	packets := [][]byte{animationPacket}
	travelDistance := destination.Sub(enemy.Plan.Position).Length()
	if isReachable && travelDistance > 0.1 {
		landing.jumpHeight = 4
		landing.jumpWidth = jumpDistance * 0.5
		if e.plan.Profile.AbilityName == "NomadBioSpecialTwoJumpAttack" {
			landing.jumpHeight = 3
			landing.jumpWidth = 4
		}
		jumpPacket, jumpErr := npcraknet.Jump(
			e.objectID, destination, direction, e.plan.Profile.ForcedMovementSpeed, landing.jumpHeight, landing.jumpWidth,
		)
		if jumpErr != nil {
			return e.fail("npcJumpMarshal", jumpErr)
		}
		landing.destination = destination
		landing.isJumped = true
		// Native jump travel advances by speed * frame delta; animation timing
		// is independent of WaitForJumpComplete.
		landing.flightDuration = time.Duration(
			float64(travelDistance) / float64(e.plan.Profile.ForcedMovementSpeed) * float64(time.Second),
		)
		packets = append(packets, jumpPacket)
	}
	producers := make([]raknet.ScheduledPacketProducer, 0, 14)
	if landing.isJumped {
		for elapsed := campaignHopperFlightStep; elapsed < landing.flightDuration; elapsed += campaignHopperFlightStep {
			step := landing
			step.flightElapsed = elapsed
			producers = append(producers, raknet.ScheduledPacketProducer{
				Delay: elapsed, Produce: step.advanceJumpFlight,
			})
		}
	}
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay: landing.flightDuration, Produce: landing.landJump,
	})
	cancel, scheduleErr := scheduleNPCProducers(e.runtime.registry, e.packet, producers)
	if scheduleErr == nil && cancel == nil {
		scheduleErr = errors.New("nil cancellation")
	}
	if scheduleErr != nil {
		return e.fail("npcJumpSchedule", scheduleErr)
	}
	return packets, nil
}

func (e campaignLeapSchedule) advanceJumpFlight() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.actionGeneration,
	)
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	source, isSourceFound := peerSession.zone.NPCs().NPC(e.objectID)
	if !isSourceFound || source.ActionGeneration != e.actionGeneration {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	travelDistance := e.destination.Sub(e.origin).Length()
	traveled := min(travelDistance,
		e.plan.Profile.ForcedMovementSpeed*float32(e.flightElapsed.Seconds()))
	fraction := traveled / travelDistance
	position := e.origin.Add(e.destination.Sub(e.origin).Scale(fraction))
	position.Z += jumpFlightHeight(travelDistance, e.jumpWidth, e.jumpHeight, traveled)
	err := peerSession.zone.NPCs().SetPosition(e.objectID, position)
	e.runtime.registry.mutex.Unlock()
	if err != nil {
		return e.fail("npcFlightPosition", err)
	}
	return nil, nil
}

// Build 103 sub_A145E0 caps the jump arc at the authored peak.
func jumpFlightHeight(travelDistance, width, maxHeight, traveled float32) float32 {
	if travelDistance <= 0 || width <= 0 {
		return 0
	}
	half := travelDistance * 0.5
	arcWidth := min(width, half)
	peak := max(float32(2), maxHeight*arcWidth/width)
	denominator := half*half - (half-arcWidth)*(half-arcWidth)
	if denominator <= 0.001 {
		denominator = half * half
	}
	curvature := peak / denominator
	fromMiddle := traveled - half
	height := curvature * (half*half - fromMiddle*fromMiddle)
	return max(float32(0), min(peak, height))
}
