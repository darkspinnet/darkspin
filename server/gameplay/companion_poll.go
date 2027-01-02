package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
)

// Build 103's PetTargeting and DroneTargeting conditions can become true
// while the owner stands still. Reuse the world poll for idle companions.
func (e gameplayPendingRuntime) pollCampaignCompanions(req raknet.Packet) ([][]byte, error) {
	sessionKey := req.Address.String()
	now := e.now()
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || member.transportGeneration != req.TransportGeneration ||
		(member.binding.Mode != game.ModeChain && member.binding.Mode != game.ModeTutorial) ||
		!member.stage.IsDungeon() ||
		member.isRejoinPending || !member.dungeonSetup.IsCommitted() ||
		member.zone == nil || member.zone.Companion() == nil ||
		now.Before(member.nextCompanionScan) || member.deployedHitPoint() <= 0 ||
		member.isHeroSelectionPending || member.isZoneTerminal() ||
		len(member.fieldMedicDroneObjectIDs) == 0 && len(member.sagePassiveActivations) == 0 &&
			member.fireTempestActive == nil && member.plasmaSentinelActive == nil && member.beastPetObjectID == 0 {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	if len(member.fieldMedicDroneObjectIDs) > 0 {
		owner, err := member.fieldMedicOwnerPosition(now)
		if err != nil {
			e.registry.mutex.Unlock()
			return nil, fmt.Errorf("idleOrbit: %w", err)
		}
		for _, id := range member.fieldMedicDroneObjectIDs {
			member.zone.Companion().AdvanceOrbit(id, member.deployedObjectID, owner, now)
		}
	}
	member.nextCompanionScan = now.Add(250 * time.Millisecond)
	e.registry.sessions[sessionKey] = member
	e.registry.mutex.Unlock()

	for _, actor := range member.zone.Companion().Snapshots() {
		if actor.UserID != member.binding.UserID || actor.PeerGeneration != member.generation ||
			actor.OwnerObjectID != member.deployedObjectID || !actor.IsCombatant ||
			actor.IsAttackDisabled || actor.IsAbilityControlled || actor.HitPoint <= 0 ||
			actor.TargetObjectID != 0 || actor.PursuitObjectID != 0 ||
			now.Before(actor.CooldownEnd) || now.Before(actor.AttackReleaseEnd) {
			continue
		}
		packets, err := e.damage.startCompanionAttacks(req, sessionKey, member.generation, req.SourceTime)
		if err != nil {
			return nil, fmt.Errorf("idleAttack: %w", err)
		}
		err = publishCampaignPeersAfterCommit(e.registry, req, packets)
		if err != nil {
			return nil, fmt.Errorf("idlePublish: %w", err)
		}
		return packets, nil
	}
	return nil, nil
}
