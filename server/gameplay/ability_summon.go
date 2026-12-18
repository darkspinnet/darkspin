package gameplay

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	companionraknet "github.com/darkspinnet/darkspin/server/zone/companion/raknet103"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
	geometryraknet "github.com/darkspinnet/darkspin/server/zone/geometry/raknet103"
)

const spriteFallbackHitPoint = float32(0.1)
const spriteFallbackFootprint = float32(0.5)
const spriteFollowDistance = float32(4)
const spriteHealingInterval = 3 * time.Second
const spriteHealingHitDelay = 333333343 * time.Nanosecond
const spriteMovementSpeed = float32(12)
const spriteFollowInterval = 200 * time.Millisecond

type heroSummonRun struct {
	runtime       campaignAbilityCommandRuntime
	packet        raknet.Packet
	sessionKey    string
	generation    uint64
	objectID      uint32
	ownerID       uint32
	hitPoint      float32
	mirror        zonecompanion.MirroredAttributes
	definition    sim.AbilityDefinition
	healUntil     time.Time
	healTargetID  uint32
	castStartedAt time.Time
	cancel        raknet.CancelSchedule
}

func (e *heroSummonRun) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.heroSummons[e.objectID] == e
}

func (e *heroSummonRun) release(packet []byte) func() ([][]byte, error) {
	return func() ([][]byte, error) {
		e.runtime.registry.mutex.RLock()
		peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
		isCurrent := e.isCurrent(peerSession, isFound)
		e.runtime.registry.mutex.RUnlock()
		if !isCurrent {
			return nil, nil
		}
		return [][]byte{packet}, nil
	}
}

func (e *heroSummonRun) tick() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	source, isFound := e.runtime.registry.sessions[e.sessionKey]
	at := e.runtime.now()
	if !e.isCurrent(source, isFound) || source.zone == nil || source.zone.Companion() == nil ||
		source.deployedObjectID != e.ownerID || source.deployedHitPoint() <= 0 ||
		e.healTargetID == 0 || !at.Before(e.healUntil) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	pets := source.zone.Companion()
	sprite, isFound := pets.Snapshot(e.objectID)
	if !isFound || sprite.HitPoint <= 0 {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	target, err := e.runtime.registry.spriteHealTargetLocked(source, pets, sprite, at, e.healTargetID)
	e.healTargetID = 0
	if err != nil || target.objectID == 0 {
		e.runtime.registry.mutex.Unlock()
		if err != nil {
			return nil, fmt.Errorf("spriteHealTarget: %w", err)
		}
		return nil, nil
	}
	result, err := e.runtime.applySpriteHealingLocked(source, pets, sprite, target)
	e.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("spriteHealApply: %w", err)
	}
	e.runtime.registry.queuePeerPresentation(
		gameplayProducerIdentityFromSession(e.sessionKey, source, true), result.packets,
	)
	if e.runtime.stats != nil && result.amount > 0 {
		delta := sporenet.PlayerStatDelta{PVEHealing: float64(result.amount)}
		if result.recipient.UserID == source.binding.UserID {
			delta.PVEHealingReceived = float64(result.amount)
		} else if result.recipient.UserID != 0 {
			err = e.runtime.stats.Record(context.Background(), result.recipient,
				sporenet.PlayerStatDelta{PVEHealingReceived: float64(result.amount)})
			if err != nil && e.runtime.logger != nil {
				e.runtime.logger.Printf("Sprite healing received statistics failed: %v", err)
			}
		}
		err = e.runtime.stats.Record(context.Background(), source.binding, delta)
		if err != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Sprite healing statistics failed: %v", err)
		}
	}
	return result.packets, nil
}
func (e *heroSummonRun) expire() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(peerSession, isFound) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	companion, isCompanionFound := peerSession.zone.Companion().Snapshot(e.objectID)
	peerSession.cancelPetPlasmaBurn(e.objectID)
	retargetErr := peerSession.zone.RemoveSummon(e.objectID)
	if retargetErr != nil && e.runtime.logger != nil {
		e.runtime.logger.Printf("Sprite expiry retarget failed object=%d: %v", e.objectID, retargetErr)
	}
	delete(peerSession.heroSummons, e.objectID)
	e.cancel = nil
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	if !isCompanionFound || companion.HitPoint <= 0 {
		// Enemy defeat already removed its presentation. Expiry must not
		// recreate a spawn-out effect for a pet that died earlier.
		return nil, nil
	}
	position := game.Vec3{}
	if isCompanionFound {
		position = companion.Position
	}
	packets := make([][]byte, 0, 2)
	if e.definition.ImpactEffectName != "" {
		effectPacket, err := raknet.MarshalApplication(raknet.ServerEventMessage{
			Asset: util.HashID(e.definition.ImpactEffectName), ObjectID: e.objectID,
			Position: raknet.Vector3{X: position.X, Y: position.Y, Z: position.Z},
		})
		if err != nil {
			return nil, fmt.Errorf("heroSummonOutEffect: %w", err)
		}
		packets = append(packets, effectPacket)
	}
	deletePacket, err := raknet.MarshalApplication(raknet.ObjectDeleteMessage{
		ObjectID: []uint32{e.objectID},
	})
	if err != nil {
		return nil, fmt.Errorf("heroSummonDelete: %w", err)
	}
	packets = append(packets, deletePacket)
	e.runtime.registry.queuePeerPresentation(
		gameplayProducerIdentityFromSession(e.sessionKey, peerSession, true), packets,
	)
	return packets, nil
}

