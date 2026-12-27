package gameplay

import (
	"fmt"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	heroraknet "github.com/darkspinnet/darkspin/server/zone/hero/raknet103"
)

func (e gameplayPeerSession) marshalCampaignCharacterSwitch(
	playerIndex uint8, sourceObjectID uint32, targetObjectID uint32, creatureIndex uint32,
	sourceCreature, targetCreature game.GameplayCreature,
	sourceHitPoint, sourcePowerPoint, targetHitPoint, targetPowerPoint float32,
	position raknet.Vector3, orientation raknet.Quaternion, animationTimestamp uint64,
	deployCooldownDeadline uint64, isDeathSelection bool,
	deploymentPositions ...raknet.Vector3,
) ([][]byte, error) {
	deploymentPosition := position
	isCampaignDeployment := len(deploymentPositions) != 0
	if isCampaignDeployment {
		deploymentPosition = deploymentPositions[0]
	}
	sourceBeam := campaignCharacterBeam(sourceCreature, false)
	messages := make([]raknet.ApplicationMessage, 0, 15)
	if !isDeathSelection {
		messages = append(messages,
			raknet.PositionedEffectMessage{
				Asset: util.HashID(sourceBeam + ".ServerEventDef"), Position: position,
			},
			raknet.SetAnimationStateMessage{
				ObjectID: sourceObjectID, State: util.HashID("character_beam_out"),
				Timestamp: animationTimestamp, Scale: 1,
			},
		)
	}
	if isCampaignDeployment {
		messages = append(messages, reflectedPlayerStop(sourceObjectID, position))
	}
	if sourceObjectID != targetObjectID {
		messages = append(messages, raknet.ObjectUpdateMessage{
			ObjectID: sourceObjectID, PositionX: position.X, PositionY: position.Y, PositionZ: position.Z,
			IsVisible: false,
		})
		maximum := e.characterResourceMaximums(e.deployedCreatureIndex)
		messages = append(messages,
			raknet.LabsPlayerCharacterResourceMessage{
				PlayerSlot: playerIndex, CreatureIndex: e.deployedCreatureIndex,
				Resource: raknet.LabsCharacterResource{
					Health: sourceHitPoint, MaxHealth: maximum.hitPoint,
					Mana: sourcePowerPoint, MaxMana: maximum.manaPoint,
				},
			},
			raknet.CombatantDataDeltaMessage{
				ObjectID: sourceObjectID, HitPoints: sourceHitPoint, IsHitPointChanged: true,
				ManaPoints: sourcePowerPoint, IsManaPointChanged: true,
			},
		)
	}
	messages = append(messages,
		raknet.LabsPlayerControlledObjectMessage{Slot: playerIndex, ObjectID: targetObjectID},
		raknet.PlayerCharacterDeployMessage{
			PlayerIndex: playerIndex, CreatureIndex: creatureIndex, ObjectID: targetObjectID,
		},
		raknet.LabsPlayerDeployCooldownMessage{
			PlayerSlot: playerIndex, DeployedCreatureIndex: creatureIndex,
			DeadlineMilliseconds: deployCooldownDeadline,
		},
	)
	arrival, err := campaignCharacterArrivalMessages(
		targetObjectID, targetCreature, deploymentPosition, orientation,
		animationTimestamp, isCampaignDeployment,
	)
	if err != nil {
		return nil, fmt.Errorf("switchArrival: %w", err)
	}
	messages = append(messages, arrival...)
	// Deploy can replace the target object's local combatant state. Publish the
	// authoritative resource state after arrival so the power bar and the
	// client's ability admission read the same value.
	messages = append(messages, raknet.CombatantDataDeltaMessage{
		ObjectID: targetObjectID, HitPoints: targetHitPoint, IsHitPointChanged: true,
		ManaPoints: targetPowerPoint, IsManaPointChanged: true,
	})
	packets := make([][]byte, 0, len(messages))
	for index, message := range messages {
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			return nil, fmt.Errorf("switchPacket[%d]: %w", index, err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func campaignCharacterArrivalMessages(
	targetObjectID uint32, targetCreature game.GameplayCreature,
	position raknet.Vector3, orientation raknet.Quaternion,
	animationTimestamp uint64, isMotionResetRequired bool,
) ([]raknet.ApplicationMessage, error) {
	if orientation.X == 0 && orientation.Y == 0 &&
		orientation.Z == 0 && orientation.W == 0 {
		orientation.W = 1
	}
	targetBeam := campaignCharacterBeam(targetCreature, true)
	messages := []raknet.ApplicationMessage{
		raknet.ObjectTeleportMessage{
			ObjectID: targetObjectID, Position: position, Orientation: orientation,
		},
		raknet.ObjectUpdateMessage{
			ObjectID: targetObjectID, PositionX: position.X, PositionY: position.Y, PositionZ: position.Z,
			IsVisible: true,
		},
	}
	if isMotionResetRequired {
		// Build 103 can retain benched motion through teleport. Seed the mover before clearing its goal and external forces.
		pose, err := raknet.NewForcePhysicsUpdate(
			targetObjectID, position, raknet.Quaternion(normalizedHeroOrientation(orientation)), raknet.Vector3{},
		)
		if err != nil {
			return nil, fmt.Errorf("arrivalPose: %w", err)
		}
		messages = append(messages, pose, reflectedPlayerStop(targetObjectID, position))
	}
	return append(messages, heroraknet.ArrivalMessages(
		targetObjectID, targetBeam, animationTimestamp,
	)...), nil
}

// DeployModifier holds Immobilized until WaitUntilTime(1), after the landing.
const heroArrivalLockDuration = time.Second

// DeployModifier (Modifiers/0xAFF01FD0.lua) waits until 0.5 before
// applying its knockback, then until 1.0 before completing deployment.
const heroArrivalKnockbackDelay = 500 * time.Millisecond

func (e gameplayPeerSession) isHeroArrivalProtected(at time.Time) bool {
	return e.campaignEntryPendingObjectID != 0 ||
		e.heroInputLockedObjectID != 0 && at.Before(e.heroInputLockedUntil)
}

func (e gameplayPeerSession) isHeroDamageImmune(at time.Time) bool {
	isTunnelTransfer := e.campaignTunnelTransfer != nil && e.campaignTunnelTransfer.route.IsTunnel
	return e.isGodModeEnabled || isTunnelTransfer || e.isHeroArrivalProtected(at) || e.hasHeroDeployBonus(at) || e.hasHeroDamageImmunity(at) ||
		e.heroQuantumBlink != nil && e.heroQuantumBlink.isImmune.Load() || e.hasOmniShieldAt(e.deployedObjectID, at) || e.isArenaBanished(at)
}

func (e gameplayPeerSession) hasHeroDeployBonus(at time.Time) bool {
	return e.deployedObjectID != 0 && e.heroInputLockedObjectID == e.deployedObjectID &&
		e.heroInputLockedUntil.Equal(e.heroDeployBonusStartsAt) &&
		!at.Before(e.heroDeployBonusStartsAt) && at.Before(e.heroDeployBonusEndsAt)
}

func advanceHeroArrivalTimestamp(
	timestamp uint64, startedAt time.Time, currentTime time.Time,
) uint64 {
	if startedAt.IsZero() || !currentTime.After(startedAt) {
		return timestamp
	}
	elapsedMilliseconds := uint64(currentTime.Sub(startedAt) / time.Millisecond)
	if ^uint64(0)-timestamp < elapsedMilliseconds {
		return ^uint64(0)
	}
	return timestamp + elapsedMilliseconds
}

func (e *gameplayPeerSession) beginHeroArrival(at time.Time) {
	e.heroInputLockedObjectID = e.deployedObjectID
	e.heroInputLockedUntil = at.Add(heroArrivalLockDuration)
	e.heroDeployBonusStartsAt = e.heroInputLockedUntil
	e.heroDeployBonusEndsAt = e.heroDeployBonusStartsAt
	// Build-103 DeployModifier requests Deploy_BonusModifier at the end of
	// its one-second landing. The child grants damage and debuff immunity.
	if seconds := e.deployedEquipmentAttribute(equipmentDeployBonusTime); seconds > 0 {
		e.heroDeployBonusEndsAt = e.heroDeployBonusStartsAt.Add(time.Duration(float64(seconds) * float64(time.Second)))
	}
}

func campaignCharacterEntry(creature game.GameplayCreature) string {
	return strings.Replace(
		campaignCharacterBeam(creature, true), "character_beam_in_", "character_entry_", 1,
	)
}

// Start the mission-entry lock at response commit so scene preparation does
// not consume the landing interval before the client receives its animation.
type heroArrivalCommit struct {
	registry   *gameplaySessionRegistry
	sessionKey string
	generation uint64
	objectID   uint32
	timestamp  uint64
	now        func() time.Time
}

func (e heroArrivalCommit) commit() {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	peerSession, isFound := e.registry.sessions[e.sessionKey]
	if !isFound || peerSession.generation != e.generation ||
		peerSession.deployedObjectID != e.objectID {
		return
	}
	at := e.now()
	delay := campaignEntryDelay(peerSession.binding)
	peerSession.beginHeroArrival(at.Add(delay))
	packets, err := peerSession.refreshEnemyImmobilizedAttributes(at)
	if err != nil {
		e.registry.logger.Printf("RakNet hero arrival movement hold failed object=%d: %v", e.objectID, err)
	}
	e.registry.sessions[e.sessionKey] = peerSession
	e.registry.scheduleHeroDeployShieldLocked(peerSession, e.timestamp+uint64((delay+heroArrivalLockDuration)/time.Millisecond))
	e.registry.queueProjectileRetirementLocked(peerSession.zone, packets)
	if !peerSession.binding.IsServerBot && e.registry.logger != nil {
		e.registry.logger.Printf("RakNet diagnostic mission entry committed game=%d user=%d generation=%d object=%d; server publication only",
			peerSession.binding.GameID, peerSession.binding.UserID, e.generation, e.objectID)
	}
}

func marshalCampaignCharacterDeparture(
	sourceObjectID uint32, sourceCreature game.GameplayCreature,
	position raknet.Vector3, animationTimestamp uint64,
) ([][]byte, error) {
	sourceBeam := campaignCharacterBeam(sourceCreature, false)
	messages := []raknet.ApplicationMessage{
		raknet.PositionedEffectMessage{
			Asset: util.HashID(sourceBeam + ".ServerEventDef"), Position: position,
		},
		raknet.SetAnimationStateMessage{
			ObjectID: sourceObjectID, State: util.HashID("character_beam_out"),
			Timestamp: animationTimestamp, Scale: 1,
		},
	}
	packets := make([][]byte, 0, len(messages))
	for index, message := range messages {
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			return nil, fmt.Errorf("departurePacket[%d]: %w", index, err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}
