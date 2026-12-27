package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const spriteTargetRadius = float32(20)

type spriteHealTarget struct {
	spatialRadius   float32
	objectID        uint32
	position        game.Vec3
	hitPoint        float32
	maximumHitPoint float32
	priority        int
	memberKey       string
	isCompanion     bool
}

func spriteOwnerPosition(member gameplayPeerSession, at time.Time) (game.Vec3, error) {
	if member.playerMotion == nil {
		return game.Vec3(member.playerPosition), nil
	}
	position, err := member.playerMotion.SamplePosition(at)
	if err != nil {
		return game.Vec3{}, fmt.Errorf("spritePosition: %w", err)
	}
	return game.Vec3(position), nil
}

func (e *spriteHealTarget) consider(candidate spriteHealTarget, origin game.Vec3, objectID uint32) {
	if candidate.objectID == 0 || candidate.hitPoint <= 0 {
		return
	}
	if objectID != 0 {
		if candidate.objectID == objectID {
			*e = candidate
		}
		return
	}
	if candidate.hitPoint >= candidate.maximumHitPoint {
		return
	}
	distance := candidate.position.Sub(origin).Length()
	if distance >= spriteTargetRadius+candidate.spatialRadius || (e.objectID != 0 && candidate.priority > e.priority) {
		return
	}
	if e.objectID != 0 && candidate.priority == e.priority {
		currentDistance := e.position.Sub(origin).Length()
		if distance > currentDistance || (distance == currentDistance && candidate.objectID >= e.objectID) {
			return
		}
	}
	*e = candidate
}

// SpriteHealTargeting chooses the nearest injured creature in the best priority
// group. A nonzero object ID revalidates the chosen target for ability contact.
func (e *gameplaySessionRegistry) spriteHealTargetLocked(source gameplayPeerSession, pets *zonecompanion.Session,
	sprite zonecompanion.Actor, at time.Time, objectID uint32,
) (spriteHealTarget, error) {
	var target spriteHealTarget
	origin := sprite.PositionAt(at)
	isArena := source.binding.Mode == game.ModeArena
	alliedUsers := make(map[uint64]struct{})
	for key, member := range e.sessions {
		if !member.stage.IsDungeon() || member.squad == nil || source.binding.Mode != member.binding.Mode {
			continue
		}
		if isArena {
			if !member.isArenaCombatActive || source.binding.GameID != member.binding.GameID || source.binding.Team != member.binding.Team {
				continue
			}
			alliedUsers[member.binding.UserID] = struct{}{}
		} else if source.zone != member.zone {
			continue
		}
		if objectID != 0 && (member.deployedObjectID != objectID || member.isHeroIntangible(at)) {
			continue
		}
		hitPoint := member.deployedHitPoint()
		maximumHitPoint := member.characterHitPointMaximum(member.deployedCreatureIndex)
		if hitPoint <= 0 || (objectID == 0 && hitPoint >= maximumHitPoint) {
			continue
		}
		priority := 2
		if member.deployedObjectID == sprite.OwnerObjectID {
			priority = 1
		}
		position, err := spriteOwnerPosition(member, at)
		if err != nil {
			return spriteHealTarget{}, fmt.Errorf("spriteTargetPosition: %w", err)
		}
		target.consider(spriteHealTarget{objectID: member.deployedObjectID, position: position, spatialRadius: member.deployedSpatialRadius(),
			hitPoint: hitPoint, maximumHitPoint: maximumHitPoint,
			priority: priority, memberKey: key}, origin, objectID)
	}
	for _, motion := range pets.MotionSnapshots(at) {
		pet := motion.Actor
		if pet.ObjectID == sprite.ObjectID || (objectID != 0 && pet.IsIntangible) {
			continue
		}
		if isArena {
			if _, isAlly := alliedUsers[pet.UserID]; !isAlly {
				continue
			}
		}
		priority := 4
		if pet.OwnerObjectID == sprite.OwnerObjectID {
			priority = 3
		}
		radius := pet.FootprintRadius
		if pet.ActorFootprint != nil {
			spatialRadius, err := pet.ActorFootprint.SpatialRadius(1)
			if err != nil {
				return spriteHealTarget{}, fmt.Errorf("spritePetRadius: %w", err)
			}
			radius = spatialRadius
		}
		target.consider(spriteHealTarget{objectID: pet.ObjectID, position: pet.Position, spatialRadius: radius,
			hitPoint: pet.HitPoint, maximumHitPoint: pet.MaximumHitPoint, priority: priority, isCompanion: true}, origin, objectID)
	}
	if !isArena && source.zone != nil && source.zone.NPCs() != nil {
		for _, actor := range source.zone.NPCs().LiveSnapshots() {
			if actor.Faction == zonenpc.FactionPlayerAligned && !actor.Plan.IsFixture &&
				(objectID == 0 || !actor.IsIntangibleAt(at)) {
				target.consider(spriteHealTarget{objectID: actor.Plan.ObjectID, position: actor.Plan.Position, spatialRadius: actor.Plan.SpatialRadius(),
					hitPoint: actor.HitPoint, maximumHitPoint: actor.Plan.NPCProfile.HitPoint, priority: 4}, origin, objectID)
			}
		}
	}
	return target, nil
}