func (e *gameplayPeerSession) stopHeroSummons() ([][]byte, error) {
	if e == nil || len(e.heroSummons) == 0 {
		return nil, nil
	}
	runs := e.heroSummons
	e.heroSummons = nil
	packets := make([][]byte, 0, len(runs)*2)
	for objectID, run := range runs {
		e.cancelPetPlasmaBurn(objectID)
		if run != nil && run.cancel != nil {
			run.cancel()
			run.cancel = nil
		}
		position := game.Vec3{}
		if e.zone != nil && e.zone.Companion() != nil {
			companion, isFound := e.zone.Companion().Snapshot(objectID)
			if isFound {
				position = companion.Position
			}
			retargetErr := e.zone.RemoveSummon(objectID)
			if retargetErr != nil {
				log.Printf("Sprite removal retarget failed object=%d: %v", objectID, retargetErr)
			}
		}
		if run != nil && run.definition.ImpactEffectName != "" {
			effectPacket, err := raknet.MarshalApplication(raknet.ServerEventMessage{
				Asset: util.HashID(run.definition.ImpactEffectName), ObjectID: objectID,
				Position: raknet.Vector3{X: position.X, Y: position.Y, Z: position.Z},
			})
			if err != nil {
				return nil, fmt.Errorf("heroSummonStopEffect: %w", err)
			}
			packets = append(packets, effectPacket)
		}
		deletePacket, err := raknet.MarshalApplication(raknet.ObjectDeleteMessage{
			ObjectID: []uint32{objectID},
		})
		if err != nil {
			return nil, fmt.Errorf("heroSummonStopDelete: %w", err)
		}
		packets = append(packets, deletePacket)
	}
	return packets, nil
}

