package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
)

func (e campaignProjectileSchedule) scaleArenaCompanionCooldownsLocked(
	member gameplayPeerSession, center game.Vec3, radius float32, at time.Time,
) error {
	match := e.runtime.registry.arenaMatches[member.binding.GameID]
	if match == nil || !match.isCombatActive || match.abilityWorld == nil {
		return nil
	}
	world := match.abilityWorld
	var scaleErr error
	for _, motion := range world.companion.MotionSnapshots(at) {
		actor := motion.Actor
		pet := world.combatPets[actor.ObjectID]
		if pet == nil || !pet.isPublished || !isPartyCompanionOwner(actor, member) ||
			actor.HitPoint <= 0 || !actor.IsCombatant || !actor.IsTargetable || actor.IsIntangible {
			continue
		}
		if !e.rewindContainsActor(center, actor.Position, radius, actor.Noun, actor.ActorFootprintRadius()) {
			continue
		}
		changed, isChanged, err := world.companion.ScaleRemaining(actor.ObjectID, at, rewindCooldownScale)
		if err != nil {
			scaleErr = errors.Join(scaleErr, fmt.Errorf("actorScale[%d]: %w", actor.ObjectID, err))
			continue
		}
		if !isChanged {
			continue
		}
		wakeAt := changed.CooldownEnd
		if !changed.AttackReleaseEnd.IsZero() {
			attackWakeAt := changed.AttackReleaseEnd.Add(time.Millisecond)
			if attackWakeAt.After(wakeAt) {
				wakeAt = attackWakeAt
			}
		}
		wake := arenaRewindWake{pet: pet, cooldownEnd: changed.CooldownEnd}
		identity := gameplayProducerIdentityFromSession(pet.sessionKey, member, true)
		producer := raknet.ScheduledPacketProducer{Delay: max(time.Duration(0), wakeAt.Sub(at)), Produce: wake.produce}
		producers := e.runtime.registry.producerGuard.scheduledProducersForIdentity(identity, []raknet.ScheduledPacketProducer{producer})
		cancel, err := pet.packet.Autonomous().ScheduleProducers(producers)
		if err == nil && cancel == nil {
			err = errors.New("Arena companion wake cancellation unavailable")
		}
		if err != nil {
			if cancel != nil {
				cancel()
			}
			isRestored := world.companion.RestoreCooldown(actor.ObjectID, changed.CooldownEnd, actor.CooldownEnd)
			if !isRestored {
				scaleErr = errors.Join(scaleErr, fmt.Errorf("arenaWakeRestore[%d]: %w", actor.ObjectID, err))
				continue
			}
			scaleErr = errors.Join(scaleErr, fmt.Errorf("arenaWakeSchedule[%d]: %w", actor.ObjectID, err))
		}
	}
	if scaleErr != nil {
		return fmt.Errorf("arenaRewind: %w", scaleErr)
	}
	return nil
}

type arenaRewindWake struct {
	pet         *arenaCombatPetRun
	cooldownEnd time.Time
}

func (e arenaRewindWake) produce() ([][]byte, error) {
	pet := e.pet
	pet.runtime.registry.mutex.RLock()
	_, actor, isCurrent := pet.currentLocked()
	isReady := isCurrent && pet.isPublished && actor.CooldownEnd.Equal(e.cooldownEnd) &&
		actor.TargetObjectID == 0 && actor.PursuitObjectID == 0 && !actor.IsAbilityControlled
	pet.runtime.registry.mutex.RUnlock()
	if !isReady {
		return nil, nil
	}
	if pet.kind == arenaCombatPetFire {
		timestamp := advanceHeroArrivalTimestamp(pet.packet.SourceTime, pet.startedAt, pet.runtime.now())
		packets, err := pet.runtime.damage.startArenaFireTempestPetAttack(pet.packet, pet.sessionKey, pet.generation, timestamp)
		if err != nil {
			return nil, fmt.Errorf("arenaFireWake: %w", err)
		}
		return packets, nil
	}
	packets, err := pet.startMelee()
	if err != nil {
		return nil, fmt.Errorf("arenaMeleeWake: %w", err)
	}
	return packets, nil
}
