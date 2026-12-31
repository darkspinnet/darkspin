package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
)

// GlobalDefinitions assigns Immobilized to attribute 15. The root template and
// CryosBossShock's Activate add one; ModifierCreated only presents their effects.
const enemyImmobilizedAttribute = uint8(15)

// Refresh from the authoritative deadline rather than modifier removal alone:
// deployment, roots and stuns can overlap, be cleansed, or end when the deployed
// hero changes. The existing gameplay poll releases expired holds and restores
// the current attribute for rejoining clients.
// The caller holds the registry lock and saves the updated session.
func (e *gameplayPeerSession) refreshEnemyImmobilizedAttributes(at time.Time) ([][]byte, error) {
	objectID := uint32(0)
	if e.heroInputLockedObjectID == e.deployedObjectID && e.isHeroArrivalProtected(at) ||
		(e.isCampaignPortalTransferActive() && e.campaignTunnelTransfer.objectID == e.deployedObjectID) ||
		e.isSleepingCloudActive(at) || e.isEnemySleepActive(at) || e.isEnemyRootActive(at) || e.isArenaBanished(at) || e.isHeroControlActive(heroControlStun, at) || e.isArenaHitStunActive(at) {
		// Do not use isEnemyStunActive here: its knockback/cage guards also
		// protect input while a forced native mover owns the hero.
		objectID = e.deployedObjectID
	}
	packets := make([][]byte, 0, 2)
	if e.enemyControlPresentedObjectID != 0 && e.enemyControlPresentedObjectID != objectID {
		packet, err := marshalEnemyImmobilizedAttribute(e.enemyControlPresentedObjectID, 0)
		if err != nil {
			return nil, fmt.Errorf("immobilizedClear: %w", err)
		}
		packets = append(packets, packet)
	}
	if objectID != 0 {
		packet, err := marshalEnemyImmobilizedAttribute(objectID, 1)
		if err != nil {
			return nil, fmt.Errorf("immobilizedHold: %w", err)
		}
		packets = append(packets, packet)
	}
	e.enemyControlPresentedObjectID = objectID
	frozenPackets, err := e.refreshACFrozenAttribute()
	if err != nil {
		return nil, fmt.Errorf("frozenRefresh: %w", err)
	}
	mindControlPackets, err := e.refreshEnemyMindControl(at)
	if err != nil {
		return nil, fmt.Errorf("mindControlRefresh: %w", err)
	}
	return append(append(packets, frozenPackets...), mindControlPackets...), nil
}

// Build 103 chunks 577 and 129 send BreakRoot only after the cast is accepted.
func (e campaignAbilityCommandRuntime) breakCastRootLocked(source *gameplayPeerSession) {
	now := e.now()
	if !source.isEnemyRootActive(now) {
		return
	}
	for _, status := range source.arenaHitStatuses {
		if status != nil && status.kind == arenaChargeRoot && status.matches(*source) {
			status.retire(source)
		}
	}
	if !source.isHeroControlActive(heroControlRoot, now) {
		return
	}
	err := e.npc.removeHeroControlRunsLocked(source, source, heroControlRoot)
	if err != nil && e.logger != nil {
		e.logger.Printf("Root removal failed actor=%d: %v", source.deployedObjectID, err)
	}
	source.clearHeroControlKind(heroControlRoot)
	source.enemyRootExpiresAt = time.Time{}
	source.enemyRootTargetObjectID = 0
	packets, err := source.refreshEnemyImmobilizedAttributes(now)
	if err == nil {
		err = e.registry.queueHeroPoseLocked(source, packets)
	}
	if err != nil && e.logger != nil {
		e.logger.Printf("Root presentation failed actor=%d: %v", source.deployedObjectID, err)
	}
}

// The hold is repeated only to repair a baseline that reset the attribute. A
// repeat on every poll keeps the response nonempty and starves later stages.
const enemyControlRepeatInterval = 300 * time.Millisecond

func (e *gameplayPeerSession) pollEnemyControlAttributes(at time.Time) ([][]byte, error) {
	previous := [3]uint32{e.enemyControlPresentedObjectID, e.enemyFrozenPresentedObjectID, e.enemyMindControlObjectID}
	packets, err := e.refreshEnemyImmobilizedAttributes(at)
	if err != nil {
		return nil, fmt.Errorf("controlPoll: %w", err)
	}
	current := [3]uint32{e.enemyControlPresentedObjectID, e.enemyFrozenPresentedObjectID, e.enemyMindControlObjectID}
	if current == previous && at.Before(e.enemyControlRepeatAt) {
		return nil, nil
	}
	e.enemyControlRepeatAt = at.Add(enemyControlRepeatInterval)
	return packets, nil
}

func marshalEnemyImmobilizedAttribute(objectID uint32, amount float32) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: objectID, Value: map[uint8]float32{enemyImmobilizedAttribute: amount},
	})
	if err != nil {
		return nil, fmt.Errorf("immobilizedAttribute: %w", err)
	}
	return packet, nil
}