func (r campaignAbilityCommandRuntime) handleHeroSummon(
	req campaignCharacterAbilityRequest,
	peerSession gameplayPeerSession,
	creature game.GameplayCreature,
	ability zonecontent.HeroAbility,
	sessionKey string,
	abilityStartTime time.Time,
) ([][]byte, error) {
	definition := ability.Definition
	if ability.ID == 0 || definition.Kind != sim.AbilityKindSummonBuff ||
		definition.Name != "SummonSprite" || definition.SpawnNoun != "SpritePet.Noun" ||
		definition.Duration <= 0 || definition.PlacementDistance <= 0 {
		r.registry.mutex.Unlock()
		return req.reject("summon definition unavailable")
	}
	definition, err := zoneability.ProjectTiming(creature, definition)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroSummonTiming: %w", err)
	}
	manaCost, err := game.ResolveAbilityManaCost(
		definition.ManaCost, creature.DamageProfile.PrimaryAttribute, definition.ManaCoefficient,
		peerSession.isOverdriveActiveAt(abilityStartTime),
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroSummonMana: %w", err)
	}
	if peerSession.deployedManaPoint() < manaCost {
		r.registry.mutex.Unlock()
		return req.reject("power unavailable")
	}
	facing, err := geometryraknet.Forward(req.command.Common.Orientation)
	if err != nil {
		r.registry.mutex.Unlock()
		return req.reject("summon facing unavailable")
	}
	objectID, err := peerSession.reserveCampaignObjectID()
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroSummonObjectID: %w", err)
	}
	position := game.Vec3(peerSession.playerPosition).Add(
		game.Vec3(facing).Scale(definition.PlacementDistance + spriteFallbackFootprint),
	)
	remainingManaPoint := peerSession.deployedManaPoint() - manaCost
	ackPacket, err := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
		SyncStamp: req.command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
		ObjectID: ability.ID, AbilityIndex: req.command.Ability.Index,
		SourceStartMilliseconds:  req.packet.SourceTime,
		SourceCommitMilliseconds: req.packet.SourceTime + uint64(definition.ReleaseDelay/time.Millisecond),
		SourceEndMilliseconds:    req.packet.SourceTime + uint64(definition.Cooldown/time.Millisecond),
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroSummonAck: %w", err)
	}
	releasePacket, err := abilityraknet.ReleaseResponse(
		req.command.Common.Unknown[0], ability.ID, req.command.Ability.Index,
		req.packet.SourceTime, 0, definition.ReleaseDelay,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroSummonRelease: %w", err)
	}
	startPackets, err := abilityraknet.StartSpendPresentation(
		req.command.Common.ObjectID, ability.ID, definition.AnimationName,
		definition.Cooldown, req.packet.SourceTime, remainingManaPoint,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroSummonStart: %w", err)
	}
	cooldownReservation, isCooldownReserved := peerSession.abilityCooldownSession().Reserve(
		zoneability.HeroAbilityCooldown(ability.ID), abilityStartTime, definition.Cooldown,
	)
	if !isCooldownReserved {
		r.registry.mutex.Unlock()
		return req.reject("summon cooldown unavailable")
	}
	releaseReservation, isReleaseReserved := peerSession.abilityReleaseSession().Reserve(
		abilityStartTime, definition.ReleaseDelay,
	)
	if !isReleaseReserved {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		r.registry.mutex.Unlock()
		return req.reject("summon release unavailable")
	}
	previousManaPoint := peerSession.deployedManaPoint()
	err = peerSession.stopPlayerMovement(abilityStartTime)
	if err == nil {
		err = peerSession.setDeployedManaPoints(remainingManaPoint)
	}
	if err != nil {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroSummonCommit: %w", err)
	}
	hitPoint := r.program.NonPlayerHitPoint[util.HashID("SpritePet")]
	if hitPoint <= 0 {
		hitPoint = spriteFallbackHitPoint
	}
	mirror := peerSession.mirroredCompanionAttributes(r.program, util.HashID(definition.SpawnNoun), hitPoint)
	hitPoint = mirror.MaximumHitPoint
	footprintRadius, footprintErr := r.program.FootprintRadius(definition.SpawnNoun)
	if footprintErr != nil || footprintRadius <= 0 {
		footprintRadius = spriteFallbackFootprint
	}
	err = peerSession.zone.Companion().Put(zonecompanion.Actor{
		UserID: peerSession.binding.UserID, PeerGeneration: peerSession.generation,
		ObjectID: objectID, OwnerObjectID: req.command.Common.ObjectID,
		Noun:     util.HashID(definition.SpawnNoun),
		Position: position, Facing: game.Vec3(facing), FootprintRadius: footprintRadius,
		HitPoint: hitPoint, MaximumHitPoint: hitPoint,
		MirroredAttributes: mirror,
		MovementSpeedBuff:  mirror.MovementSpeedBuff,
		MovementSpeed:      spriteMovementSpeed, FollowDistance: spriteFollowDistance,
		IsTargetable: true, IsCombatant: false, IsFollowManaged: true,
	})
	if err != nil {
		_ = peerSession.setDeployedManaPoints(previousManaPoint)
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroSummonCompanion: %w", err)
	}
	run := &heroSummonRun{
		runtime: r, packet: req.packet, sessionKey: sessionKey,
		generation: peerSession.generation, objectID: objectID,
		ownerID: req.command.Common.ObjectID, hitPoint: hitPoint, definition: definition,
		mirror:        mirror,
		castStartedAt: abilityStartTime,
	}
	if peerSession.heroSummons == nil {
		peerSession.heroSummons = make(map[uint32]*heroSummonRun)
	}
	peerSession.heroSummons[objectID] = run
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	spawnPackets, err := marshalHeroSummonSpawn(run, position, footprintRadius)
	if err != nil {
		return nil, fmt.Errorf("heroSummonSpawn: %w", err)
	}
	producers := make([]raknet.ScheduledPacketProducer, 0,
		int(definition.Duration/spriteHealingInterval)+2)
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay: definition.ReleaseDelay, Produce: run.release(releasePacket),
	})
	for delay := definition.ReleaseDelay + spriteFollowInterval; delay < definition.Duration; delay += spriteFollowInterval {
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: delay, Produce: run.resumeFollow})
	}
	for delay := definition.ReleaseDelay; delay < definition.Duration; delay += spriteHealingInterval {
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: delay, Produce: run.sting,
		})
		if delay+spriteHealingHitDelay < definition.Duration {
			producers = append(producers, raknet.ScheduledPacketProducer{
				Delay: delay + spriteHealingHitDelay, Produce: run.tick,
			})
		}
	}
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay: definition.Duration, Produce: run.expire,
	})
	cancel, err := req.packet.ScheduleProducers(producers)
	if err != nil {
		r.registry.mutex.Lock()
		latest, isFound := r.registry.sessions[sessionKey]
		if run.isCurrent(latest, isFound) {
			retargetErr := latest.zone.RemoveSummon(objectID)
			if retargetErr != nil {
				err = errors.Join(err, retargetErr)
			}
			delete(latest.heroSummons, objectID)
			_ = latest.setDeployedManaPoints(previousManaPoint)
			latest.abilityCooldownSession().Rollback(cooldownReservation)
			latest.abilityReleaseSession().Rollback(releaseReservation)
			r.registry.sessions[sessionKey] = latest
		}
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroSummonSchedule: %w", err)
	}
	run.cancel = cancel
	packets := [][]byte{ackPacket}
	packets = append(packets, startPackets...)
	err = publishCampaignPeersAfterCommit(r.registry, req.packet, append(startPackets, spawnPackets...))
	if err != nil {
		return nil, fmt.Errorf("spriteSpawnPeers: %w", err)
	}
	return append(packets, spawnPackets...), nil
}

