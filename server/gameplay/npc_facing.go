package gameplay

import (
	"fmt"
	"time"

	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

func (e campaignNPCActionRuntime) startNPCAttack(
	sessionKey string, generation uint64, plan zonenpc.AttackPlan, timestamp uint64,
) ([][]byte, error) {
	e.registry.mutex.RLock()
	defer e.registry.mutex.RUnlock()
	peerSession, isFound := e.registry.sessions[sessionKey]
	if !isFound || peerSession.generation != generation || peerSession.zone == nil ||
		peerSession.isZoneTerminal() {
		return nil, nil
	}
	if !peerSession.isCampaignNPCSourceGenerationActive(
		generation, plan.SourceObjectID, plan.ActionGeneration,
	) {
		return nil, nil
	}
	packets, err := marshalNPCAttack(peerSession.zone.NPCs(), plan, timestamp)
	if err != nil {
		return nil, fmt.Errorf("npcAttackFacing: %w", err)
	}
	return packets, nil
}

// Callers already holding the peer lock use this same operation directly.
func marshalNPCAttack(
	npcSession *zonenpc.Session, plan zonenpc.AttackPlan, timestamp uint64,
) ([][]byte, error) {
	if npcSession == nil {
		return nil, nil
	}
	snapshot, isFound := npcSession.NPC(plan.SourceObjectID)
	if !isFound || snapshot.IsDefeated || !snapshot.IsPublished ||
		!snapshot.IsActionStarted || snapshot.ActionGeneration != plan.ActionGeneration {
		return nil, nil
	}
	var packets [][]byte
	var err error
	if plan.Profile.AbilityName == "StealthAttack" {
		packets, err = npcraknet.StealthArrival(plan, timestamp)
	} else {
		packets, err = npcraknet.AttackStart(plan, timestamp)
	}
	if err != nil {
		return nil, fmt.Errorf("npcAttackMarshal: %w", err)
	}
	// Build 103 resets the mover on teleport. Let an ordinary melee approach
	// finish with AttackStart's position, stop/turn and animation instead.
	isMeleeArrival := (plan.Profile.Family == zonenpc.ActionMelee ||
		plan.Profile.AbilityName == "NocturnaBasicStealthMelee") &&
		!snapshot.Plan.IsBoss && !snapshot.Plan.IsCaptain
	if !isMeleeArrival && plan.Profile.AbilityName != "StealthAttack" && !plan.Profile.IsNativeOrbitControlled {
		posePacket, poseErr := npcraknet.RestorePose(
			plan.SourceObjectID, plan.SourcePosition, snapshot.Facing,
		)
		if poseErr != nil {
			return nil, fmt.Errorf("npcAttackPose: %w", poseErr)
		}
		packets = append([][]byte{posePacket}, packets...)
	}
	if !npcSession.CommitFacing(plan) {
		return nil, nil
	}
	if !npcSession.CommitCorruptorAction(plan, timestamp) {
		return nil, nil
	}
	additionalProfile, isAdditional := zonenpc.AdditionalKitProfile(snapshot.Plan.NounName)
	if isAdditional && additionalProfile.AbilityName != "" {
		npcSession.PayAdditionalKitCooldown(plan.SourceObjectID, plan.Profile.AbilityName,
			timestamp+uint64((plan.Profile.HitDelay+plan.Profile.Cooldown)/time.Millisecond))
	}
	idlePackets, isWindowSet, idleErr := prepareNPCIdleWindow(npcSession, snapshot,
		time.Now(), plan.Profile.ReleaseDelay, plan.Profile.Cooldown)
	if idleErr != nil {
		return nil, fmt.Errorf("npcIdleRetire: %w", idleErr)
	}
	if !isWindowSet {
		// A replacement action won admission while this packet was prepared.
		return nil, nil
	}
	packets = append(idlePackets, packets...)
	return packets, nil
}
