package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e campaignNPCActionRuntime) selectPickyTargetLocked(member *gameplayPeerSession,
	source zonenpc.Snapshot, isChargeReady bool,
) (zone.NPCTarget, bool, error) {
	const radius = 30
	now := e.now()
	targets, err := e.registry.sampleNPCTargetsLocked(member.zone, member.zone.LiveNPCTargets(), now)
	if err != nil {
		return zone.NPCTarget{}, false, fmt.Errorf("pickyTargetSample: %w", err)
	}
	var nearest, furthest zone.NPCTarget
	nearestDistanceSquared, furthestDistanceSquared := float32(radius*radius), float32(0)
	for _, target := range targets {
		if target.ObjectID == 0 || target.HitPoint <= 0 ||
			!source.IsGambitTargetAllowed(target.ObjectID, now) || e.isNPCTargetIntangibleLocked(member, target, now) {
			continue
		}
		distanceSquared := target.Position.Sub(source.Plan.Position).LengthSquared()
		reach := radius + member.zone.NPCTargetSpatialRadius(target)
		if distanceSquared >= reach*reach {
			continue
		}
		if nearest.ObjectID == 0 || distanceSquared < nearestDistanceSquared ||
			(distanceSquared == nearestDistanceSquared && target.ObjectID < nearest.ObjectID) {
			nearest, nearestDistanceSquared = target, distanceSquared
		}
		if furthest.ObjectID == 0 || distanceSquared > furthestDistanceSquared ||
			(distanceSquared == furthestDistanceSquared && target.ObjectID < furthest.ObjectID) {
			furthest, furthestDistanceSquared = target, distanceSquared
		}
	}
	// Build 103 FarthestWithMinimumDistance checks only the furthest
	// hostile's footprint gap. Closest is a separate melee gambit.
	if isChargeReady && furthest.ObjectID != 0 && zonenpc.ShouldVerdanthBasicPickyCharge(
		campaignNPCSurfaceDistance(source.Plan, furthest.Position, furthest.ActorFootprintRadius),
	) {
		return furthest, true, nil
	}
	return nearest, false, nil
}

func isPickyGambitAbility(abilityName string) bool {
	switch abilityName {
	case "VerdanthBasicPicky", "VerdanthBasicPickyMelee", "VerdanthBasicPickyChargingAttack":
		return true
	default:
		return false
	}
}