func (e gameplayPeerSession) petHitPoint(hitPoint float32) float32 {
	if hitPoint <= 0 || e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) {
		return hitPoint
	}
	if hitPoint <= 1 {
		hitPoint *= e.characterHitPointMaximum(e.deployedCreatureIndex)
	}
	petHealthIncrease := e.binding.Creatures[e.deployedCreatureIndex].PetHealthIncrease
	if petHealthIncrease == 0 {
		return hitPoint
	}
	return hitPoint * (1 + petHealthIncrease)
}

func marshalHeroSummonSpawn(
	run *heroSummonRun, position game.Vec3, footprintRadius float32,
) ([][]byte, error) {
	return marshalHeroSummonSpawnForTeam(run, position, footprintRadius, 1)
}

func marshalHeroSummonSpawnForTeam(
	run *heroSummonRun, position game.Vec3, footprintRadius float32, team uint8,
) ([][]byte, error) {
	if run == nil || run.objectID == 0 || run.ownerID == 0 || footprintRadius <= 0 {
		return nil, errors.New("hero summon spawn invalid")
	}
	packets, err := companionraknet.Create(raknet.ObjectCreateMessage{
		ObjectID: run.objectID, Noun: util.HashID(run.definition.SpawnNoun),
		PositionX: position.X, PositionY: position.Y, PositionZ: position.Z,
		Scale: 1, Team: team, OwnerID: run.ownerID, IsCollisionEnabled: true,
	})
	if err != nil {
		return nil, fmt.Errorf("heroSummonCreate: %w", err)
	}
	message := []raknet.ApplicationMessage{
		raknet.CombatantDataDeltaMessage{
			ObjectID: run.objectID, HitPoints: run.hitPoint, IsHitPointChanged: true,
		},
		raknet.AttributeDataUpdateMessage{
			ObjectID: run.objectID,
			Value: companionraknet.AttributesWithMirror(map[uint8]float32{
				4:  run.hitPoint,
				11: spriteMovementSpeed,
				12: spriteMovementSpeed,
				48: 0,
			}, run.mirror),
		},
		raknet.ServerEventMessage{
			Asset: util.HashID(run.definition.MuzzleEffectName), ObjectID: run.ownerID,
		},
		raknet.ServerEventMessage{
			Asset: util.HashID(run.definition.ActivationEffectName), ObjectID: run.objectID,
			Position: raknet.Vector3{X: position.X, Y: position.Y, Z: position.Z},
		},
		raknet.SetAnimationStateMessage{
			ObjectID: run.objectID, State: util.HashID("LF_pet_healer_spawn"), Scale: 1,
		},
		raknet.ServerEventMessage{
			Asset: util.HashID(run.definition.HitEffectName), ObjectID: run.objectID,
		},
	}
	for index, current := range message {
		packet, err := raknet.MarshalApplication(current)
		if err != nil {
			return nil, fmt.Errorf("heroSummonSpawnMarshal[%d]: %w", index, err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}
