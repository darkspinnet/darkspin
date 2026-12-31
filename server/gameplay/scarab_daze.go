package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/raknet"
)

// CitadelMinionSuicide_Daze derives from the speed template: its script only
// lowers MovementSpeedBuff by one half. It declares neither requiresAgent nor
// Immobilized, so the client keeps attacking and never holds an action back.
// The is_stunned pose, status_dazed and status_snared belong to its display.
func (e campaignNPCActionRuntime) refreshScarabDazeMovement(sessionKey string, generation uint64, targetObjectIDs ...uint32) ([][]byte, error) {
	return e.refreshCampaignStatusSpeeds(sessionKey, generation, false, targetObjectIDs...)
}

func (e campaignNPCActionRuntime) refreshCampaignStatusSpeeds(sessionKey string, generation uint64, isCompanionAttackAffected bool, targetObjectIDs ...uint32) ([][]byte, error) {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || member.generation != generation || member.zone == nil {
		return nil, nil
	}
	targetObjectID := member.deployedObjectID
	if len(targetObjectIDs) != 0 {
		targetObjectID = targetObjectIDs[0]
	}
	if targetObjectID == 0 {
		return nil, nil
	}
	if targetObjectID != member.deployedObjectID && member.isOwnHero(targetObjectID) {
		// The slow of a hero who was switched out still ends on the client.
		attackSpeed, movementSpeed := member.benchedHeroSlow(targetObjectID)
		packet, err := member.marshalHeroSlowAttributes(targetObjectID, attackSpeed, movementSpeed)
		if err != nil {
			return nil, fmt.Errorf("benchedHeroSlow: %w", err)
		}
		return [][]byte{packet}, nil
	}
	if targetObjectID != member.deployedObjectID {
		actor, isActorFound := member.zone.Companion().Snapshot(targetObjectID)
		if !isActorFound || actor.UserID != member.binding.UserID || actor.PeerGeneration != generation || actor.HitPoint <= 0 {
			return nil, nil
		}
		now := e.now()
		buff, isBuffFound := member.zone.Companion().MovementSpeedBuff(targetObjectID, now)
		if !isBuffFound {
			return nil, nil
		}
		attributes := map[uint8]float32{48: buff}
		if isCompanionAttackAffected {
			attackSpeed, isSpeedFound := member.zone.Companion().EffectiveAttackSpeed(targetObjectID, now)
			if isSpeedFound {
				attributes[23] = attackSpeed
			}
		}
		packet, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{ObjectID: targetObjectID, Value: attributes})
		if err != nil {
			return nil, fmt.Errorf("companionSlowAttribute: %w", err)
		}
		return [][]byte{packet}, nil
	}
	if member.playerMotion != nil {
		increase := max(float32(-0.9), e.registry.passiveMovementIncrease(member)+member.enemyMovementSpeedBuff())
		err := member.playerMotion.SetSpeed(e.now(), member.heroMovementSpeed()*(1+increase))
		if err != nil {
			return nil, fmt.Errorf("dazeMotion: %w", err)
		}
	}
	e.registry.sessions[sessionKey] = member
	packet, err := marshalGraviticSpeed(member)
	if err != nil {
		return nil, fmt.Errorf("dazeSpeed: %w", err)
	}
	return [][]byte{packet}, nil
}