func spriteHealingProfile(source gameplayPeerSession, sprite zonecompanion.Actor) game.HealingProfile {
	if source.deployedCreatureIndex >= uint32(len(source.binding.Creatures)) {
		return game.HealingProfile{}
	}
	owner := source.binding.Creatures[source.deployedCreatureIndex]
	mirror := sprite.MirroredAttributes
	profile := game.HealingProfile{
		PrimaryAttribute: owner.HealingProfile.PrimaryAttribute, IsPrimaryAttributeFound: owner.HealingProfile.IsPrimaryAttributeFound,
	}
	if !mirror.IsMirrored {
		return profile
	}
	switch owner.ClassType {
	case "sentinel":
		profile.PrimaryAttribute, profile.IsPrimaryAttributeFound = mirror.Strength, true
	case "ravager":
		profile.PrimaryAttribute, profile.IsPrimaryAttributeFound = mirror.Dexterity, true
	case "tempest":
		profile.PrimaryAttribute, profile.IsPrimaryAttributeFound = mirror.Mind, true
	}
	return profile
}

type spriteHealingResult struct {
	packets   [][]byte
	recipient game.GameplayBinding
	amount    float32
}

func (e campaignAbilityCommandRuntime) applySpriteHealingLocked(source gameplayPeerSession, pets *zonecompanion.Session,
	sprite zonecompanion.Actor, target spriteHealTarget,
) (spriteHealingResult, error) {
	var result spriteHealingResult
	impact, err := raknet.MarshalApplication(raknet.ServerEventMessage{
		Asset: util.HashID("lf_pocketHealer_healHit.ServerEventDef"), ObjectID: target.objectID,
	})
	if err != nil {
		return result, fmt.Errorf("spriteHealImpact: %w", err)
	}
	result.packets = [][]byte{impact}
	random, err := e.registry.abilityRandomLocked(source)
	if err != nil {
		return result, fmt.Errorf("spriteHealRandom: %w", err)
	}
	// The SpritePet gambit has no ability-rank override. Its ordinary rank-one
	// action uses the first range, separate from the Summon Sprite cast rank.
	amount := float32(6) + 6*float32(random.Float64())
	healing, err := game.ResolveAbilityHealing(game.AbilityHealing{Amount: amount, Coefficient: 0.05}, spriteHealingProfile(source, sprite))
	if err != nil {
		return result, fmt.Errorf("spriteHealAmount: %w", err)
	}
	if healing <= 0 {
		return result, nil
	}
	criticalProfile := e.program.NonPlayerCritical[sprite.Noun]
	if sprite.MirroredAttributes.IsMirrored {
		criticalProfile.Rating = sprite.MirroredAttributes.CriticalRating
	}
	criticalProfile.DamageIncrease = 0
	critical, err := resolveCompanionCritical(random, criticalProfile, e.program.Critical, healing, source.binding.Difficulty, false)
	if err != nil {
		return result, fmt.Errorf("spriteHealCritical: %w", err)
	}
	healing = critical.Damage
	var resourcePacket []byte
	var hitPoint float32
	if target.memberKey != "" {
		member := e.registry.sessions[target.memberKey]
		healing, err = game.ApplyTargetHealingReduction(healing, member.healingTargetProfile(member.deployedCreatureIndex))
		if err != nil {
			return result, fmt.Errorf("spriteHealReduction: %w", err)
		}
		hitPoint = min(target.maximumHitPoint, target.hitPoint+healing)
		if hitPoint <= target.hitPoint {
			return result, nil
		}
		resourcePacket, err = member.marshalCampaignCharacterResourceAt(member.deployedCreatureIndex, hitPoint)
		if err != nil {
			return result, fmt.Errorf("spriteHealResource: %w", err)
		}
		overflowPackets, err := member.commitHeroHealing(member.deployedCreatureIndex, target.hitPoint, hitPoint, healing)
		if err != nil {
			return result, fmt.Errorf("spriteHealHero: %w", err)
		}
		result.packets = append(result.packets, overflowPackets...)
		result.recipient = member.binding
		if member.binding.Mode != game.ModeArena && member.binding.UserID != source.binding.UserID {
			member.queueCampaignPackets(overflowPackets)
		}
		e.registry.sessions[target.memberKey] = member
		if member.zone != nil && member.binding.UserID != source.binding.UserID {
			member.zone.PublishHeroResourceTo(member.binding.UserID, member.generation)
		}
	} else if target.isCompanion {
		hitPoint = min(target.maximumHitPoint, target.hitPoint+healing)
		before, after, err := pets.SetHitPoint(target.objectID, hitPoint)
		if err != nil {
			return result, fmt.Errorf("spriteHealCompanion: %w", err)
		}
		target.hitPoint, hitPoint = before.HitPoint, after.HitPoint
	} else {
		actor, applied, healErr := source.zone.NPCs().Heal(target.objectID, healing)
		if healErr != nil {
			return result, fmt.Errorf("spriteHealNPC: %w", healErr)
		}
		hitPoint, healing = actor.HitPoint, applied
	}
	result.amount = hitPoint - target.hitPoint
	packets, err := supportHealerHealingPackets(sprite.ObjectID, target.objectID, target.hitPoint, hitPoint, healing, critical.IsCritical)
	if err != nil {
		return result, fmt.Errorf("spriteHealFeedback: %w", err)
	}
	result.packets = append(result.packets, packets...)
	if resourcePacket != nil {
		result.packets = append(result.packets, resourcePacket)
	}
	return result, nil
}
