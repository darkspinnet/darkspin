package gameplay

import (
	"context"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

const fistTauntGUID = uint32(0x5ad04855)
const enemyMindControlledAttribute = uint8(57)

type fistTauntCommandKey struct{}

func (e gameplayPeerSession) activeFistTaunt(at time.Time) *campaignNPCModifierRun {
	var active *campaignNPCModifierRun
	var expiresAt time.Time
	for _, contribution := range e.heroControls {
		if contribution.kind != heroControlTaunt || contribution.targetObjectID != e.deployedObjectID ||
			!at.Before(contribution.expiresAt) || !contribution.run.isActive() {
			continue
		}
		if active == nil || expiresAt.Before(contribution.expiresAt) {
			active = contribution.run
			expiresAt = contribution.expiresAt
		}
	}
	return active
}

func (e *gameplayPeerSession) refreshEnemyMindControl(at time.Time) ([][]byte, error) {
	objectID := uint32(0)
	if e.deployedHitPoint() > 0 && e.activeFistTaunt(at) != nil {
		objectID = e.deployedObjectID
	}
	if e.enemyMindControlObjectID == objectID {
		return nil, nil
	}
	var packets [][]byte
	if e.enemyMindControlObjectID != 0 {
		packet, err := marshalEnemyMindControl(e.enemyMindControlObjectID, 0)
		if err != nil {
			return nil, fmt.Errorf("fistTauntClear: %w", err)
		}
		packets = append(packets, packet)
	}
	if objectID != 0 {
		packet, err := marshalEnemyMindControl(objectID, 1)
		if err != nil {
			return nil, fmt.Errorf("fistTauntSet: %w", err)
		}
		packets = append(packets, packet)
	}
	e.enemyMindControlObjectID = objectID
	return packets, nil
}

func marshalEnemyMindControl(objectID uint32, amount float32) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: objectID, Value: map[uint8]float32{enemyMindControlledAttribute: amount},
	})
	if err != nil {
		return nil, fmt.Errorf("mindControlAttribute: %w", err)
	}
	return packet, nil
}

func (e campaignNPCActionRuntime) admitFistTaunt(sessionKey string, generation uint64, run *campaignNPCModifierRun) ([][]byte, error) {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || member.generation != generation || member.deployedHitPoint() <= 0 ||
		member.campaignNPCModifiers[run.instanceID] != run ||
		!member.admitHeroControl(heroControlTaunt, run, run.record.TargetObjectID, run.record.ExpiresAt) {
		return nil, nil
	}
	now := e.now()
	packets, err := stopEnemyControlledHeroMovement(&member, now)
	if err != nil {
		return nil, fmt.Errorf("fistTauntStop: %w", err)
	}
	controlPackets, err := member.refreshEnemyMindControl(now)
	if err != nil {
		return nil, fmt.Errorf("fistTauntProjection: %w", err)
	}
	member.enemyTauntAttackInstanceID = 0
	e.registry.sessions[sessionKey] = member
	return append(packets, controlPackets...), nil
}

func (e gameplayPendingRuntime) pollFistTaunt(ctx context.Context, packet raknet.Packet) ([][]byte, bool, error) {
	sessionKey := packet.Address.String()
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[sessionKey]
	now := e.now()
	if !isFound {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	run := member.activeFistTaunt(now)
	if run == nil {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	if member.enemyTauntAttackInstanceID == run.instanceID || member.isZoneTerminal() || member.zone == nil ||
		member.deployedHitPoint() <= 0 || member.deployedCreatureIndex >= uint32(len(member.binding.Creatures)) ||
		member.basicAttack != nil || member.pendingBasic != nil || !member.basicSequenceSession().IsReady(now) ||
		!member.isAbilityReleaseReady(now) || member.heroInputLockRemaining(now) > 0 ||
		member.isEnemyStunActive(now) || member.isEnemySleepActive(now) || member.isEnemyFearActive(now) {
		e.registry.mutex.Unlock()
		return nil, true, nil
	}
	source, isSourceFound := member.zone.NPCs().LiveNPC(run.record.SourceObjectID)
	creature := member.binding.Creatures[member.deployedCreatureIndex]
	definition, isBasicFound := e.action.ability.program.PlayerBasicAbility[creature.Noun]
	rangeLimit := heroAbilityAdmissionRange(creature, definition) + member.deployedCampaignActorFootprintRadius() + source.Plan.ActorFootprintRadius()
	if !isSourceFound || !zoneability.IsHostileTarget(source) || !isBasicFound || rangeLimit <= 0 ||
		zonegeometry.Distance(game.Vec3(member.playerPosition), source.Plan.Position) >= rangeLimit {
		e.registry.mutex.Unlock()
		return nil, true, nil
	}
	position := raknet.Vector3(source.Plan.Position)
	command := raknet.ActionCommandData{
		Common: raknet.ActionCommon{Type: raknet.ActionUseCharacterAbility, ObjectID: member.deployedObjectID,
			Position: member.playerPosition, Orientation: raknet.Quaternion{W: 1}},
		Ability: &raknet.ActionAbilityData{TargetID: source.Plan.ObjectID, CursorPosition: position, TargetPosition: position, Rank: 1},
	}
	command.Common.Unknown[0] = byte(run.instanceID)
	member.enemyTauntAttackInstanceID = run.instanceID
	e.registry.sessions[sessionKey] = member
	e.registry.mutex.Unlock()
	packets, err := e.action.handleCommand(context.WithValue(ctx, fistTauntCommandKey{}, run), playerAIPacket(packet), command, true)
	if err != nil {
		return nil, true, fmt.Errorf("fistTauntAttack: %w", err)
	}
	return playerAIPresentation(packets), true, nil
}
