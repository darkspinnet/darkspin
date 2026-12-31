package gameplay

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/darkspinnet/darkspin/server/combat"
	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/playerstat"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
	zone "github.com/darkspinnet/darkspin/server/zone"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zoneboss "github.com/darkspinnet/darkspin/server/zone/boss"
	bossraknet "github.com/darkspinnet/darkspin/server/zone/boss/raknet103"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	companionraknet "github.com/darkspinnet/darkspin/server/zone/companion/raknet103"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
	zonedeath "github.com/darkspinnet/darkspin/server/zone/death"
	deathraknet "github.com/darkspinnet/darkspin/server/zone/death/raknet103"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	heroraknet "github.com/darkspinnet/darkspin/server/zone/hero/raknet103"
	zonehorde "github.com/darkspinnet/darkspin/server/zone/horde"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	objectraknet "github.com/darkspinnet/darkspin/server/zone/object/raknet103"
	securityraknet "github.com/darkspinnet/darkspin/server/zone/security/raknet103"
	zonespawn "github.com/darkspinnet/darkspin/server/zone/spawn"
	spawnraknet "github.com/darkspinnet/darkspin/server/zone/spawn/raknet103"
	zoneunlock "github.com/darkspinnet/darkspin/server/zone/unlock"
	unlockraknet "github.com/darkspinnet/darkspin/server/zone/unlock/raknet103"
)

const campaignShockwaveStunDuration = 4 * time.Second

const destructibleLargeFootprint = float32(2.5)

const destructibleSmallExplosion = "effect_environment_Zelems_instrument_minor_explosion.ServerEventDef"
const destructibleLargeExplosion = "zelem_gasCollectorUnit_destruction_effect.ServerEventDef"

const destructibleSmallDeleteDelay = 1500 * time.Millisecond
const destructibleLargeDeleteDelay = 2500 * time.Millisecond

const nocturnaThornNounName = "PHYS_moon1_plant_thorny_1.Noun"
const nightmareVineNounName = zonenpc.NightmareVineNounName
const nocturnaExplosivePlantNounName = "DEST_nocturna_plant_expl.Noun"
const nocturnaSupernaturalPlantNounName = "DEST_nocturna_plant_supnat.Noun"
const nocturnaPrefabSupernaturalPlantNounName = "DEST_prefab_nocturna_plant_supnat.Noun"

func applyNPCSlowTiming(
	profile zonenpc.ActionProfile, attackScale float32,
) zonenpc.ActionProfile {
	if profile.DescriptorMask&2 == 0 || attackScale <= 0 || attackScale >= 1 {
		return profile
	}
	profile.HitDelay = time.Duration(
		float64(profile.HitDelay) / float64(attackScale),
	)
	profile.ReleaseDelay = time.Duration(
		float64(profile.ReleaseDelay) / float64(attackScale),
	)
	profile.Cooldown = time.Duration(
		float64(profile.Cooldown) / float64(attackScale),
	)
	return profile
}

func applyNPCHaste(
	profile zonenpc.ActionProfile, attackSpeed float32,
	cooldownReduction float32, movementSpeedBuff float32,
) zonenpc.ActionProfile {
	profile = zonenpc.ScaleActionTiming(profile, attackSpeed, cooldownReduction)
	if movementSpeedBuff > 0 {
		profile.MovementSpeed *= 1 + movementSpeedBuff
		profile.NonCombatMovementSpeed *= 1 + movementSpeedBuff
	}
	return profile
}

type zoneNPCCriticalResolver struct {
	peerSession     *gameplayPeerSession
	profilesByClass map[uint32]sim.CriticalProfile
	tuning          sim.CriticalTuning
	isHordeActor    bool
}

func (e zoneNPCCriticalResolver) resolve(
	noun string, damage float32,
) (sim.CriticalDamageResult, error) {
	return resolveZoneNPCCritical(
		e.peerSession, e.profilesByClass, e.tuning, e.isHordeActor,
		noun, damage,
	)
}

func resolveCompanionCritical(
	random *sim.SimulatorRandom, profile sim.CriticalProfile,
	tuning sim.CriticalTuning, damage float32, difficulty uint32, isCampaignBot bool,
) (sim.CriticalDamageResult, error) {
	if tuning.DamageBonus == 0 && len(tuning.RatingConversions) == 0 {
		return sim.CriticalDamageResult{Damage: damage}, nil
	}
	// Build 103 0x9e31f5 assigns player pets their owner's slot for rating conversion.
	var result sim.CriticalDamageResult
	var err error
	if isCampaignBot {
		result, err = combat.ResolveNonPlayer(random, damage, profile, tuning)
	} else {
		result, err = combat.ResolvePlayer(random, damage, profile, difficulty, tuning)
	}
	if err != nil {
		return sim.CriticalDamageResult{}, fmt.Errorf("companionCritical: %w", err)
	}
	return result, nil
}

func resolveZoneNPCCritical(
	peerSession *gameplayPeerSession, profilesByClass map[uint32]sim.CriticalProfile,
	tuning sim.CriticalTuning, isHordeActor bool,
	noun string, damage float32,
) (sim.CriticalDamageResult, error) {
	if peerSession == nil {
		return sim.CriticalDamageResult{}, errors.New("nil gameplay session")
	}
	if tuning.DamageBonus == 0 && len(tuning.RatingConversions) == 0 {
		return sim.CriticalDamageResult{Damage: damage}, nil
	}
	random, err := zoneCriticalRandom(peerSession)
	if err != nil {
		return sim.CriticalDamageResult{}, fmt.Errorf("enemyCriticalRandom: %w", err)
	}
	result, err := combat.ResolveNPC(
		random, damage, noun, profilesByClass, tuning,
	)
	if err != nil {
		return sim.CriticalDamageResult{}, fmt.Errorf("enemyCritical: %w", err)
	}
	return result, nil
}

func zoneCriticalRandom(
	peerSession *gameplayPeerSession,
) (*sim.SimulatorRandom, error) {
	if peerSession == nil || peerSession.zone == nil {
		return nil, errors.New("zone random unavailable")
	}
	random := peerSession.zone.NPCRandom()
	if random == nil {
		return nil, errors.New("zone random unavailable")
	}
	return random, nil
}

type zoneNPCDamagePublication struct {
	packets  [][]byte
	deathRun *deathraknet.Run
}

type zoneNPCDamageResult struct {
	hitDirection game.Vec3
	isPeriodic   bool
	landingDelay time.Duration
	hitPoint     float32
	isDefeated   bool
	isFound      bool
}

type zoneNPCDeathDefinition struct {
	objectID                   uint32
	noun                       string
	permanentModifierIDs       []uint32
	position                   raknet.Vector3
	hitPoint                   float32
	creatureType               uint32
	isCreatureTypeKnown        bool
	isFixture                  bool
	isBoss                     bool
	isRemnantRetained          bool
	isImmediateDelete          bool
	isCollisionRetained        bool
	isDeathAnimationSuppressed bool
	isDeathAnimationAuthored   bool
	ordinaryDeathAnimation     string
	corpseFadeDelay            time.Duration
	graphicsState              uint32
	replacementNoun            string
	replacementScale           float32
	rotation                   raknet.Vector3
	explosionEffectName        string
	isSimpleSwarmDeathEffect   bool
	deleteDelay                time.Duration
}

func destructibleDeathPresentation(
	snapshot zonenpc.Snapshot, physics zoneNounPhysics,
) (string, time.Duration) {
	instrument, isInstrument := zonenpc.InstrumentDeathProfile(snapshot.Plan.NounName)
	if isInstrument {
		return instrument.ImpactEffectName, time.Millisecond
	}
	if isCryosStalagmite(snapshot.Plan.NounName) {
		return "cryos_stalagmite_destruction_effect.ServerEventDef", 200 * time.Millisecond
	}
	if isFactoryPipe(snapshot.Plan.NounName) {
		return factoryBlastEffect, time.Millisecond
	}
	if strings.EqualFold(snapshot.Plan.NounName, "DEST_citadel_fuelcanister.Noun") {
		return factoryBlastEffect, time.Millisecond
	}
	if zonenpc.IsCryosGeyser(snapshot.Plan) {
		// CryosGeyserDeath retains the unblocked vent; no debris explosion.
		return "", time.Millisecond
	}
	if zonenpc.CryosACRemnantNoun(snapshot.Plan) != "" {
		return "cryos_acUnit_destruction_effect.ServerEventDef", time.Millisecond
	}
	if strings.EqualFold(snapshot.Plan.NounName, "DEST_citadel_factoryvent_boss.Noun") {
		// CitadelFactoryVentDeath keeps the dead vent and starts its flame cone.
		return "", time.Millisecond
	}
	if strings.EqualFold(snapshot.Plan.NounName, nightmareVineNounName) {
		return "effect_environment_nocturna_tree_death.ServerEventDef",
			destructibleSmallDeleteDelay
	}
	if strings.EqualFold(snapshot.Plan.NounName, campaignCorruptorPortalNounName) {
		return "scaldron_boss_portal_explosion_effect.ServerEventDef", time.Millisecond
	}
	if snapshot.Plan.NounName == "ZelemGravityOrb.Noun" {
		// GravityOrbPassive.Deactivate emits its fizzle and marks the orb
		// for deletion; it is not an ordinary exploding scenery fixture.
		return "gravity_orb_fizzle.ServerEventDef", time.Millisecond
	}
	plantEffectName := nocturnaPlantDeathEffect(snapshot.Plan.NounName)
	if plantEffectName != "" {
		return plantEffectName, nocturnaPlantDeleteDelay
	}
	if isToxicactus(snapshot.Plan.NounName) {
		return toxicactusDeathEffect, toxicactusDeleteDelay
	}
	scaldronDeath := scaldronPlantDeathPresentation(snapshot.Plan.NounName)
	if scaldronDeath.effectName != "" {
		// Both scripts emit their burst immediately. The large plant's dead
		// model is retained by campaignNPCDeathDefinition below.
		return scaldronDeath.effectName, time.Millisecond
	}
	if zonenpc.IsWarpTotem(snapshot.Plan) {
		return "scaldron_instrument_destruction_effect.ServerEventDef", time.Millisecond
	}
	if zonenpc.IsVerdanthTotem(snapshot.Plan) {
		// HeadstatueDeath emits the authored destruction event before leaving
		// the dead graphics state in place; the event owns its breaking sound.
		return "verdanth_headstatue_destruction_effect.ServerEventDef",
			destructibleSmallDeleteDelay
	}
	footprint := max(snapshot.Plan.NPCProfile.FootprintRadius, physics.FootprintRadius)
	halfWidth := max(
		(physics.BoundMaximum.X-physics.BoundMinimum.X)*0.5,
		(physics.BoundMaximum.Y-physics.BoundMinimum.Y)*0.5,
	)
	footprint = max(footprint, halfWidth)
	if footprint >= destructibleLargeFootprint {
		return destructibleLargeExplosion, destructibleLargeDeleteDelay
	}
	return destructibleSmallExplosion, destructibleSmallDeleteDelay
}

func marshalZoneNPCDamage(
	definition zoneNPCDeathDefinition, damageResult zoneNPCDamageResult,
	sourceObjectID uint32, damage float32, isCritical bool, sourceTime uint64,
	effectPool *attachedEffectPool,
) (zoneNPCDamagePublication, error) {
	if definition.objectID == 0 || !damageResult.isFound || sourceObjectID == 0 ||
		damage <= 0 || effectPool == nil {
		return zoneNPCDamagePublication{}, errors.New("invalid enemy damage publication")
	}
	target := campaignDeathTarget(definition)
	target.IsPeriodic = damageResult.isPeriodic
	target.HitDirection = sim.Position(damageResult.hitDirection)
	target.LandingDelay = damageResult.landingDelay
	publication, err := npcraknet.Damage(npcraknet.DamageRequest{
		Target:         target,
		SourceObjectID: sourceObjectID, HitPoint: damageResult.hitPoint,
		Damage: damage, SourceTime: sourceTime, EffectPool: effectPool,
		IsCritical: isCritical, IsDefeated: damageResult.isDefeated,
	})
	if err != nil {
		return zoneNPCDamagePublication{}, fmt.Errorf("damageProject: %w", err)
	}
	if damageResult.isDefeated {
		for index, instanceID := range definition.permanentModifierIDs {
			deletePacket, marshalErr := raknet.MarshalApplication(
				raknet.ModifierDeletedMessage{
					TargetID: definition.objectID, InstanceID: instanceID,
				},
			)
			if marshalErr != nil {
				return zoneNPCDamagePublication{},
					fmt.Errorf("defeatModifier[%d]: %w", index, marshalErr)
			}
			publication.Packet = append(publication.Packet, deletePacket)
		}
	}
	return zoneNPCDamagePublication{
		packets: publication.Packet, deathRun: publication.DeathRun,
	}, nil
}

func campaignNPCDeathDefinition(
	snapshot zonenpc.Snapshot, physics zoneNounPhysics,
) (zoneNPCDeathDefinition, error) {
	if snapshot.Plan.ObjectID == 0 || snapshot.Plan.NounName == "" ||
		!isFiniteCampaignPopulationPosition(snapshot.Plan.Position) {
		return zoneNPCDeathDefinition{}, errors.New(
			"invalid campaign enemy death definition",
		)
	}
	ordinaryDeathAnimation := physics.OrdinaryDeathAnimation
	deathPresentation, isDeathPresentationFound :=
		zonenpc.DeathPresentationForNoun(snapshot.Plan.NounName)
	if isDeathPresentationFound &&
		(ordinaryDeathAnimation == "" || deathPresentation.PresentationDuration > 0) {
		ordinaryDeathAnimation = deathPresentation.AnimationName
	}
	isFixture := snapshot.Plan.IsFixture
	isDestructor := zoneboss.IsFinalBossNoun(snapshot.Plan.NounName)
	profile := snapshot.Plan.NPCProfile
	isBoss := snapshot.Plan.IsBoss && !snapshot.Plan.IsCaptain
	if profile.IsClassKnown && !isFixture {
		isBoss = profile.NPCType == 2
		if profile.CreatureType <= 4 {
			physics.CreatureType = profile.CreatureType
			physics.IsCreatureTypeKnown = true
		}
	}
	if isDestructor {
		isFixture = false
	}
	detonation, isDetonationFound := zonenpc.BoomerDeathDetonationProfile(snapshot.Plan)
	if isDetonationFound {
		ordinaryDeathAnimation = detonation.AnimationName
	}
	graphicsState := uint32(0)
	explosionEffectName := ""
	deleteDelay := detonation.HitDelay
	if deathPresentation.DeleteDelay > 0 {
		deleteDelay = deathPresentation.DeleteDelay
	}
	if isFixture {
		graphicsState = util.HashID("dead")
		explosionEffectName, deleteDelay = destructibleDeathPresentation(
			snapshot, physics,
		)
	}
	deathAbility, isDeathAbilityFound := zonenpc.DeathAbilityForPlan(snapshot.Plan)
	if isDeathAbilityFound {
		ordinaryDeathAnimation = deathAbility.AnimationName
		deleteDelay = deathAbility.DeleteDelay
		if deathAbility.EffectName != "" {
			explosionEffectName = deathAbility.EffectName
			graphicsState = 0
		}
	}
	isNightmareVine := strings.EqualFold(snapshot.Plan.NounName, nightmareVineNounName)
	isGraviticRemnant := zonenpc.IsGraviticRemnant(snapshot.Plan)
	isVerdanthTotem := zonenpc.IsVerdanthTotem(snapshot.Plan)
	isWarpTotem := zonenpc.IsWarpTotem(snapshot.Plan)
	isCryosGeyser := zonenpc.IsCryosGeyser(snapshot.Plan)
	replacementNoun := zonenpc.CryosACRemnantNoun(snapshot.Plan)
	isBossVent := strings.EqualFold(snapshot.Plan.NounName, "DEST_citadel_factoryvent_boss.Noun")
	isPipe := isFactoryPipe(snapshot.Plan.NounName)
	if isCryosGeyser {
		graphicsState = 0
		if state := zonenpc.CryosGeyserDeathState(snapshot.Plan); state != "" {
			graphicsState = util.HashID(state)
		}
	}
	if replacementNoun != "" {
		graphicsState = util.HashID("dead")
	}
	isNocturnaPlant := isFixture && nocturnaPlantDeathEffect(snapshot.Plan.NounName) != ""
	isToxicactusPlant := isFixture && isToxicactus(snapshot.Plan.NounName)
	isStalagmite := isFixture && isCryosStalagmite(snapshot.Plan.NounName)
	scaldronDeath := scaldronPlantDeathPresentation(snapshot.Plan.NounName)
	isScaldronPlant := isFixture && scaldronDeath.effectName != ""
	isScaldronRemnantRetained := isFixture && scaldronDeath.isRemnantRetained
	if isNocturnaPlant || isToxicactusPlant || isStalagmite || (isScaldronPlant && !isScaldronRemnantRetained) {
		// The dedicated burst owns presentation; these authored death scripts
		// do not request a dead graphics state or creature death animation.
		graphicsState = 0
	}
	isIllusion := snapshot.Plan.OwnerObjectID != 0 && zonenpc.IsNashiraNoun(snapshot.Plan.NounName)
	if isIllusion {
		// Build 103 ShadowBossDeath marks owned copies for deletion immediately
		// and publishes a position-only simple swarm using the literal SPID.
		explosionEffectName = "shadow_boss_fake_death_effect"
		deleteDelay = 0
		graphicsState = 0
		deathPresentation.PresentationDuration = 0
	}
	permanentModifierIDs := make([]uint32, 0, 1+game.MaxCampaignNPCAffixCount)
	plan := snapshot.Plan
	if plan.IsCaptain || plan.IsElite || plan.IsBoss ||
		plan.BossIdentity.HasModifier(zonenpc.EliteModifierName) {
		permanentModifierIDs = append(permanentModifierIDs,
			zoneeffect.NounModifierInstanceID(plan.ObjectID))
	}
	if zonenpc.HasCryosBasicFieryPassive(plan) {
		permanentModifierIDs = append(permanentModifierIDs, zoneeffect.NounPassiveModifierInstanceID(plan.ObjectID))
	}
	if snapshot.IsBlastopodDeployed {
		permanentModifierIDs = append(permanentModifierIDs, zoneeffect.BlastopodStanceInstanceID(plan.ObjectID))
	}
	for affixIndex, affixName := range plan.BossIdentity.AffixNames {
		if affixName == "" {
			continue
		}
		instanceID, instanceErr := zoneeffect.NounAffixModifierInstanceID(
			plan.ObjectID, affixIndex,
		)
		if instanceErr != nil {
			return zoneNPCDeathDefinition{},
				fmt.Errorf("deathAffixInstance[%d]: %w", affixIndex, instanceErr)
		}
		permanentModifierIDs = append(permanentModifierIDs, instanceID)
	}
	definition := zoneNPCDeathDefinition{
		objectID:             snapshot.Plan.ObjectID,
		noun:                 snapshot.Plan.NounName,
		permanentModifierIDs: permanentModifierIDs,
		position: raknet.Vector3{
			X: snapshot.Plan.Position.X,
			Y: snapshot.Plan.Position.Y,
			Z: snapshot.Plan.Position.Z,
		},
		hitPoint:                 snapshot.HitPoint,
		creatureType:             physics.CreatureType,
		isCreatureTypeKnown:      physics.IsCreatureTypeKnown,
		isFixture:                isFixture,
		isBoss:                   isBoss || isDestructor,
		isRemnantRetained:        isNightmareVine || isGraviticRemnant || isVerdanthTotem || isWarpTotem || isCryosGeyser || isBossVent || isPipe || isScaldronRemnantRetained || replacementNoun != "",
		isImmediateDelete:        isIllusion,
		isCollisionRetained:      isGraviticRemnant || isBossVent || isWarpTotem || isVerdanthTotem || replacementNoun != "",
		isDeathAnimationAuthored: isDeathAbilityFound || isDetonationFound,
		isDeathAnimationSuppressed: (isDeathAbilityFound && deathAbility.AnimationName == "") ||
			isIllusion || isNightmareVine || isGraviticRemnant ||
			isVerdanthTotem || isWarpTotem || isCryosGeyser || isBossVent || isNocturnaPlant || isToxicactusPlant || isStalagmite || isPipe || isScaldronPlant || replacementNoun != "",
		ordinaryDeathAnimation: ordinaryDeathAnimation,
		corpseFadeDelay:        deathPresentation.PresentationDuration,
		graphicsState:          graphicsState,
		replacementNoun:        replacementNoun,
		replacementScale:       snapshot.Plan.RuntimeObjectScale(),
		rotation: raknet.Vector3{X: snapshot.Plan.Rotation.X,
			Y: snapshot.Plan.Rotation.Y, Z: snapshot.Plan.Rotation.Z},
		explosionEffectName:      explosionEffectName,
		isSimpleSwarmDeathEffect: isIllusion,
		deleteDelay:              deleteDelay,
	}
	if zonenpc.ArcturusRank(plan.NounName) != 0 && !isDeathAbilityFound {
		// Build 103 uses the ordinary death behavior for Arcturus's corpse.
		definition.corpseFadeDelay = 0
		definition.deleteDelay = 0
	}
	return withDopplerFakeDeath(snapshot, withExplodingTreeDeath(snapshot, withSmallFixtureDeath(snapshot, withMushroomDeath(snapshot, withMutationAgentDeath(snapshot, definition))))), nil
}

type campaignShockwaveStunExpiryStep struct {
	runtime        campaignDamageRuntime
	sessionKey     string
	generation     uint64
	targetObjectID uint32
	run            *campaignNPCModifierRun
}

func (s campaignShockwaveStunExpiryStep) produce() ([][]byte, error) {
	s.runtime.registry.mutex.Lock()
	peerSession, isFound := s.runtime.registry.sessions[s.sessionKey]
	isCurrent := isFound && peerSession.generation == s.generation &&
		peerSession.zone.NPCs() != nil && peerSession.campaignNPCModifiers[s.run.instanceID] == s.run
	if isCurrent {
		peerSession.zone.NPCs().ClearStunModifier(
			s.targetObjectID, s.run.instanceID,
		)
		peerSession.untrackCampaignNPCModifier(s.run)
		s.runtime.registry.sessions[s.sessionKey] = peerSession
	}
	s.runtime.registry.mutex.Unlock()
	isCreated, err := s.run.release(s.runtime.npc.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("shockwaveStunDeleteRelease: %w", err)
	}
	if !isCurrent || !isCreated {
		return nil, nil
	}
	packet, err := effectraknet.ModifierDelete(
		s.targetObjectID, s.run.instanceID,
	)
	if err != nil {
		return nil, fmt.Errorf("shockwaveStunDelete: %w", err)
	}
	return [][]byte{packet}, nil
}

func (r campaignDamageRuntime) publishShockwaveStuns(
	packet raknet.Packet, sessionKey string, generation uint64,
	sourceObjectID uint32, timestamp uint64, results []zoneability.AreaResult, duration time.Duration,
	debuffIncrease float32,
) ([][]byte, error) {
	if duration <= 0 {
		duration = campaignShockwaveStunDuration
	}
	duration, err := projectRecipientModifierDuration(duration, 1<<5, game.GameplayCreature{}, debuffIncrease)
	if err != nil {
		return nil, fmt.Errorf("shockwaveDuration: %w", err)
	}
	return r.publishNPCStuns(
		packet, sessionKey, generation, sourceObjectID, timestamp, results,
		util.HashID("EnergySentinelStun"), duration,
	)
}

func (r campaignDamageRuntime) publishNPCStuns(
	packet raknet.Packet, sessionKey string, generation uint64,
	sourceObjectID uint32, timestamp uint64, results []zoneability.AreaResult,
	modifierID uint32, duration time.Duration,
) ([][]byte, error) {
	r.registry.mutex.Lock()
	defer r.registry.mutex.Unlock()
	packets, err := r.publishNPCStunsLocked(packet, sessionKey, generation, sourceObjectID, timestamp, results, modifierID, duration)
	if err != nil {
		return packets, fmt.Errorf("stunPublish: %w", err)
	}
	return packets, nil
}

func (r campaignDamageRuntime) publishNPCStunsLocked(
	packet raknet.Packet, sessionKey string, generation uint64,
	sourceObjectID uint32, timestamp uint64, results []zoneability.AreaResult,
	modifierID uint32, duration time.Duration,
) ([][]byte, error) {
	if modifierID == 0 || duration <= 0 {
		return nil, errors.New("invalid NPC stun")
	}
	packets := make([][]byte, 0, len(results))
	for _, result := range results {
		if result.Damage.IsDefeated || result.Damage.IsDamageImmune {
			continue
		}
		if result.Damage.IsShieldStarted || result.Damage.IsTurtleStarted {
			member, isFound := r.registry.sessions[sessionKey]
			if isFound && member.generation == generation && member.zone != nil {
				target, isTargetFound := member.zone.NPCs().LiveNPC(result.Damage.ObjectID)
				if isTargetFound && target.BlocksControlModifier("stun", r.npc.now()) {
					r.registry.queueControlImmunityLocked(&member, sourceObjectID, result.Damage.ObjectID)
				}
			}
			continue
		}
		createPacket, err := r.admitNPCStunLocked(packet, sessionKey, generation,
			sourceObjectID, timestamp, result.Damage.ObjectID, modifierID, duration)
		if err != nil {
			return packets, fmt.Errorf("stunAdmission: %w", err)
		}
		if len(createPacket) != 0 {
			packets = append(packets, createPacket)
		}
	}
	return packets, nil
}

func (r campaignDamageRuntime) admitNPCStunLocked(
	packet raknet.Packet, sessionKey string, generation uint64,
	sourceObjectID uint32, timestamp uint64, targetID uint32,
	modifierID uint32, duration time.Duration,
) (createPacket []byte, err error) {
	member, isFound := r.registry.sessions[sessionKey]
	if !isFound || member.generation != generation || member.zone.NPCs() == nil {
		return nil, nil
	}
	npc := member.zone.NPCs()
	target, isTargetFound := npc.NPC(targetID)
	if !isTargetFound || target.IsDefeated {
		return nil, nil
	}
	at := r.npc.now()
	// Build 103 chunks 331, 549, 605, 815 and 901 mark these as hard controls.
	isHardControl := modifierID == util.HashID("PlasmaRandomModifier") || modifierID == util.HashID("EnergySentinelStun") ||
		modifierID == util.HashID("ShockModifier") || modifierID == util.HashID("FireRavagerStunModifier") ||
		modifierID == util.HashID("FireTempestStunModifier")
	var control zonenpc.PlayerControlAdmission
	if isHardControl {
		var isAdmitted bool
		control, isAdmitted = member.planHeroHardControl(sourceObjectID, targetID, at, duration)
		if !isAdmitted {
			r.registry.queueControlImmunityLocked(&member, sourceObjectID, targetID)
			return nil, nil
		}
		duration = control.Duration
	}
	duration = max(time.Millisecond, zonenpc.CrowdControlDuration(target.Plan, duration))
	expiresAt := at.Add(duration)
	run, err := newCampaignNPCModifierRun(r.npc.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("stunAllocate: %w", err)
	}
	defer func() {
		if len(createPacket) == 0 {
			_, releaseErr := run.release(r.npc.modifierPool)
			if releaseErr != nil {
				err = errors.Join(err, fmt.Errorf("stunRelease: %w", releaseErr))
			}
		}
	}()
	run.record = zoneeffect.Modifier{
		InstanceID: run.instanceID, GUID: modifierID, SourceObjectID: sourceObjectID,
		TargetObjectID: targetID, Kind: zoneeffect.ModifierKindDebuff,
		Duration: duration, ExpiresAt: expiresAt,
	}
	creation, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: sourceObjectID, TargetObjectID: targetID, ModifierID: modifierID,
		InstanceID: run.instanceID, Duration: duration, Timestamp: timestamp, IsBound: true,
	})
	if err != nil {
		return nil, fmt.Errorf("stunCreate: %w", err)
	}
	err = member.trackCampaignNPCModifier(run)
	if err != nil {
		return nil, fmt.Errorf("stunTrack: %w", err)
	}
	expiry := campaignShockwaveStunExpiryStep{
		runtime: r, sessionKey: sessionKey, generation: generation, targetObjectID: targetID, run: run,
	}
	cancel, err := scheduleNPCProducers(r.registry, packet,
		[]raknet.ScheduledPacketProducer{{Delay: duration, Produce: expiry.produce}})
	if err != nil {
		member.untrackCampaignNPCModifier(run)
		return nil, fmt.Errorf("stunSchedule: %w", err)
	}
	reaction, isAdmitted, err := r.registry.admitLaserControlModifierLocked(
		&member, sourceObjectID, targetID, run.instanceID, sim.AbilityStatusKindStun, at, expiresAt)
	if err != nil || !isAdmitted {
		cancel()
		member.untrackCampaignNPCModifier(run)
		if err != nil {
			return nil, fmt.Errorf("stunApply: %w", err)
		}
		return nil, nil
	}
	run.create()
	if isHardControl {
		npc.RecordPlayerControl(control)
	}
	r.registry.queueLaserControlReactionLocked(sessionKey, &member, reaction)
	return creation, nil
}

// reportOmittedHitStep records a follow-up of a hit that could not be applied.
// The damage is already committed when the follow-ups run, and the packets being
// collected are its only presentation. Giving up on them would leave an enemy
// standing on the client that is dead on the server, so a failed follow-up is
// skipped on its own and the rest of the hit is still delivered.
func (r campaignDamageRuntime) reportOmittedHitStep(
	step string, sourceObjectID uint32, targetObjectID uint32, err error,
) {
	if r.logger == nil {
		return
	}
	r.logger.Printf(
		"RakNet hit follow-up omitted step=%s source=%d target=%d: %v",
		step, sourceObjectID, targetObjectID, err,
	)
}

func (r campaignDamageRuntime) publishAreaResults(
	packet raknet.Packet, sessionKey string, generation uint64, sourceObjectID uint32,
	timestamp uint64, binding game.GameplayBinding, results []zoneability.AreaResult,
	transitions []campaignDamageTransition,
	effect func(zoneability.AreaResult) ([]byte, error), isEffectAfterDamage bool,
) ([][]byte, error) {
	packets := make([][]byte, 0, len(results)*3)
	for _, transition := range transitions {
		deathJobErr := r.npc.startCorruptorDeath(transition.corruptorDeath, timestamp)
		if deathJobErr != nil {
			return nil, fmt.Errorf("areaDeathJob: %w", deathJobErr)
		}
		err := r.npc.startCorruptorSecondAggro(transition.corruptorStageTwo, timestamp)
		if err != nil {
			return nil, fmt.Errorf("areaCinematic: %w", err)
		}
		defer r.npc.publishCorruptorSecondAggro(transition.corruptorStageTwo)
	}
	if len(results) == 0 {
		return packets, nil
	}
	stealthPackets, err := breakTrapperStealthForDamage(
		r.registry, sessionKey, generation, sourceObjectID,
	)
	if err != nil {
		return nil, fmt.Errorf("areaStealthBreak: %w", err)
	}
	packets = append(packets, stealthPackets...)
	statDelta := sporenet.PlayerStatDelta{}
	for _, result := range results {
		basicModifierPackets, basicModifierErr := r.applyBasicHitModifier(packet, sessionKey, generation, sourceObjectID, timestamp, result)
		if basicModifierErr != nil {
			return nil, fmt.Errorf("basicHitModifier: %w", basicModifierErr)
		}
		packets = append(packets, basicModifierPackets...)
		fireRavagerPackets, fireRavagerErr := r.applyFireRavagerStun(packet, sessionKey, generation, sourceObjectID, timestamp, result)
		if fireRavagerErr != nil {
			return nil, fmt.Errorf("areaFireRavagerStun: %w", fireRavagerErr)
		}
		packets = append(packets, fireRavagerPackets...)
		if effect != nil && !isEffectAfterDamage {
			effectPacket, err := effect(result)
			if err != nil {
				return nil, fmt.Errorf("areaEffect: %w", err)
			}
			if len(effectPacket) != 0 {
				packets = append(packets, effectPacket)
			}
		}
		if result.Damage.IsDamageImmune {
			err = r.projection.publishEnemyDamage(
				sessionKey, generation, zonenpc.DamageEvent{
					IsPeriodic:     result.Damage.IsPeriodic,
					SourceObjectID: sourceObjectID,
					TargetObjectID: result.Damage.ObjectID,
					Position:       result.Snapshot.Plan.Position,
					HitPoint:       result.Damage.HitPoint,
					IsDamageImmune: true,
				},
			)
			if err != nil {
				return nil, fmt.Errorf("areaImmuneProjection: %w", err)
			}
			continue
		}
		physics := r.npc.program.NPCDeathPhysics(result.Snapshot.Plan.NounName)
		beastPackets, beastErr := r.retireDefeatedBeastVulnerabilities(
			sessionKey, generation, result.Damage,
		)
		if beastErr != nil {
			return nil, fmt.Errorf("beastDeathModifier: %w", beastErr)
		}
		packets = append(packets, beastPackets...)
		basicRetirePackets, basicRetireErr := r.retireBasicHitModifiers(sessionKey, generation, result.Damage)
		if basicRetireErr != nil {
			return nil, fmt.Errorf("basicDeathModifier: %w", basicRetireErr)
		}
		packets = append(packets, basicRetirePackets...)
		definition, err := campaignNPCDeathDefinition(result.Snapshot, physics)
		if err != nil {
			return nil, fmt.Errorf("areaDeathDefinition: %w", err)
		}
		definition = withCriticalDeathAnimation(definition, physics, result.Definition, result.IsCritical, result.Damage.IsKnockback)
		publication := zoneNPCDamagePublication{}
		if result.Damage.IsDefeated {
			objectiveErr := r.projection.recordEnemyDamageObjective(
				sessionKey, generation, zonenpc.DamageEvent{
					SourceObjectID: sourceObjectID,
					TargetObjectID: result.Damage.ObjectID,
					Position:       result.Snapshot.Plan.Position,
					Damage:         result.Damage.Damage,
					HitPoint:       result.Damage.HitPoint,
					IsCritical:     result.IsCritical,
				},
			)
			if objectiveErr != nil {
				r.logger.Printf(
					"RakNet lethal damage objective omitted target=%d: %v",
					result.Damage.ObjectID, objectiveErr,
				)
			}
			publication, err = marshalZoneNPCDamage(
				definition,
				zoneNPCDamageResult{
					hitPoint:     result.Damage.HitPoint,
					hitDirection: result.Damage.HitDirection,
					isPeriodic:   result.Damage.IsPeriodic,
					landingDelay: max(result.Snapshot.LandingDelay(),
						r.registry.gravityLandingDelay(sessionKey, generation, result.Damage.ObjectID)),
					isDefeated: true, isFound: true,
				},
				sourceObjectID, result.Damage.ResolvedDamage, result.IsCritical,
				timestamp, r.effectPool,
			)
			if err != nil {
				return nil, fmt.Errorf("areaDamagePublish: %w", err)
			}
			// Initial native death packets are returned to the caller's committed
			// presentation owner; publishing them semantically here races that fanout.
			err = r.projection.recordEnemyDeathObjectives(
				sessionKey, generation, publication.deathRun.DrainProjection(),
			)
			if err != nil {
				publication.deathRun.Stop()
				return nil, fmt.Errorf("areaDeathProjection: %w", err)
			}
		} else {
			err = r.projection.publishEnemyDamage(
				sessionKey, generation, zonenpc.DamageEvent{
					IsPeriodic:     result.Damage.IsPeriodic,
					SourceObjectID: sourceObjectID,
					TargetObjectID: result.Damage.ObjectID,
					Position:       result.Snapshot.Plan.Position,
					Damage:         result.Damage.Damage,
					HitPoint:       result.Damage.HitPoint,
					IsCritical:     result.IsCritical,
				},
			)
			if err != nil {
				return nil, fmt.Errorf("areaDamageProjection: %w", err)
			}
		}
		packets = append(packets, publication.packets...)
		wakePackets, err := r.breakSleepingCloudOnDamage(
			sessionKey, generation, result.Damage.ObjectID,
			result.Definition.DescriptorMask,
		)
		if err != nil {
			return nil, fmt.Errorf("areaSleepBreak: %w", err)
		}
		packets = append(packets, wakePackets...)
		retaliationPackets, err := r.publishCryosBasicFieryRetaliation(
			packet, sessionKey, generation, sourceObjectID, timestamp, result,
		)
		if err != nil {
			return nil, fmt.Errorf("areaFieryRetaliation: %w", err)
		}
		packets = append(packets, retaliationPackets...)
		reflectionPackets, reflectionStatDelta, reflectionErr :=
			r.applyScaldronThornoReflection(
				sessionKey, generation, sourceObjectID, timestamp, result,
			)
		if reflectionErr != nil {
			return nil, fmt.Errorf("areaThornoReflection: %w", reflectionErr)
		}
		packets = append(packets, reflectionPackets...)
		statDelta.PVEDamageTaken += reflectionStatDelta.PVEDamageTaken
		supportPackets, supportStatDelta, supportErr := r.applyNPCSupportThorns(sessionKey, generation, sourceObjectID, timestamp, result)
		if supportErr != nil {
			return nil, fmt.Errorf("areaSupportThorns: %w", supportErr)
		}
		packets = append(packets, supportPackets...)
		statDelta.PVEDamageTaken += supportStatDelta.PVEDamageTaken
		thornsPackets, thornsStatDelta, thornsErr := r.applyAffixThorns(
			sessionKey, generation, timestamp, result.Damage.Thorns,
		)
		if thornsErr != nil {
			return nil, fmt.Errorf("areaAffixThorns: %w", thornsErr)
		}
		packets = append(packets, thornsPackets...)
		statDelta.PVEDamageTaken += thornsStatDelta.PVEDamageTaken
		err = r.reserveQuantumStateReaction(
			sessionKey, generation, sourceObjectID,
			result.Damage.ObjectID, timestamp,
		)
		if err != nil {
			return nil, fmt.Errorf("areaQuantumState: %w", err)
		}
		if effect != nil && isEffectAfterDamage {
			effectPacket, err := effect(result)
			if err != nil {
				return nil, fmt.Errorf("areaEffect: %w", err)
			}
			if len(effectPacket) != 0 {
				packets = append(packets, effectPacket)
			}
		}
		if publication.deathRun != nil {
			deathRun := publication.deathRun
			err = r.npc.scheduleEnemyDeath(
				packet, sessionKey, generation, result.Damage.ObjectID, deathRun,
			)
			if err != nil {
				deathRun.Stop()
				return nil, fmt.Errorf("areaDeathSchedule: %w", err)
			}
		}
		if result.Damage.IsDefeated {
			defeatedEnemy := result.Snapshot
			defeatedEnemy.IsDefeated = true
			lootPackets, err := r.npc.spawnLoot(
				sessionKey, generation, defeatedEnemy, timestamp,
			)
			if err != nil {
				return nil, fmt.Errorf("areaLoot: %w", err)
			}
			packets = append(packets, lootPackets...)
			refreshPackets, refreshErr := r.refreshArborealMightOnDeath(
				sessionKey, generation, result.Snapshot.Plan.Position, timestamp,
			)
			if refreshErr != nil {
				return nil, fmt.Errorf("areaArborealRefresh: %w", refreshErr)
			}
			packets = append(packets, refreshPackets...)
			charmPackets, charmErr := r.applyVoodooCharmKill(
				sessionKey, generation, sourceObjectID,
			)
			if charmErr != nil {
				r.logger.Printf(
					"Jinx passive recovery skipped source=%d: %v",
					sourceObjectID, charmErr,
				)
			} else {
				packets = append(packets, charmPackets...)
			}
		}
		poisonPackets, poisonErr := r.applyPoisonRavagerPassive(
			packet, sessionKey, generation, sourceObjectID, timestamp, result,
		)
		if poisonErr != nil {
			r.logger.Printf(
				"Viper passive poison skipped source=%d target=%d: %v",
				sourceObjectID, result.Damage.ObjectID, poisonErr,
			)
		} else {
			packets = append(packets, poisonPackets...)
		}
		hitPoisonPackets, hitPoisonErr := r.applyHeroHitPoison(
			packet, sessionKey, generation, sourceObjectID, timestamp, result,
		)
		if hitPoisonErr != nil {
			r.logger.Printf(
				"Hero hit poison skipped source=%d target=%d: %v",
				sourceObjectID, result.Damage.ObjectID, hitPoisonErr,
			)
		} else {
			packets = append(packets, hitPoisonPackets...)
		}
		vulnerabilityPackets, vulnerabilityErr := r.applyHeroEnergyVulnerability(
			packet, sessionKey, generation, sourceObjectID, timestamp, result,
		)
		if vulnerabilityErr != nil {
			r.logger.Printf(
				"Hero energy vulnerability skipped source=%d target=%d: %v",
				sourceObjectID, result.Damage.ObjectID, vulnerabilityErr,
			)
		} else {
			packets = append(packets, vulnerabilityPackets...)
		}
		statDelta.PVEDamageDealt += float64(result.Damage.Damage)
		if result.Damage.IsDefeated {
			if result.Snapshot.Plan.IsBoss {
				statDelta.PVEBossKill++
			} else if result.Snapshot.Plan.IsCaptain || result.Snapshot.Plan.IsElite {
				statDelta.PVESpecialKill++
			} else {
				statDelta.PVEMinionKill++
			}
		}
	}
	for _, transition := range transitions {
		transitionPackets, err := r.publishTransition(
			packet, sessionKey, generation, transition, timestamp,
		)
		if err != nil {
			return nil, fmt.Errorf("areaTransitionPublish: %w", err)
		}
		packets = append(packets, transitionPackets...)
	}
	err = r.npc.stats.Record(context.Background(), binding, statDelta)
	if err != nil {
		return nil, fmt.Errorf("areaStats: %w", err)
	}
	if binding.Mode == game.ModeChain {
		alertPackets, alertErr := r.projectileHitAlerts(packet, sessionKey, generation, sourceObjectID, timestamp, results)
		if alertErr != nil {
			r.logger.Printf("Campaign projectile alert failed source=%d: %v", sourceObjectID, alertErr)
		}
		packets = append(packets, alertPackets...)
	}
	return packets, nil
}

func (r campaignDamageRuntime) publishCryosBasicFieryRetaliation(
	packet raknet.Packet, sessionKey string, generation uint64,
	sourceObjectID uint32, timestamp uint64, result zoneability.AreaResult,
) ([][]byte, error) {
	if result.Definition.DescriptorMask&1 == 0 || result.Damage.Damage <= 0 ||
		result.Damage.IsDamageImmune || result.Damage.IsDefeated {
		return nil, nil
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil
	target, isTargetFound := zone.NPCTarget{}, false
	if isCurrent {
		target, isTargetFound = peerSession.zone.NPCTarget(sourceObjectID)
	}
	r.registry.mutex.RUnlock()
	if !isCurrent || !isTargetFound || target.HitPoint <= 0 {
		return nil, nil
	}
	retaliator := result.Snapshot
	retaliator.HitPoint = result.Damage.HitPoint
	retaliator.IsDefeated = result.Damage.IsDefeated
	plan, isPlanned := zonenpc.PlanCryosBasicFieryRetaliation(
		retaliator, sourceObjectID, target.Position,
	)
	if !isPlanned {
		return nil, nil
	}
	packets, err := r.npc.applyCampaignNPCPoison(
		packet, sessionKey, generation, plan, timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("fieryRetaliationApply: %w", err)
	}
	return packets, nil
}

type campaignCatalystUnlockStep struct {
	runtime    campaignDamageRuntime
	sessionKey string
	generation uint64
	run        *unlockraknet.CatalystRun
	source     sim.Position
	deadline   time.Duration
}

func (s campaignCatalystUnlockStep) produce() ([][]byte, error) {
	s.runtime.registry.mutex.Lock()
	peerSession, isFound := s.runtime.registry.sessions[s.sessionKey]
	isCurrent := isFound && peerSession.generation == s.generation &&
		peerSession.campaignUnlockPresentationSession().Catalyst() == s.run
	if !isCurrent {
		s.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	batch, err := s.run.Advance(context.Background(), s.deadline)
	if err != nil {
		s.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf(
			"transitionCatalystAdvance[%s]: %w", s.deadline, err,
		)
	}
	packet, err := peerSession.materializeCampaignCatalystUnlock(
		batch, s.source, s.deadline,
	)
	if err != nil {
		s.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf(
			"transitionCatalystMaterialize[%s]: %w", s.deadline, err,
		)
	}
	if s.deadline == zoneunlock.CatalystFinalDeadline {
		peerSession.campaignUnlockPresentationSession().ClearCatalyst(s.run)
		s.run.SetCancel(nil)
	}
	s.runtime.registry.sessions[s.sessionKey] = peerSession
	s.runtime.registry.mutex.Unlock()
	return packet, nil
}

type campaignCatalystUnlockFailure struct {
	runtime    campaignDamageRuntime
	sessionKey string
	generation uint64
	run        *unlockraknet.CatalystRun
}

func (f campaignCatalystUnlockFailure) handle(_ error) {
	f.runtime.registry.mutex.Lock()
	peerSession, isFound := f.runtime.registry.sessions[f.sessionKey]
	isCurrent := isFound && peerSession.generation == f.generation &&
		peerSession.campaignUnlockPresentationSession().Catalyst() == f.run
	if isCurrent {
		peerSession.campaignUnlockPresentationSession().ClearCatalyst(f.run)
		f.runtime.registry.sessions[f.sessionKey] = peerSession
	}
	f.runtime.registry.mutex.Unlock()
	if isCurrent {
		f.run.Stop()
	}
}

type campaignOverdriveUnlockStep struct {
	runtime    campaignDamageRuntime
	sessionKey string
	generation uint64
	run        *unlockraknet.Run
	deadline   time.Duration
}

func (s campaignOverdriveUnlockStep) produce() ([][]byte, error) {
	s.runtime.registry.mutex.Lock()
	peerSession, isFound := s.runtime.registry.sessions[s.sessionKey]
	isCurrent := isFound && peerSession.generation == s.generation &&
		peerSession.campaignUnlockPresentationSession().Overdrive() == s.run
	if !isCurrent {
		s.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	packet, err := s.run.Advance(context.Background(), s.deadline)
	if err != nil {
		s.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf(
			"transitionOverdriveAdvance[%s]: %w", s.deadline, err,
		)
	}
	if s.deadline == zoneunlock.OverdriveFinalDeadline {
		peerSession.campaignUnlockPresentationSession().ClearOverdrive(s.run)
		s.run.SetCancel(nil)
	}
	s.runtime.registry.sessions[s.sessionKey] = peerSession
	s.runtime.registry.mutex.Unlock()
	return packet, nil
}

type campaignOverdriveUnlockFailure struct {
	runtime    campaignDamageRuntime
	sessionKey string
	generation uint64
	run        *unlockraknet.Run
}

func (f campaignOverdriveUnlockFailure) handle(_ error) {
	f.runtime.registry.mutex.Lock()
	peerSession, isFound := f.runtime.registry.sessions[f.sessionKey]
	isCurrent := isFound && peerSession.generation == f.generation &&
		peerSession.campaignUnlockPresentationSession().Overdrive() == f.run
	if isCurrent {
		peerSession.campaignUnlockPresentationSession().ClearOverdrive(f.run)
		f.runtime.registry.sessions[f.sessionKey] = peerSession
	}
	f.runtime.registry.mutex.Unlock()
	if isCurrent {
		f.run.Stop()
	}
}

type campaignDamageRuntime struct {
	activationID uint64
	registry     *gameplaySessionRegistry
	npc          campaignNPCActionRuntime
	projection   gameplayProjectionRuntime
	effectPool   *attachedEffectPool
	gameplayJoin *game.GameplayJoin
	logger       *log.Logger
}

type campaignCompanionAttackStep struct {
	runtime          campaignDamageRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	sourceTime       uint64
	plan             zonecompanion.Attack
	start            summonCompanionAttackStart
	ability          sim.AbilityDefinition
	criticalNounID   uint32
	isBeast          bool
	isPlasmaSentinel bool
	isCampaignBot    bool
}

type campaignCompanionPursuitStep struct {
	runtime    campaignDamageRuntime
	packet     raknet.Packet
	sessionKey string
	generation uint64
	sourceTime uint64
	plan       zonecompanion.Pursuit
	elapsed    time.Duration
}

func applyCompanionAttackBuff(
	ability sim.AbilityDefinition, plan zonecompanion.Attack,
) sim.AbilityDefinition {
	damageScale := 1 + plan.DamageBuff + plan.EnergyDamageBuff
	flatDamage := companionDirectAttackBonus(ability, plan.DirectAttackDamage)
	ability.MinimumDamage = max(0, ability.MinimumDamage*damageScale+flatDamage)
	ability.MaximumDamage = max(0, ability.MaximumDamage*damageScale+flatDamage)
	attackScale := max(float32(0.05), 1+plan.AttackSpeed)
	ability.HitDelay = time.Duration(float64(ability.HitDelay) / float64(attackScale))
	ability.ReleaseDelay = time.Duration(
		float64(ability.ReleaseDelay) / float64(attackScale),
	)
	ability.Cooldown = time.Duration(float64(ability.Cooldown) / float64(attackScale))
	return ability
}

func companionDirectAttackBonus(ability sim.AbilityDefinition, flatDamage float32) float32 {
	if ability.DescriptorMask&(4|4096) != 0 {
		return 0
	}
	return flatDamage
}

func (r campaignDamageRuntime) startCompanionAttacks(
	packet raknet.Packet, sessionKey string, generation uint64, sourceTime uint64,
) ([][]byte, error) {
	if packet.ScheduleGroup == nil && packet.ScheduleGroupResult == nil {
		return nil, errors.New("companion schedule unavailable")
	}
	packets := make([][]byte, 0)
	fieldPackets, err := r.startFieldMedicDroneAttack(
		packet, sessionKey, generation, sourceTime,
	)
	if err != nil {
		return nil, fmt.Errorf("fieldMedicCompanion: %w", err)
	}
	packets = append(packets, fieldPackets...)
	fireTempestPackets, err := r.startFireTempestPetAttack(
		packet, sessionKey, generation, sourceTime,
	)
	if err != nil {
		return nil, fmt.Errorf("fireTempestCompanion: %w", err)
	}
	packets = append(packets, fireTempestPackets...)
	plasmaPackets, err := r.startPlasmaSentinelPetAttack(
		packet, sessionKey, generation, sourceTime,
	)
	if err != nil {
		return nil, fmt.Errorf("plasmaSentinelCompanion: %w", err)
	}
	packets = append(packets, plasmaPackets...)
	beastPackets, err := r.startBeastPetAttack(
		packet, sessionKey, generation, sourceTime,
	)
	if err != nil {
		return nil, fmt.Errorf("beastCompanion: %w", err)
	}
	packets = append(packets, beastPackets...)
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.sagePassive != nil && peerSession.zone != nil &&
		peerSession.zone.Companion() != nil && peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.Unlock()
		return packets, nil
	}
	ability := r.npc.program.SupportHealerPetBasic
	damageRange, err := peerSession.sagePetDamageRange(ability)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("companionDamageRange: %w", err)
	}
	ability.MinimumDamage = damageRange.Minimum
	ability.MaximumDamage = damageRange.Maximum
	objectIDs := peerSession.sageCompanionObjectIDs(
		r.npc.program.SupportHealerPassive.CompanionNoun,
	)
	targets := peerSession.zone.NPCs().PetTargets()
	at := r.npc.now()
	starts := make([]campaignCompanionAttackStep, 0, len(objectIDs))
	for _, objectID := range objectIDs {
		plan, isReserved, reserveErr := r.registry.reserveCompanionAttackWithAuraLocked(
			peerSession, peerSession.zone.Companion(), objectID, targets, ability.Range, at, ability.Cooldown,
		)
		if reserveErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("companionReserve[%d]: %w", objectID, reserveErr)
		}
		if !isReserved {
			continue
		}
		actorAbility := applyCompanionAttackBuff(ability, plan)
		activation := peerSession.sagePassiveActivations[plan.ObjectID]
		activation.Position = raknet.Vector3{
			X: plan.Position.X, Y: plan.Position.Y, Z: plan.Position.Z,
		}
		start, startErr := newSummonCompanionAttack(summonCompanionAttackInput{
			Ability: actorAbility, CompanionID: plan.ObjectID,
			TargetID: plan.TargetObjectID,
			Companion: sim.Position{
				X: plan.Position.X, Y: plan.Position.Y, Z: plan.Position.Z,
			},
			Target: sim.Position{
				X: plan.TargetPosition.X, Y: plan.TargetPosition.Y,
				Z: plan.TargetPosition.Z,
			},
			TargetHitPoint: plan.TargetHitPoint,
			Damage:         actorAbility.MinimumDamage, SourceTime: sourceTime,
			CenterRange: plan.CenterRange, StartedAt: r.npc.now(),
		})
		if startErr != nil {
			for _, current := range starts {
				current.start.Run.Stop()
				peerSession.zone.Companion().ReleaseAttack(
					current.plan.ObjectID, current.plan.TargetObjectID,
				)
			}
			peerSession.zone.Companion().ReleaseAttack(
				plan.ObjectID, plan.TargetObjectID,
			)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("companionStart[%d]: %w", plan.ObjectID, startErr)
		}
		activation.Attack = start.Run
		activation.TargetObjectID = plan.TargetObjectID
		activation.CooldownEnd = plan.CooldownEnd
		peerSession.sagePassiveActivations[plan.ObjectID] = activation
		step := campaignCompanionAttackStep{
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, sourceTime: sourceTime,
			plan: plan, start: start, ability: actorAbility,
			criticalNounID: util.HashID("HelperMelee"),
		}
		starts = append(starts, step)
	}
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	for _, step := range starts {
		err = step.schedule()
		if err != nil {
			r.logger.Printf(
				"RakNet campaign companion attack schedule rejected for %s/%d: %v",
				sessionKey, step.plan.ObjectID, err,
			)
			continue
		}
		packets = append(packets, step.start.Packet...)
	}
	pursuitPackets, err := r.startCompanionPursuits(
		packet, sessionKey, generation, sourceTime,
	)
	if err != nil {
		return nil, fmt.Errorf("companionPursuit: %w", err)
	}
	packets = append(packets, pursuitPackets...)
	return packets, nil
}

func (r campaignDamageRuntime) startCompanionPursuits(
	packet raknet.Packet, sessionKey string, generation uint64, sourceTime uint64,
) ([][]byte, error) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.sagePassive != nil && peerSession.zone != nil &&
		peerSession.zone.Companion() != nil && peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	objectIDs := peerSession.sageCompanionObjectIDs(
		r.npc.program.SupportHealerPassive.CompanionNoun,
	)
	targets := peerSession.zone.NPCs().PetTargets()
	plans := make([]zonecompanion.Pursuit, 0, len(objectIDs))
	for _, objectID := range objectIDs {
		plan, isReserved, err := peerSession.zone.Companion().ReserveActorPursuit(
			objectID, targets, r.npc.program.SupportHealerPetBasic.Range,
			r.npc.program.SupportHealerPetAggroRange,
			zonecompanion.CompatibilityMovementSpeed,
			r.npc.now(),
		)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("pursuitReserve[%d]: %w", objectID, err)
		}
		if isReserved {
			plans = append(plans, plan)
		}
	}
	r.registry.mutex.Unlock()
	packets := make([][]byte, 0, len(plans))
	for _, plan := range plans {
		pursuitPackets, marshalErr := companionraknet.Pursuit(plan)
		if marshalErr != nil {
			r.cancelCompanionPursuit(
				sessionKey, generation, plan.ObjectID, plan.TargetObjectID,
				plan.Position, plan.Revision,
			)
			return nil, fmt.Errorf("pursuitMarshal[%d]: %w", plan.ObjectID, marshalErr)
		}
		step := campaignCompanionPursuitStep{
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, sourceTime: sourceTime, plan: plan,
		}
		scheduleErr := step.schedule()
		if scheduleErr != nil {
			r.logger.Printf(
				"RakNet campaign companion pursuit schedule rejected for %s/%d: %v",
				sessionKey, plan.ObjectID, scheduleErr,
			)
			continue
		}
		packets = append(packets, pursuitPackets...)
	}
	return packets, nil
}

func (e campaignCompanionPursuitStep) schedule() error {
	delay, isCurrent := e.remaining()
	if !isCurrent {
		return nil
	}
	e.elapsed += delay
	producers := e.runtime.registry.producerGuard.scheduledProducers(
		e.sessionKey, []raknet.ScheduledPacketProducer{{
			Delay: delay, Produce: e.arrive,
		}},
	)
	var err error
	if e.packet.ScheduleGroupResult != nil {
		_, err = e.packet.ScheduleGroupResult(producers, e.fail)
	} else if e.packet.ScheduleGroup != nil {
		_, err = e.packet.ScheduleGroup(producers)
	} else {
		err = errors.New("schedule unavailable")
	}
	if err != nil {
		e.fail(err)
		return fmt.Errorf("schedule: %w", err)
	}
	return nil
}

func (e campaignCompanionPursuitStep) arrive() ([][]byte, error) {
	remaining, isCurrent := e.remaining()
	if !isCurrent {
		return nil, nil
	}
	if remaining > 0 {
		err := e.schedule()
		if err != nil {
			return nil, fmt.Errorf("arrivalSchedule: %w", err)
		}
		return nil, nil
	}
	isReleased := e.runtime.releaseCompanionPursuit(
		e.sessionKey, e.generation, e.plan.ObjectID, e.plan.TargetObjectID,
		e.plan.Revision,
	)
	if !isReleased {
		return nil, nil
	}
	timestamp := e.sourceTime +
		uint64(e.elapsed/time.Millisecond)
	npcPackets, err := e.runtime.refreshNPCTargets(
		e.packet, e.sessionKey, e.generation, timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("companionArrivalTarget: %w", err)
	}
	companionPackets, err := e.runtime.startCompanionAttacks(
		e.packet, e.sessionKey, e.generation,
		timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("companionArrivalAttack: %w", err)
	}
	return append(npcPackets, companionPackets...), nil
}

func (e campaignCompanionPursuitStep) remaining() (time.Duration, bool) {
	e.runtime.registry.mutex.RLock()
	defer e.runtime.registry.mutex.RUnlock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || peerSession.generation != e.generation ||
		peerSession.zone == nil || peerSession.zone.Companion() == nil {
		return 0, false
	}
	return peerSession.zone.Companion().PursuitRemaining(
		e.plan.ObjectID, e.plan.Revision, e.runtime.npc.now(),
	)
}

func (e campaignCompanionPursuitStep) fail(scheduleErr error) {
	isReleased := e.runtime.cancelCompanionPursuit(
		e.sessionKey, e.generation, e.plan.ObjectID, e.plan.TargetObjectID,
		e.plan.Position, e.plan.Revision,
	)
	if !isReleased {
		return
	}
	e.runtime.logger.Printf(
		"RakNet campaign companion pursuit stopped after schedule failure for %s/%d: %v",
		e.sessionKey, e.plan.ObjectID, scheduleErr,
	)
}

func (r campaignDamageRuntime) cancelCompanionPursuit(
	sessionKey string, generation uint64,
	objectID uint32, targetObjectID uint32, position game.Vec3, revision uint64,
) bool {
	r.registry.mutex.Lock()
	defer r.registry.mutex.Unlock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if !isFound || peerSession.generation != generation ||
		peerSession.zone == nil || peerSession.zone.Companion() == nil {
		return false
	}
	return peerSession.zone.Companion().CancelPursuit(
		objectID, targetObjectID, position, revision,
	)
}

func (r campaignDamageRuntime) releaseCompanionPursuit(
	sessionKey string, generation uint64,
	objectID uint32, targetObjectID uint32, revision uint64,
) bool {
	r.registry.mutex.Lock()
	defer r.registry.mutex.Unlock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if !isFound || peerSession.generation != generation ||
		peerSession.zone == nil || peerSession.zone.Companion() == nil {
		return false
	}
	return peerSession.zone.Companion().ReleasePursuit(
		objectID, targetObjectID, revision,
	)
}

func (r campaignDamageRuntime) refreshNPCTargets(
	packet raknet.Packet, sessionKey string, generation uint64, timestamp uint64,
) ([][]byte, error) {
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.zone != nil
	var campaignZone *zone.Zone
	if isCurrent {
		campaignZone = peerSession.zone
	}
	r.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	acquired, err := campaignZone.RefreshNPCTargets()
	if err != nil {
		return nil, fmt.Errorf("npcTargetRefresh: %w", err)
	}
	plans := make([]zonenpc.SpawnPlan, 0, len(acquired))
	for _, npc := range acquired {
		plans = append(plans, npc.Plan)
	}
	packets, err := r.npc.scheduleFirstActions(
		packet, sessionKey, generation, plans, timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("npcTargetSchedule: %w", err)
	}
	return packets, nil
}

func (e campaignCompanionAttackStep) schedule() error {
	ability := e.ability
	if !e.runtime.registry.setCompanionAttackRelease(e.sessionKey, e.generation,
		e.plan.ObjectID, e.plan.TargetObjectID, e.start.CooldownEnd.Add(ability.ReleaseDelay-ability.Cooldown)) {
		return errors.New("companion release unavailable")
	}
	repeatDelay := max(ability.ReleaseDelay, ability.Cooldown)
	producers := e.runtime.registry.producerGuard.scheduledProducers(
		e.sessionKey, []raknet.ScheduledPacketProducer{
			{
				Delay:   ability.HitDelay,
				Produce: e.hit,
			},
			{
				Delay:   ability.ReleaseDelay,
				Produce: e.release,
			},
			{
				Delay:   repeatDelay,
				Produce: e.repeat,
			},
		},
	)
	var cancel raknet.CancelSchedule
	var err error
	if e.packet.ScheduleGroupResult != nil {
		cancel, err = e.packet.ScheduleGroupResult(producers, e.fail)
	} else {
		cancel, err = e.packet.ScheduleGroup(producers)
	}
	if err != nil {
		e.fail(err)
		return fmt.Errorf("schedule: %w", err)
	}
	e.start.Run.SetCancel(cancel)
	return nil
}

func (e campaignCompanionAttackStep) repeat() ([][]byte, error) {
	if e.isCampaignBot {
		return nil, nil
	}
	ability := e.ability
	repeatDelay := max(ability.ReleaseDelay, ability.Cooldown)
	if e.isBeast {
		return e.runtime.startBeastPetAttack(
			e.packet, e.sessionKey, e.generation,
			e.sourceTime+uint64(repeatDelay/time.Millisecond),
		)
	}
	if e.isPlasmaSentinel {
		return e.runtime.startPlasmaSentinelPetAttack(
			e.packet, e.sessionKey, e.generation,
			e.sourceTime+uint64(repeatDelay/time.Millisecond),
		)
	}
	return e.runtime.startCompanionAttacks(
		e.packet, e.sessionKey, e.generation,
		e.sourceTime+uint64(repeatDelay/time.Millisecond),
	)
}

func (e campaignCompanionAttackStep) hit() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	activation, isActivationFound :=
		peerSession.sagePassiveActivations[e.plan.ObjectID]
	companion, isCompanionFound := zonecompanion.Actor{}, false
	if isFound && peerSession.zone != nil {
		companion, isCompanionFound =
			peerSession.zone.Companion().Snapshot(e.plan.ObjectID)
	}
	isCurrent := isFound && peerSession.generation == e.generation &&
		isActivationFound && activation.Attack == e.start.Run &&
		isCompanionFound && companion.HitPoint > 0
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	target, isTargetFound := peerSession.zone.NPCs().NPC(e.plan.TargetObjectID)
	isHitValid := isTargetFound && zoneability.IsHostileTarget(target) &&
		companion.Position.Sub(target.Plan.Position).Length() <= e.plan.CenterRange
	damage := e.ability.MinimumDamage
	isCritical := false
	if isHitValid {
		selectedDamage, damageErr := sim.SelectRankDamage(
			peerSession.zone.NPCRandom(),
			sim.DamageRange{
				Minimum: e.ability.MinimumDamage,
				Maximum: e.ability.MaximumDamage,
			},
		)
		if damageErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("damageSelect: %w", damageErr)
		}
		damage = selectedDamage
		profile, isProfileFound := e.runtime.npc.program.NonPlayerCritical[e.criticalNounID]
		if companion.MirroredAttributes.IsMirrored {
			profile.Rating = companion.MirroredAttributes.CriticalRating
			isProfileFound = true
		}
		if isProfileFound || e.runtime.npc.program.Critical.DamageBonus == 0 {
			critical, criticalErr := resolveCompanionCritical(
				peerSession.zone.NPCRandom(), profile,
				e.runtime.npc.program.Critical, damage, peerSession.binding.Difficulty, e.isCampaignBot,
			)
			if criticalErr != nil {
				e.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("criticalResolve: %w", criticalErr)
			}
			damage = critical.Damage
			isCritical = critical.IsCritical
		}
	}
	targetPosition := e.plan.TargetPosition
	targetHitPoint := e.plan.TargetHitPoint
	if isTargetFound {
		targetPosition = target.Plan.Position
		targetHitPoint = target.HitPoint
	}
	facing := targetPosition.Sub(companion.Position)
	facingLength := facing.Length()
	if facingLength > 0 {
		facing = facing.Scale(1 / facingLength)
	}
	err := e.start.Run.PrepareHit(
		isHitValid, max(targetHitPoint, damage), damage, isCritical,
		sim.Position{
			X: targetPosition.X, Y: targetPosition.Y, Z: targetPosition.Z,
		},
		sim.Position{X: facing.X, Y: facing.Y, Z: facing.Z},
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("hitPrepare: %w", err)
	}
	result := zonenpc.DamageResult{}
	transition := campaignDamageTransition{}
	vulnerabilityPackets := [][]byte(nil)
	vulnerabilityChange := beastPetVulnerabilityChange{}
	if isHitValid {
		vulnerabilityPackets, vulnerabilityChange, err = e.applyBeastPetVulnerabilityLocked(peerSession)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("beastHitModifier: %w", err)
		}
		result, err = peerSession.zone.NPCs().Hit(zonenpc.HitRequest{
			SourceObjectID: e.plan.ObjectID, TargetObjectID: e.plan.TargetObjectID, Damage: damage,
			SourcePosition: &companion.Position, Metadata: zoneability.NPCDamageMetadata(e.ability),
		})
		if err == nil {
			transition, err = peerSession.applyCampaignDamageTransition(result)
		}
		if err != nil {
			rollbackErr := vulnerabilityChange.rollback()
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("damageCommit: %w", errors.Join(err, rollbackErr))
		}
		vulnerabilityChange.commit()
	}
	binding := peerSession.binding
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	packets, err := e.start.Run.Advance(
		context.Background(), e.start.Run.HitDeadline(),
	)
	if err != nil {
		return nil, fmt.Errorf("hitAdvance: %w", err)
	}
	packets = summonCompanionPresentationPackets(packets)
	if !isHitValid {
		return packets, nil
	}
	packets = append(packets, vulnerabilityPackets...)
	resultPackets, err := e.runtime.publishAreaResults(
		e.packet, e.sessionKey, e.generation, e.plan.ObjectID,
		e.sourceTime+uint64(
			e.ability.HitDelay/time.Millisecond,
		),
		binding, []zoneability.AreaResult{{
			Snapshot: target, Damage: result, IsCritical: isCritical,
			Definition: e.ability,
		}},
		[]campaignDamageTransition{transition}, nil, false,
	)
	if err != nil {
		return nil, fmt.Errorf("damagePublish: %w", err)
	}
	return append(packets, resultPackets...), nil
}

func (e campaignCompanionAttackStep) release() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	activation, isActivationFound :=
		peerSession.sagePassiveActivations[e.plan.ObjectID]
	isCurrent := isFound && peerSession.generation == e.generation &&
		isActivationFound && activation.Attack == e.start.Run
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	packets, err := e.start.Run.Advance(
		context.Background(), e.start.Run.ReleaseDeadline(),
	)
	if err == nil {
		e.start.Run.ClearCancel()
		activation.Attack = nil
		activation.TargetObjectID = 0
		peerSession.sagePassiveActivations[e.plan.ObjectID] = activation
		peerSession.zone.Companion().ReleaseAttack(
			e.plan.ObjectID, e.plan.TargetObjectID,
		)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("releaseAdvance: %w", err)
	}
	return packets, nil
}

func (e campaignCompanionAttackStep) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	activation, isActivationFound :=
		peerSession.sagePassiveActivations[e.plan.ObjectID]
	isCurrent := isFound && peerSession.generation == e.generation &&
		isActivationFound && activation.Attack == e.start.Run
	if isCurrent {
		e.start.Run.ClearCancel()
		activation.Attack = nil
		activation.TargetObjectID = 0
		peerSession.sagePassiveActivations[e.plan.ObjectID] = activation
		peerSession.zone.Companion().ReleaseAttack(
			e.plan.ObjectID, e.plan.TargetObjectID,
		)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return
	}
	e.start.Run.Stop()
	e.runtime.logger.Printf(
		"RakNet campaign companion attack stopped after schedule failure for %s/%d: %v",
		e.sessionKey, e.plan.ObjectID, scheduleErr,
	)
}

func (r campaignDamageRuntime) publishTransition(
	packet raknet.Packet, sessionKey string, generation uint64,
	transition campaignDamageTransition, timestamp uint64,
) ([][]byte, error) {
	deathJobErr := r.npc.startCorruptorDeath(transition.corruptorDeath, timestamp)
	if deathJobErr != nil {
		return nil, fmt.Errorf("transitionDeathJob: %w", deathJobErr)
	}
	// Retain accepted interwave work before unrelated presentation can fail.
	if transition.bossZone != nil {
		r.retainBossFollowup(transition.bossZone, transition.bossTransition)
	}
	if len(transition.hordePlans) != 0 {
		err := r.retainHordeFollowup(transition)
		if err != nil {
			return nil, fmt.Errorf("transitionHordeRetain: %w", err)
		}
	}
	entryErr := r.npc.startCorruptorSecondAggro(transition.corruptorStageTwo, timestamp)
	if entryErr != nil {
		return nil, fmt.Errorf("transitionCinematic: %w", entryErr)
	}
	r.npc.publishCorruptorSecondAggro(transition.corruptorStageTwo)
	if transition.bossStartError != nil {
		r.logger.Printf("RakNet campaign later boss fallback skipped for %s: %v",
			sessionKey, transition.bossStartError)
	}
	packets := make([][]byte, 0, len(transition.immediatePackets)+1)
	enragePackets, enrageErr := r.publishRagetuskEnrages(sessionKey, generation, transition, timestamp)
	if enrageErr != nil {
		r.logger.Printf("RakNet Ragetusk Enrage presentation omitted: %v", enrageErr)
	}
	packets = append(packets, enragePackets...)
	if transition.stealthCleanupObjectID != 0 {
		stealthPackets, stealthErr := r.npc.interruptStealtherDamage(
			sessionKey, generation, transition.stealthCleanupObjectID, timestamp,
		)
		if stealthErr != nil {
			return nil, fmt.Errorf("stealthDamage: %w", stealthErr)
		}
		packets = append(packets, stealthPackets...)
	}
	if transition.defeatedObjectID != 0 {
		r.registry.mutex.RLock()
		member, isMemberFound := r.registry.sessions[sessionKey]
		r.registry.mutex.RUnlock()
		if isMemberFound && member.generation == generation && member.zone != nil {
			rules := campaignZoneAllyAlertRules(member.zone)
			deathErr := member.zone.NPCs().RecordAdditionalKitAllyDeath(transition.defeatedObjectID, rules)
			if deathErr != nil {
				return nil, fmt.Errorf("allyDeathStimulus: %w", deathErr)
			}
		}
	}
	var fearCleanupPackets [][]byte
	var hasteCleanupPackets [][]byte
	if transition.fearCleanupObjectID != 0 {
		hastePackets, err := r.stopNPCHaste(sessionKey, generation, transition.fearCleanupObjectID)
		if err != nil {
			return nil, fmt.Errorf("transitionHasteCleanup: %w", err)
		}
		hasteCleanupPackets = hastePackets
		fearPackets, err := r.stopHeroNPCFear(
			sessionKey, generation, transition.fearCleanupObjectID,
		)
		if err != nil {
			return nil, fmt.Errorf("transitionFearCleanup: %w", err)
		}
		fearCleanupPackets = fearPackets
	}
	var healingCleanupPackets [][]byte
	if transition.healingCleanupObjectID != 0 {
		healingPackets, err := r.stopHeroHealingReductions(
			sessionKey, generation, transition.healingCleanupObjectID,
		)
		if err != nil {
			return nil, fmt.Errorf("transitionHealingCleanup: %w", err)
		}
		healingCleanupPackets = healingPackets
	}
	var sinkholeCleanupPackets [][]byte
	if transition.sinkholeCleanupObjectID != 0 {
		var err error
		sinkholeCleanupPackets, err = r.stopSinkholeFields(sessionKey, generation, transition.sinkholeCleanupObjectID)
		if err != nil {
			return nil, fmt.Errorf("transitionSinkholeCleanup: %w", err)
		}
	}
	if transition.corruptorPhaseObjectID != 0 {
		phaseGeneration := uint64(0)
		r.registry.mutex.RLock()
		phaseOwner, isPhaseOwnerFound := r.registry.sessions[sessionKey]
		if isPhaseOwnerFound && phaseOwner.generation == generation {
			phaseGeneration = phaseOwner.campaignCorruptorStates[transition.corruptorPhaseObjectID].phaseGeneration
		}
		r.registry.mutex.RUnlock()
		step := campaignCorruptorPhaseStep{
			phaseGeneration: phaseGeneration,
			runtime:         r.npc, packet: packet.Autonomous(), sessionKey: sessionKey,
			generation: generation, objectID: transition.corruptorPhaseObjectID,
			timestamp: timestamp,
		}
		phasePackets, phaseErr := step.produce()
		if phaseErr != nil {
			return nil, fmt.Errorf("transitionCorruptorPhase: %w", phaseErr)
		}
		packets = append(packets, phasePackets...)
	}
	if transition.corruptorPortalRespawn != nil {
		respawn := transition.corruptorPortalRespawn
		step := campaignCorruptorPortalRespawnStep{
			runtime: r.npc, packet: packet.Autonomous(), sessionKey: sessionKey,
			generation: generation, plan: *respawn,
			timestamp: timestamp + uint64(respawn.delay/time.Millisecond),
		}
		scheduleErr := scheduleNPCProducer(r.registry, step.packet, respawn.delay, step.produce)
		if scheduleErr != nil {
			fallbackPackets, fallbackErr := step.produce()
			if fallbackErr != nil {
				return nil, fmt.Errorf(
					"transitionCorruptorPortalFallback: %w",
					errors.Join(scheduleErr, fallbackErr),
				)
			}
			packets = append(packets, fallbackPackets...)
		}
	}
	packets = append(packets, transition.immediatePackets...)
	for index, objectID := range transition.nocturnaRootObjectIDs {
		rootPacket, err := raknet.MarshalApplication(raknet.SetObjectGFXStateMessage{
			ObjectID: objectID, State: util.HashID("dead"), Timestamp: timestamp,
		})
		if err != nil {
			return nil, fmt.Errorf("transitionVineRoot[%d]: %w", index, err)
		}
		packets = append(packets, rootPacket)
	}
	if len(transition.selfResurrectionPlans) != 0 {
		for index, plan := range transition.selfResurrectionPlans {
			animationPacket, err := npcraknet.AnimationState(
				plan.ObjectID, campaignSelfResurrectionAnimation, timestamp,
			)
			if err != nil {
				return nil, fmt.Errorf(
					"transitionSelfResurrectAnimation[%d]: %w", index, err,
				)
			}
			packets = append(packets, animationPacket)
			// Build 103 chunk 836 emits this effect. Aura child 57 only plays the animation.
			if !transition.isAffixResurrection || !plan.HasAffixModifier("Persistent_NPCAffixModifier") {
				continue
			}
			resurrectionEffect, err := raknet.MarshalApplication(
				raknet.ObjectEffectMessage{
					Asset:    util.HashID("life_resurrect.ServerEventDef"),
					ObjectID: plan.ObjectID, AttackerID: plan.ObjectID,
				},
			)
			if err != nil {
				return nil, fmt.Errorf("affixResurrectEffect[%d]: %w", index, err)
			}
			packets = append(packets, resurrectionEffect)
		}
	}
	packets = append(packets, sinkholeCleanupPackets...)
	// Publish the modifier deletion after the death state. The native corpse
	// transition snapshots attached status presentation, so deleting Terrified
	// first can leave its visual copied onto the defeated actor.
	packets = append(packets, fearCleanupPackets...)
	packets = append(packets, hasteCleanupPackets...)
	packets = append(packets, healingCleanupPackets...)
	corpsePackets, corpseErr := r.retireCorpseStatuses(sessionKey, generation, transition.defeatedObjectID)
	if corpseErr != nil {
		return nil, fmt.Errorf("transitionCorpse: %w", corpseErr)
	}
	packets = append(packets, corpsePackets...)
	if len(transition.bossCompletionPacket) != 0 {
		step := campaignBossCompletionStep{
			runtime: r, sessionKey: sessionKey, generation: generation,
			packet: transition.bossCompletionPacket,
		}
		scheduleErr := scheduleNPCProducer(r.registry, packet,
			transition.bossCompletionDelay, step.produce,
		)
		if scheduleErr != nil {
			packets = append(packets, transition.bossCompletionPacket)
			if r.logger != nil {
				r.logger.Printf(
					"RakNet delayed boss completion published immediately after schedule failure: %v",
					scheduleErr,
				)
			}
		}
	}
	if len(transition.selfResurrectionPlans) != 0 {
		duration := campaignSelfResurrectionDuration
		if transition.isAffixResurrection {
			duration = campaignAffixResurrectionDuration
		}
		step := campaignSelfResurrectionActionStep{
			runtime: r.npc, packet: packet.Autonomous(), sessionKey: sessionKey,
			generation: generation, plans: transition.selfResurrectionPlans,
			timestamp: timestamp +
				uint64(duration/time.Millisecond),
		}
		scheduleErr := scheduleNPCProducer(r.registry, step.packet,
			duration, step.produce,
		)
		if scheduleErr != nil {
			step.timestamp = timestamp
			fallbackPackets, fallbackErr := step.produce()
			if fallbackErr != nil {
				return nil, fmt.Errorf(
					"transitionSelfResurrectFallback: %w",
					errors.Join(scheduleErr, fallbackErr),
				)
			}
			packets = append(packets, fallbackPackets...)
			r.logger.Printf(
				"RakNet Pouncing Stalker resumed immediately after resurrection schedule failure: %v",
				scheduleErr,
			)
		}
	}
	if transition.isTutorialHordeComplete {
		completionPackets, completionErr := r.scheduleTutorialHordeCompletion(
			packet, sessionKey, generation,
		)
		if completionErr != nil {
			return nil, fmt.Errorf(
				"transitionTutorialHordeComplete: %w", completionErr,
			)
		}
		packets = append(packets, completionPackets...)
	}
	if transition.isTutorialHordeNextWave {
		step := tutorialHordeWaveStep{
			registry: r.registry, npc: r.npc, logger: r.logger,
			packet: packet, sessionKey: sessionKey, generation: generation,
			timestamp: timestamp, delay: tutorialHordeNextWaveDelay,
		}
		scheduleErr := scheduleTutorialHordeWave(packet, step)
		if scheduleErr != nil {
			fallbackPackets, fallbackErr := step.produce()
			if fallbackErr != nil {
				return nil, fmt.Errorf(
					"transitionTutorialHordeFallback: %w",
					errors.Join(scheduleErr, fallbackErr),
				)
			}
			packets = append(packets, fallbackPackets...)
			r.logger.Printf(
				"RakNet tutorial horde next wave published immediately after schedule failure: %v",
				scheduleErr,
			)
		}
	}
	experiencePackets, err := r.publishExperience(
		sessionKey, generation, transition.defeatedObjectID, transition.experience,
	)
	if err != nil {
		return nil, fmt.Errorf("transitionExperience: %w", err)
	}
	packets = append(packets, experiencePackets...)
	if transition.defeatedObjectID != 0 {
		abilityPackets, abilityErr := r.npc.stopAdditionalNPCAbilities(sessionKey, generation, transition.defeatedObjectID)
		if abilityErr != nil {
			return nil, fmt.Errorf("transitionAbility: %w", abilityErr)
		}
		packets = append(packets, abilityPackets...)
		r.registry.retireAcceptedHitPushEffectForDeath(
			sessionKey, generation, transition.defeatedObjectID,
		)
		r.npc.stopVoltroidBeamsForObject(
			sessionKey, generation, transition.defeatedObjectID,
		)
		copterErr := r.npc.stopCopterLinks(
			sessionKey, generation, transition.defeatedObjectID,
		)
		if copterErr != nil {
			return nil, fmt.Errorf("transitionCopter: %w", copterErr)
		}
		fearPackets, err := r.npc.stopCampaignNPCFearSource(
			sessionKey, generation, transition.defeatedObjectID,
		)
		if err != nil {
			return nil, fmt.Errorf("transitionFear: %w", err)
		}
		packets = append(packets, fearPackets...)
		drainPackets, err := r.npc.stopHealthDrain(
			sessionKey, generation, transition.defeatedObjectID,
		)
		if err != nil {
			return nil, fmt.Errorf("transitionHealthDrain: %w", err)
		}
		packets = append(packets, drainPackets...)
		pullPackets, err := r.npc.stopGrapplingPulsarPullEffects(
			sessionKey, generation, transition.defeatedObjectID,
		)
		if err != nil {
			return nil, fmt.Errorf("transitionPullEffect: %w", err)
		}
		packets = append(packets, pullPackets...)
		modifierPackets, err := r.npc.stopZelemEnergyBuff(
			sessionKey, generation, transition.defeatedObjectID,
		)
		if err != nil {
			return nil, fmt.Errorf("transitionEnergyBuff: %w", err)
		}
		packets = append(packets, modifierPackets...)
		munchPackets, err := r.npc.stopCarrionMunch(
			sessionKey, generation, transition.defeatedObjectID,
		)
		if err != nil {
			return nil, fmt.Errorf("transitionMunch: %w", err)
		}
		packets = append(packets, munchPackets...)
		growthPackets, err := r.npc.stopOozeGrowth(
			sessionKey, generation, transition.defeatedObjectID,
		)
		if err != nil {
			return nil, fmt.Errorf("transitionOozeGrowth: %w", err)
		}
		packets = append(packets, growthPackets...)
		minePackets, isMineHandled, mineErr := r.npc.spawnScaldronDeathMines(
			packet, sessionKey, generation, transition.defeatedObjectID, timestamp,
		)
		if mineErr != nil {
			r.logger.Printf(
				"RakNet Scaldron death mines omitted object=%d: %v",
				transition.defeatedObjectID, mineErr,
			)
		} else if isMineHandled {
			packets = append(packets, minePackets...)
		}
		isDetonationHandled, detonationErr := r.npc.scheduleBoomerDeathDetonation(
			packet, sessionKey, generation, transition.defeatedObjectID, timestamp,
		)
		if detonationErr != nil {
			r.logger.Printf(
				"RakNet Lightning Juggernaut death detonation omitted object=%d: %v",
				transition.defeatedObjectID, detonationErr,
			)
		} else if isDetonationHandled {
			r.logger.Printf(
				"RakNet Lightning Juggernaut death detonation scheduled object=%d",
				transition.defeatedObjectID,
			)
		}
		fixtureErr := r.scheduleFixtureBlast(packet, sessionKey, generation, transition.defeatedObjectID, timestamp)
		if fixtureErr != nil {
			return nil, fmt.Errorf("transitionFixtureBlast: %w", fixtureErr)
		}
	}
	if transition.shieldObjectID != 0 {
		ragePackets, rageErr := r.startInvincitronRage(packet, sessionKey, generation, transition.shieldObjectID, timestamp)
		if rageErr != nil {
			return nil, fmt.Errorf("transitionDroneRage: %w", rageErr)
		}
		packets = append(packets, ragePackets...)
		if transition.shieldDuration <= 0 {
			return nil, errors.New("transition shield duration unavailable")
		}
		startPacket, err := npcraknet.ShieldAnimation(
			transition.shieldObjectID, "nomad_lieu_tc_3_shield_start", timestamp,
		)
		if err != nil {
			return nil, fmt.Errorf("transitionShieldStart: %w", err)
		}
		packets = append(packets, startPacket)
		shieldRun := &campaignShieldTransitionRun{
			runtime: r, sessionKey: sessionKey, generation: generation,
			objectID: transition.shieldObjectID, timestamp: timestamp,
			duration: transition.shieldDuration,
		}
		shieldProducer := shieldRun.producers()
		shieldProducer = r.registry.producerGuard.scheduledProducers(sessionKey, shieldProducer)
		var scheduleErr error
		if packet.ScheduleGroupResult != nil {
			_, scheduleErr = packet.ScheduleGroupResult(
				shieldProducer, shieldRun.cleanup,
			)
		} else if packet.ScheduleGroup != nil {
			_, scheduleErr = packet.ScheduleGroup(shieldProducer)
		} else {
			scheduleErr = errors.New("scheduler unavailable")
		}
		if scheduleErr != nil {
			shieldRun.cleanup(scheduleErr)
			return nil, fmt.Errorf("transitionShieldSchedule: %w", scheduleErr)
		}
	}
	if transition.turtleObjectID != 0 {
		turtlePackets, err := r.startNomadSpecialThreeTurtle(
			packet, sessionKey, generation, transition.turtleObjectID, timestamp,
		)
		if err != nil {
			return nil, fmt.Errorf("transitionTurtle: %w", err)
		}
		packets = append(packets, turtlePackets...)
	}
	firstActionPackets, err := r.npc.scheduleFirstActions(
		packet, sessionKey, generation, transition.immediatePlans, timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("transitionImmediateAction: %w", err)
	}
	packets = append(packets, firstActionPackets...)
	if transition.catalystUnlock != nil {
		catalystUnlock := transition.catalystUnlock
		producers := make(
			[]raknet.ScheduledPacketProducer, 0, len(zoneunlock.CatalystDeadlines()),
		)
		for _, deadline := range zoneunlock.CatalystDeadlines() {
			step := campaignCatalystUnlockStep{
				runtime: r, sessionKey: sessionKey, generation: generation,
				run: catalystUnlock, source: transition.catalystSource,
				deadline: deadline,
			}
			producers = append(producers, raknet.ScheduledPacketProducer{
				Delay: deadline, Produce: step.produce,
			})
		}
		producers = r.registry.producerGuard.scheduledProducers(sessionKey, producers)
		scheduleFailure := campaignCatalystUnlockFailure{
			runtime: r, sessionKey: sessionKey,
			generation: generation, run: catalystUnlock,
		}
		var cancel raknet.CancelSchedule
		var scheduleErr error
		if packet.ScheduleGroupResult != nil {
			cancel, scheduleErr = packet.ScheduleGroupResult(
				producers, scheduleFailure.handle,
			)
		} else if packet.ScheduleGroup != nil {
			cancel, scheduleErr = packet.ScheduleGroup(producers)
		} else {
			scheduleErr = errors.New("scheduler unavailable")
		}
		if scheduleErr == nil && cancel == nil {
			scheduleErr = errors.New("nil cancellation")
		}
		if scheduleErr == nil {
			catalystUnlock.SetCancel(cancel)
		} else {
			fallbackStep := campaignCatalystUnlockStep{
				runtime: r, sessionKey: sessionKey, generation: generation,
				run: catalystUnlock, source: transition.catalystSource,
				deadline: zoneunlock.CatalystMutationDeadline,
			}
			fallbackPackets, fallbackErr := fallbackStep.produce()
			if fallbackErr != nil {
				scheduleFailure.handle(scheduleErr)
				return nil, fmt.Errorf("transitionCatalystFallback: %w", fallbackErr)
			}
			packets = append(packets, fallbackPackets...)
			scheduleFailure.handle(scheduleErr)
			r.logger.Printf("RakNet campaign catalyst unlock published immediately after schedule failure: %v",
				scheduleErr)
		}
	}
	if transition.overdriveUnlock != nil {
		overdriveUnlock := transition.overdriveUnlock
		producers := make(
			[]raknet.ScheduledPacketProducer, 0, len(zoneunlock.OverdriveDeadlines()),
		)
		for _, deadline := range zoneunlock.OverdriveDeadlines() {
			step := campaignOverdriveUnlockStep{
				runtime: r, sessionKey: sessionKey, generation: generation,
				run: overdriveUnlock, deadline: deadline,
			}
			producers = append(producers, raknet.ScheduledPacketProducer{
				Delay: deadline, Produce: step.produce,
			})
		}
		producers = r.registry.producerGuard.scheduledProducers(sessionKey, producers)
		scheduleFailure := campaignOverdriveUnlockFailure{
			runtime: r, sessionKey: sessionKey,
			generation: generation, run: overdriveUnlock,
		}
		var cancel raknet.CancelSchedule
		var scheduleErr error
		if packet.ScheduleGroupResult != nil {
			cancel, scheduleErr = packet.ScheduleGroupResult(
				producers, scheduleFailure.handle,
			)
		} else if packet.ScheduleGroup != nil {
			cancel, scheduleErr = packet.ScheduleGroup(producers)
		} else {
			scheduleErr = errors.New("scheduler unavailable")
		}
		if scheduleErr == nil && cancel == nil {
			scheduleErr = errors.New("nil cancellation")
		}
		if scheduleErr == nil {
			overdriveUnlock.SetCancel(cancel)
		} else {
			fallbackStep := campaignOverdriveUnlockStep{
				runtime: r, sessionKey: sessionKey, generation: generation,
				run:      overdriveUnlock,
				deadline: zoneunlock.OverdriveMutationDeadline,
			}
			fallbackPackets, fallbackErr := fallbackStep.produce()
			if fallbackErr != nil {
				scheduleFailure.handle(scheduleErr)
				return nil, fmt.Errorf("transitionOverdriveFallback: %w", fallbackErr)
			}
			packets = append(packets, fallbackPackets...)
			scheduleFailure.handle(scheduleErr)
			r.logger.Printf("RakNet campaign overdrive unlock published immediately after schedule failure: %v",
				scheduleErr)
		}
	}
	return packets, nil
}

const (
	campaignInvincitronEffectDelay = 330000013 * time.Nanosecond
	campaignInvincitronLoopDelay   = 600000023 * time.Nanosecond
	campaignInvincitronEndDuration = 633333027 * time.Nanosecond
)

type campaignShieldTransitionRun struct {
	runtime          campaignDamageRuntime
	sessionKey       string
	generation       uint64
	objectID         uint32
	timestamp        uint64
	duration         time.Duration
	mutex            sync.Mutex
	effectSlot       uint8
	isEffectAttached bool
}

func (r *campaignShieldTransitionRun) isCurrent() bool {
	r.runtime.registry.mutex.RLock()
	peerSession, isFound := r.runtime.registry.sessions[r.sessionKey]
	if !isFound || peerSession.generation != r.generation ||
		peerSession.zone.NPCs() == nil {
		r.runtime.registry.mutex.RUnlock()
		return false
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(r.objectID)
	r.runtime.registry.mutex.RUnlock()
	return isEnemyFound && !enemy.IsDefeated && enemy.IsShieldActive
}

func (r *campaignShieldTransitionRun) attachEffect() ([][]byte, error) {
	if !r.isCurrent() {
		return nil, nil
	}
	r.mutex.Lock()
	defer r.mutex.Unlock()
	slot, isAllocated := r.runtime.effectPool.Allocate(r.objectID)
	if !isAllocated {
		return nil, nil
	}
	packet, err := npcraknet.ShieldEffect(r.objectID, slot, false)
	if err != nil {
		r.runtime.effectPool.Release(r.objectID, slot)
		return nil, fmt.Errorf("transitionShieldEffect: %w", err)
	}
	r.effectSlot = slot
	r.isEffectAttached = true
	return [][]byte{packet}, nil
}

func (r *campaignShieldTransitionRun) loop() ([][]byte, error) {
	if !r.isCurrent() {
		return nil, nil
	}
	packet, err := npcraknet.ShieldAnimation(
		r.objectID, "nomad_lieu_tc_3_shield_loop",
		r.timestamp+uint64(campaignInvincitronLoopDelay/time.Millisecond),
	)
	if err != nil {
		return nil, fmt.Errorf("transitionShieldLoop: %w", err)
	}
	return [][]byte{packet}, nil
}

func (r *campaignShieldTransitionRun) end() ([][]byte, error) {
	isCurrent := r.isCurrent()
	r.mutex.Lock()
	defer r.mutex.Unlock()
	packet := make([][]byte, 0, 2)
	if r.isEffectAttached &&
		r.runtime.effectPool.Release(r.objectID, r.effectSlot) {
		r.isEffectAttached = false
		removePacket, err := npcraknet.ShieldEffect(
			r.objectID, r.effectSlot, true,
		)
		if err != nil {
			return nil, fmt.Errorf("transitionShieldRemove: %w", err)
		}
		packet = append(packet, removePacket)
	}
	if !isCurrent {
		return packet, nil
	}
	endPacket, err := npcraknet.ShieldAnimation(
		r.objectID, "nomad_lieu_tc_3_shield_end",
		r.timestamp+uint64(
			(r.duration-
				campaignInvincitronEndDuration)/time.Millisecond,
		),
	)
	if err != nil {
		return nil, fmt.Errorf("transitionShieldEnd: %w", err)
	}
	return append(packet, endPacket), nil
}

func (r *campaignShieldTransitionRun) finish() ([][]byte, error) {
	if !r.isCurrent() {
		return nil, nil
	}
	r.runtime.registry.mutex.Lock()
	peerSession, isFound := r.runtime.registry.sessions[r.sessionKey]
	isCurrent := isFound && peerSession.generation == r.generation &&
		peerSession.zone.NPCs() != nil
	var err error
	if isCurrent {
		err = peerSession.zone.NPCs().EndShield(r.objectID)
		if err == nil {
			r.runtime.registry.sessions[r.sessionKey] = peerSession
		}
	}
	r.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("transitionShieldFinish: %w", err)
	}
	packet, err := abilityraknet.AnimationReset(
		r.objectID, r.timestamp+
			uint64(r.duration/time.Millisecond),
	)
	if err != nil {
		return nil, fmt.Errorf("transitionShieldFinishMarshal: %w", err)
	}
	return [][]byte{packet}, nil
}

func (r *campaignShieldTransitionRun) cleanup(_ error) {
	r.mutex.Lock()
	if r.isEffectAttached {
		r.runtime.effectPool.Release(r.objectID, r.effectSlot)
		r.isEffectAttached = false
	}
	r.mutex.Unlock()
	r.runtime.registry.mutex.Lock()
	peerSession, isFound := r.runtime.registry.sessions[r.sessionKey]
	if isFound && peerSession.generation == r.generation &&
		peerSession.zone.NPCs() != nil {
		_ = peerSession.zone.NPCs().EndShield(r.objectID)
		r.runtime.registry.sessions[r.sessionKey] = peerSession
	}
	r.runtime.registry.mutex.Unlock()
}

func (r *campaignShieldTransitionRun) producers() []raknet.ScheduledPacketProducer {
	return []raknet.ScheduledPacketProducer{
		{
			Delay:   campaignInvincitronEffectDelay,
			Produce: r.attachEffect,
		},
		{
			Delay:   campaignInvincitronLoopDelay,
			Produce: r.loop,
		},
		{
			Delay: r.duration -
				campaignInvincitronEndDuration,
			Produce: r.end,
		},
		{
			Delay:   r.duration,
			Produce: r.finish,
		},
	}
}

type campaignDamageTransition struct {
	enragedObjectIDs        []uint32
	immediatePlans          []zonenpc.SpawnPlan
	immediatePackets        [][]byte
	selfResurrectionPlans   []zonenpc.SpawnPlan
	isAffixResurrection     bool
	corruptorStageTwo       *corruptorCinematicRun
	corruptorDeath          *corruptorDeathRun
	corruptorPhaseObjectID  uint32
	corruptorPortalRespawn  *campaignCorruptorPortalRespawnPlan
	defeatedObjectID        uint32
	fearCleanupObjectID     uint32
	stealthCleanupObjectID  uint32
	healingCleanupObjectID  uint32
	sinkholeCleanupObjectID uint32
	experience              uint32
	hordePlans              []zonenpc.SpawnPlan
	hordeZone               *zone.Zone
	hordeTransition         zonehorde.Transition
	isTutorialHordeNextWave bool
	isTutorialHordeComplete bool
	bossZone                *zone.Zone
	bossTransition          zoneboss.Transition
	bossCompletionPacket    []byte
	bossCompletionDelay     time.Duration
	bossStartError          error
	catalystUnlock          *unlockraknet.CatalystRun
	catalystSource          sim.Position
	overdriveUnlock         *unlockraknet.Run
	shieldObjectID          uint32
	shieldDuration          time.Duration
	turtleObjectID          uint32
	nocturnaRootObjectIDs   []uint32
}

const (
	campaignSelfResurrectionAnimation  = "gen_death_resurrected"
	campaignSelfResurrectionDuration   = zonenpc.StalkerResurrectionDuration
	campaignAffixResurrectionDuration  = zonenpc.AffixResurrectionDuration
	campaignCorruptorStageTwoAnimation = "sca_boss_blink_in"
	campaignCorruptorStageTwoNounName  = "ScaldronBoss_Stage2.Noun"
)

type campaignBossCompletionStep struct {
	runtime    campaignDamageRuntime
	sessionKey string
	generation uint64
	packet     []byte
}

func (e campaignBossCompletionStep) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	return [][]byte{e.packet}, nil
}

type campaignSelfResurrectionActionStep struct {
	runtime    campaignNPCActionRuntime
	packet     raknet.Packet
	sessionKey string
	generation uint64
	plans      []zonenpc.SpawnPlan
	timestamp  uint64
}

func (e campaignSelfResurrectionActionStep) produce() ([][]byte, error) {
	actionPackets, err := e.runtime.scheduleFirstActions(
		e.packet, e.sessionKey, e.generation, e.plans, e.timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("selfResurrectAction: %w", err)
	}
	return actionPackets, nil
}

// applyCampaignDamageTransition keeps non-melee damage on the same retained
// encounter path as melee basics. Horde follow-up admission remains reserved
// for the caller's retained inter-wave scheduler.
func (s *gameplayPeerSession) applyCampaignDamageTransition(
	result zonenpc.DamageResult,
) (campaignDamageTransition, error) {
	return s.applyCampaignDamageTransitionWithKill(result, true)
}

func (s *gameplayPeerSession) applyCampaignNPCSelfDamageTransition(
	result zonenpc.DamageResult,
) (campaignDamageTransition, error) {
	return s.applyCampaignDamageTransitionWithKill(result, false)
}

func (s *gameplayPeerSession) applyCampaignDamageTransitionWithKill(
	result zonenpc.DamageResult, isPlayerKill bool,
) (campaignDamageTransition, error) {
	return s.applyCampaignDamageTransitionWithLifeSteal(result, isPlayerKill, 0)
}

func (s *gameplayPeerSession) applyCampaignDamageTransitionWithLifeSteal(
	result zonenpc.DamageResult, isPlayerKill bool, bonus float32,
) (campaignDamageTransition, error) {
	if s == nil || s.zone.NPCs() == nil {
		return campaignDamageTransition{}, errors.New("campaign transition unavailable")
	}
	transition := campaignDamageTransition{enragedObjectIDs: result.EnragedObjectIDs}
	if result.CorruptorTauntMask != 0 {
		packets, err := corruptorDamageTauntPackets(result.ObjectID, result.CorruptorTauntMask)
		if err != nil {
			return campaignDamageTransition{}, fmt.Errorf("corruptorDamageTaunt: %w", err)
		}
		transition.immediatePackets = append(transition.immediatePackets, packets...)
	}
	if result.Damage > 0 && !result.IsDamageImmune && s.zone.NPCs().IsStealthed(result.ObjectID) {
		target, isTargetFound := s.zone.NPCs().NPC(result.ObjectID)
		_, isStealther := zonenpc.StealtherStealthProfile(target.Plan.NounName)
		if isTargetFound && isStealther {
			s.zone.NPCs().ClearStealth(result.ObjectID)
			transition.stealthCleanupObjectID = result.ObjectID
		}
	}
	if s.requestCampaignCorruptorPhase(result) {
		transition.corruptorPhaseObjectID = result.ObjectID
	}
	transition.corruptorPortalRespawn =
		s.requestCampaignCorruptorPortalRespawn(result)
	s.recordCampaignNashiraSplitReadiness(result)
	merakPlans, merakPackets, err := s.planCampaignMerakAdds(result)
	if err != nil {
		return campaignDamageTransition{}, fmt.Errorf("merakAdds: %w", err)
	}
	transition.immediatePlans = append(transition.immediatePlans, merakPlans...)
	transition.immediatePackets = append(
		transition.immediatePackets, merakPackets...,
	)
	if isPlayerKill && !result.IsDamageImmune && result.Damage > 0 {
		leechDamage := result.Damage
		if result.IsAreaAttack {
			// Build 103 MagicNumbers +0x38, LeechEffectivenessForAoE.
			leechDamage *= 0.5
		}
		lifeStealPackets, healedAmount, err := s.applyLifeStealWithBonus(leechDamage, bonus)
		if err != nil {
			return campaignDamageTransition{}, fmt.Errorf("lifeSteal: %w", err)
		}
		transition.immediatePackets = append(
			transition.immediatePackets, lifeStealPackets...,
		)
		powerStealPackets, err := s.applyEquippedPowerSteal(leechDamage)
		if err != nil {
			return campaignDamageTransition{}, fmt.Errorf("powerSteal: %w", err)
		}
		transition.immediatePackets = append(transition.immediatePackets, powerStealPackets...)
		if healedAmount > 0 {
			s.queueStatDelta(sporenet.PlayerStatDelta{
				PVEHealing:         float64(healedAmount),
				PVEHealingReceived: float64(healedAmount),
			})
		}
	}
	if len(result.DeletedOwnedObjectIDs) != 0 {
		deletePacket, marshalErr := raknet.MarshalApplication(
			raknet.ObjectDeleteMessage{ObjectID: result.DeletedOwnedObjectIDs},
		)
		if marshalErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("ownedDeleteMarshal: %w", marshalErr)
		}
		transition.immediatePackets = append(
			transition.immediatePackets, deletePacket,
		)
		deaths := make([]zonenpc.DeathEvent, 0, len(result.DeletedOwnedObjectIDs))
		for _, objectID := range result.DeletedOwnedObjectIDs {
			deaths = append(deaths, zonenpc.DeathEvent{
				Kind: zonenpc.DeathDelete, TargetObjectID: objectID,
			})
		}
		s.zone.PublishNPCDeath(deaths, s.binding.UserID, s.generation)
	}
	for index, healing := range result.PassiveHeals {
		healPackets, marshalErr := npcraknet.HealDeltaWithCritical(
			healing.SourceObjectID, healing.Target, healing.Amount, healing.IsCritical,
		)
		if marshalErr != nil {
			return campaignDamageTransition{}, fmt.Errorf(
				"passiveHealMarshal[%d]: %w", index, marshalErr,
			)
		}
		transition.immediatePackets = append(
			transition.immediatePackets, healPackets...,
		)
	}
	if result.IsAbsorptionShieldRenewed {
		shieldPackets, marshalErr := npcraknet.AbsorptionShieldGenerate(result.ObjectID)
		if marshalErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("absorptionShieldGenerate: %w", marshalErr)
		}
		transition.immediatePackets = append(
			transition.immediatePackets, shieldPackets...,
		)
	}
	if result.IsAbsorptionShieldHit && !result.IsAbsorptionShieldBroken {
		hitPacket, marshalErr := raknet.MarshalApplication(
			raknet.ObjectEffectMessage{
				Asset:    util.HashID("status_shield_hit_small.ServerEventDef"),
				ObjectID: result.ObjectID,
			},
		)
		if marshalErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("absorptionShieldHit: %w", marshalErr)
		}
		transition.immediatePackets = append(
			transition.immediatePackets, hitPacket,
		)
	}
	if result.IsAbsorptionShieldBroken {
		removePacket, marshalErr := npcraknet.ShieldEffectAsset(
			result.ObjectID, 15,
			"citadelBasicShield_Shield.ServerEventDef", true,
		)
		if marshalErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("absorptionShieldRemove: %w", marshalErr)
		}
		transition.immediatePackets = append(
			transition.immediatePackets, removePacket,
		)
	}
	if result.IsDefeated || result.IsCorruptorStageTwoStarted {
		transition.sinkholeCleanupObjectID = result.ObjectID
		chargeupState := s.campaignNPCChargeups[result.ObjectID]
		if chargeupState.isCharged {
			removePacket, marshalErr := npcraknet.ChargeupEffect(
				result.ObjectID, "zelem_chargeup_charge.ServerEventDef", true,
			)
			if marshalErr != nil {
				return campaignDamageTransition{},
					fmt.Errorf("chargeupDefeatRemove: %w", marshalErr)
			}
			delete(s.campaignNPCChargeups, result.ObjectID)
			transition.immediatePackets = append(
				transition.immediatePackets, removePacket,
			)
		}
		if result.IsDefeated {
			transition.defeatedObjectID = result.ObjectID
			defeated, isDefeatedFound := s.zone.NPCs().NPC(result.ObjectID)
			if isDefeatedFound && strings.EqualFold(
				defeated.Plan.NounName, nightmareVineNounName,
			) {
				rootObjectIDs, rootErr := s.nightmareVineRootObjectIDs(
					defeated.Plan.DeathEventHash,
				)
				if rootErr != nil {
					return campaignDamageTransition{},
						fmt.Errorf("vineRootDeath: %w", rootErr)
				}
				transition.nocturnaRootObjectIDs = rootObjectIDs
			}
		}
	}
	if result.IsDefeated || result.IsSelfResurrectionStarted ||
		result.IsCorruptorStageTwoStarted {
		transition.fearCleanupObjectID = result.ObjectID
	}
	if (result.IsDefeated && !result.IsSelfResurrectionStarted) ||
		result.IsCorruptorStageTwoStarted {
		transition.healingCleanupObjectID = result.ObjectID
	}
	if result.IsShieldStarted {
		transition.shieldObjectID = result.ObjectID
		shieldNPC, isShieldNPCFound := s.zone.NPCs().NPC(result.ObjectID)
		if isShieldNPCFound {
			stopPackets, stopErr := npcraknet.MovementPause(
				result.ObjectID, shieldNPC.Plan.Position, shieldNPC.Facing,
			)
			if stopErr != nil {
				return campaignDamageTransition{}, fmt.Errorf("shieldStop: %w", stopErr)
			}
			transition.immediatePackets = append(transition.immediatePackets, stopPackets...)
			var isDurationKnown bool
			transition.shieldDuration, isDurationKnown = zonenpc.NomadWithDroneShieldDurationForPlan(shieldNPC.Plan)
			if !isDurationKnown {
				return campaignDamageTransition{}, errors.New("shield duration unavailable")
			}
		}
	}
	if result.IsTurtleStarted {
		transition.turtleObjectID = result.ObjectID
	}
	if result.IsSelfResurrectionStarted {
		fallen, isFound := s.zone.NPCs().NPC(result.ObjectID)
		if isFound && fallen.IsBlastopodDeployed {
			stance, stanceErr := npcraknet.BlastopodStance(result.ObjectID, 0, false)
			if stanceErr != nil {
				return campaignDamageTransition{}, fmt.Errorf("selfResurrectStance: %w", stanceErr)
			}
			transition.immediatePackets = append(transition.immediatePackets, stance)
		}
		fraction := result.AffixResurrectionFraction
		var revived zonenpc.Snapshot
		var resurrectErr error
		if fraction > 0 {
			revived, resurrectErr = s.zone.NPCs().ResurrectFromAffix(result.ObjectID, fraction)
		} else {
			revived, resurrectErr = s.zone.NPCs().ResurrectStalker(result.ObjectID)
		}
		if resurrectErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("selfResurrectApply: %w", resurrectErr)
		}
		var isTargetAcquired bool
		// Resurrection clears the active target but retains the threat list.
		// AlertObject deliberately ignores duplicate threats, so it cannot
		// restore this scripted encounter target after the first defeat.
		revived, isTargetAcquired, resurrectErr = s.zone.NPCs().Retarget(
			revived.Plan.ObjectID, zonenpc.Target{
				ObjectID: s.deployedObjectID, Position: game.Vec3(s.playerPosition),
				FootprintRadius: s.deployedCampaignFootprintRadius(),
				Faction:         zonenpc.FactionPlayerAligned, IsAlive: true,
				Owner: zonenpc.ActionOwner{UserID: s.binding.UserID, PeerGeneration: s.generation},
			},
		)
		if resurrectErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("selfResurrectTarget: %w", resurrectErr)
		}
		if !isTargetAcquired {
			return campaignDamageTransition{},
				errors.New("self resurrection target not acquired")
		}
		resurrectionPackets, marshalErr := npcraknet.ResurrectionState(revived)
		if marshalErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("selfResurrectMarshal: %w", marshalErr)
		}
		if result.AffixResurrectionFraction > 0 {
			transition.immediatePackets = append(
				transition.immediatePackets, resurrectionPackets...,
			)
			transition.isAffixResurrection = true
		} else {
			resurrectionEffect, effectErr := raknet.MarshalApplication(raknet.ObjectEffectMessage{
				Asset:    util.HashID("life_resurrect.ServerEventDef"),
				ObjectID: result.ObjectID, AttackerID: result.ObjectID,
			})
			if effectErr != nil {
				return campaignDamageTransition{}, fmt.Errorf("stalkerResurrectEffect: %w", effectErr)
			}
			transition.immediatePackets = append(
				transition.immediatePackets, resurrectionPackets...,
			)
			transition.immediatePackets = append(transition.immediatePackets, resurrectionEffect)
		}
		transition.selfResurrectionPlans = append(
			transition.selfResurrectionPlans, revived.Plan,
		)
	}
	if result.IsCorruptorStageTwoStarted {
		s.prepareCampaignCorruptorStageTwo(result.ObjectID)
		revived, resurrectErr := s.zone.NPCs().Resurrect(result.ObjectID, 1)
		if resurrectErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("corruptorStageTwoApply: %w", resurrectErr)
		}
		var isTargetAcquired bool
		// The retained threat entry cannot reacquire a target through AlertObject.
		revived, isTargetAcquired, resurrectErr = s.zone.NPCs().Retarget(
			revived.Plan.ObjectID, zonenpc.Target{
				ObjectID: s.deployedObjectID, Position: game.Vec3(s.playerPosition),
				FootprintRadius: s.deployedCampaignFootprintRadius(),
				Faction:         zonenpc.FactionPlayerAligned, IsAlive: true,
				Owner: zonenpc.ActionOwner{UserID: s.binding.UserID, PeerGeneration: s.generation},
			},
		)
		if resurrectErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("corruptorStageTwoTarget: %w", resurrectErr)
		}
		if !isTargetAcquired {
			return campaignDamageTransition{},
				errors.New("corruptor stage two target not acquired")
		}
		deathNounName := revived.Plan.NounName
		stageProfile := s.zone.DirectorDefinition().NPCProfilesByNoun[strings.ToLower(campaignCorruptorStageTwoNounName)]
		revived, resurrectErr = s.zone.NPCs().EnterCorruptorStageTwo(
			revived.Plan.ObjectID, campaignCorruptorStageTwoNounName,
			zoneboss.NormalizeFinalBossProfile(campaignCorruptorStageTwoNounName, stageProfile),
		)
		if resurrectErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("corruptorStageTwoNoun: %w", resurrectErr)
		}
		transition.corruptorStageTwo, resurrectErr = s.acceptCorruptorSecondAggro(revived, deathNounName)
		if resurrectErr != nil {
			return campaignDamageTransition{}, fmt.Errorf("corruptorStageTwoAccept: %w", resurrectErr)
		}
	}
	if result.IsAreaShiftStarted {
		shiftPacket, marshalErr := raknet.MarshalApplication(
			raknet.ObjectEffectMessage{
				Asset:    util.HashID("shifted_in_and_out_effect.ServerEventDef"),
				ObjectID: result.ObjectID,
			},
		)
		if marshalErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("areaShiftEffect: %w", marshalErr)
		}
		transition.immediatePackets = append(
			transition.immediatePackets, shiftPacket,
		)
	}
	if result.IsSpawnStealthRevealed {
		revealedNPC, isRevealedNPCFound := s.zone.NPCs().NPC(result.ObjectID)
		if !isRevealedNPCFound {
			return campaignDamageTransition{}, errors.New("stealth reveal npc unavailable")
		}
		profile, isProfileFound := zonenpc.ActionProfileForPlan(revealedNPC.Plan)
		if !isProfileFound || profile.RevealEffectName == "" {
			return campaignDamageTransition{}, errors.New("stealth reveal profile unavailable")
		}
		revealPackets, revealErr := npcraknet.StealthReveal(
			result.ObjectID, revealedNPC.Plan.Position, profile.RevealEffectName,
		)
		if revealErr != nil {
			return campaignDamageTransition{}, fmt.Errorf("stealthReveal: %w", revealErr)
		}
		transition.immediatePackets = append(
			transition.immediatePackets, revealPackets...,
		)
	}
	encounterTransition, err := s.zone.ObserveNPCDamage(result)
	if err != nil {
		return campaignDamageTransition{}, fmt.Errorf("encounterDamage: %w", err)
	}
	if result.IsDefeated && s.binding.Mode == game.ModeTutorial &&
		s.tutorialHorde != nil {
		transition.isTutorialHordeNextWave,
			transition.isTutorialHordeComplete =
			s.tutorialHorde.observeDefeat(result.ObjectID)
	}
	defeatedNPC, isDefeatedNPCFound := s.zone.NPCs().NPC(result.ObjectID)
	if isDefeatedNPCFound {
		s.fightRegistry.recordFightDamageLocked(s, defeatedNPC, result, time.Now().UTC())
	}
	if isDefeatedNPCFound && corruptorRank(defeatedNPC.Plan.NounName) != 0 &&
		(result.IsDefeated || result.IsCorruptorStageTwoStarted) {
		phaseEffectRemove, marshalErr := raknet.MarshalApplication(
			raknet.AttachedEffectMessage{
				Slot: corruptorPhaseEffectSlot, ObjectID: result.ObjectID,
				IsRemovalRequested: true, IsHardStop: true,
			},
		)
		if marshalErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("corruptorPhaseRemove: %w", marshalErr)
		}
		transition.immediatePackets = append(
			transition.immediatePackets, phaseEffectRemove,
		)
	}
	if result.IsDefeated && !result.IsSelfResurrectionStarted &&
		isDefeatedNPCFound {
		profile, isProfileFound := zonenpc.ActionProfileForPlan(defeatedNPC.Plan)
		if zonenpc.HasMutationAgentDeath(defeatedNPC.Plan) {
			isFinished := s.zone.NPCs().FinishMutationAgentDeath(defeatedNPC)
			if !isFinished {
				return campaignDamageTransition{}, errors.New("mutation death life replaced")
			}
		}
		rootedHealProfile, isRootedHealer := zonenpc.VerdanthBasicHealerRootedHealProfile(
			defeatedNPC.Plan.NounName,
		)
		if (isProfileFound && profile.PassiveEffectName != "") ||
			zonenpc.HasStalkerResurrection(defeatedNPC.Plan) ||
			defeatedNPC.HasAffixModifier(zonenpc.ShieldedModifierName) ||
			zonenpc.IsGraviticStabilizer(defeatedNPC.Plan) ||
			(isRootedHealer && rootedHealProfile.TrailEffectName != "") {
			passiveEffectRemove, marshalErr := raknet.MarshalApplication(
				raknet.AttachedEffectMessage{
					Slot: 16, ObjectID: result.ObjectID,
					IsRemovalRequested: true, IsHardStop: true,
				},
			)
			if marshalErr != nil {
				return campaignDamageTransition{},
					fmt.Errorf("passiveDefeatRemove: %w", marshalErr)
			}
			transition.immediatePackets = append(
				transition.immediatePackets, passiveEffectRemove,
			)
			s.zone.PublishNPCDeath([]zonenpc.DeathEvent{{
				Kind: zonenpc.DeathEffect, TargetObjectID: result.ObjectID,
				EffectSlot: 16, IsEffectStopped: true,
			}}, s.binding.UserID, s.generation)
		}
	}
	if isPlayerKill && result.IsDefeated && isDefeatedNPCFound &&
		!defeatedNPC.Plan.IsFixture {
		if !defeatedNPC.Plan.IsExperienceSuppressed {
			transition.experience = defeatedNPC.Plan.Experience
		}
	}
	if isPlayerKill && isDefeatedNPCFound && !defeatedNPC.Plan.IsFixture &&
		(result.IsDefeated || result.Damage > 0 && !result.IsDamageImmune &&
			defeatedNPC.Plan.NPCProfile.NounType == game.NounTypeCreature) {
		_, isPassiveChanged := s.applyPassiveDamage(result.IsDefeated)
		if isPassiveChanged {
			passivePackets, passiveErr := s.syncSoulRavagerPresentation(nil)
			if passiveErr != nil {
				return campaignDamageTransition{},
					fmt.Errorf("passiveKillPresentation: %w", passiveErr)
			}
			transition.immediatePackets = append(
				transition.immediatePackets, passivePackets...,
			)
		}
	}
	if result.IsDefeated && s.zone.Security() != nil {
		decision, activationErr := s.zone.Security().
			ReserveClearedPresentation(s.zone.SecurityThreats())
		if activationErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("securityReserve: %w", activationErr)
		}
		if decision.IsActivation {
			activationPackets, marshalErr := securityraknet.State(
				decision.ObjectID, decision.Teleport, true, true,
			)
			if marshalErr != nil {
				s.zone.Security().CancelPresentation(decision.RouteIndex)
				return campaignDamageTransition{},
					fmt.Errorf("securityMarshal: %w", marshalErr)
			}
			commitErr := s.zone.Security().CommitPresentation(
				decision.RouteIndex,
			)
			if commitErr != nil {
				return campaignDamageTransition{},
					fmt.Errorf("securityCommit: %w", commitErr)
			}
			transition.immediatePackets = append(
				transition.immediatePackets, activationPackets...,
			)
		}
	}
	if result.IsDefeated {
		teleporterPackets, teleporterErr := s.syncCampaignTeleporterStates()
		if teleporterErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("campaignTeleporterState: %w", teleporterErr)
		}
		transition.immediatePackets = append(
			transition.immediatePackets, teleporterPackets...,
		)
	}
	if result.IsDefeated {
		activationPackets, activationErr := s.activateTutorialTeleporter()
		if activationErr != nil {
			return campaignDamageTransition{},
				fmt.Errorf("tutorialTeleporterActivate: %w", activationErr)
		}
		transition.immediatePackets = append(
			transition.immediatePackets, activationPackets...,
		)
	}
	if result.IsDefeated && result.RemainingMarkerSetCount == 0 {
		thornObjectIDs := s.zone.DirectorDefinition().MarkerObjectIDs(
			result.MarkerSetName, nocturnaThornNounName,
		)
		if len(thornObjectIDs) != 0 {
			thornDeletePacket, thornDeleteErr := objectraknet.Delete(thornObjectIDs)
			if thornDeleteErr != nil {
				return campaignDamageTransition{},
					fmt.Errorf("campaignThornDelete: %w", thornDeleteErr)
			}
			transition.immediatePackets = append(
				transition.immediatePackets, thornDeletePacket,
			)
		}
	}
	hordeTransition := encounterTransition.Horde
	if result.IsDefeated && s.zone.Horde() != nil {
		transition.hordeTransition = hordeTransition
		if hordeTransition.IsComplete {
			statePacket, stateErr := raknet.MarshalApplication(raknet.DirectorStateMessage{
				IsHordeSpawnedPresent: true,
			})
			if stateErr != nil {
				return campaignDamageTransition{}, fmt.Errorf("hordeStateClear: %w", stateErr)
			}
			transition.immediatePackets = append(transition.immediatePackets, statePacket)
			barrierPlans := s.zone.HordeBarrierPlans()
			if len(barrierPlans) != 0 {
				barrierPackets, err := s.openCampaignHordeBarriers(barrierPlans)
				if err != nil {
					return campaignDamageTransition{}, fmt.Errorf("hordeBarrierComplete: %w", err)
				}
				transition.immediatePackets = append(transition.immediatePackets, barrierPackets...)
			}
			alertPacket, alertErr := marshalCampaignHordeAlert(tutorialHordeDefeatedClientEventID)
			if alertErr != nil {
				return campaignDamageTransition{}, fmt.Errorf("hordeDefeated: %w", alertErr)
			}
			transition.immediatePackets = append(transition.immediatePackets, alertPacket)
		}
		if hordeTransition.NextWaveActorCount != 0 {
			plans, err := s.planCampaignHordeFollowup(hordeTransition)
			if err != nil {
				return campaignDamageTransition{}, fmt.Errorf("hordeFollowup: %w", err)
			}
			transition.hordePlans = plans
			transition.hordeZone = s.zone
			// Announce the next wave with the clearing hit, before the world
			// timer's inter-wave delay. Spawn retries must not repeat the banner.
			alertPacket, alertErr := marshalCampaignHordeAlert(tutorialHordeIncomingClientEventID)
			if alertErr != nil {
				return campaignDamageTransition{}, fmt.Errorf("hordeNextIncoming: %w", alertErr)
			}
			transition.immediatePackets = append(transition.immediatePackets, alertPacket)
		}
		if hordeTransition.IsComplete {
			plans, packets, isStarted, err := s.admitCampaignGenericBossAfterHorde(
				hordeTransition.Completion,
			)
			if err != nil {
				transition.bossStartError = fmt.Errorf("hordeBossStart: %w", err)
			} else if isStarted {
				transition.immediatePlans = append(transition.immediatePlans, plans...)
				transition.immediatePackets = append(transition.immediatePackets, packets...)
				transition.catalystUnlock = s.campaignUnlockPresentationSession().
					Catalyst()
				transition.overdriveUnlock = s.campaignUnlockPresentationSession().
					Overdrive()
				transition.catalystSource = sim.Position{
					X: plans[0].Position.X, Y: plans[0].Position.Y, Z: plans[0].Position.Z,
				}
			}
		}
	}
	bossTransition := encounterTransition.Boss
	transition.bossTransition = bossTransition
	if bossTransition.IsLeaderDefeated {
		packet, err := bossraknet.LeaderDefeated()
		if err != nil {
			return campaignDamageTransition{}, fmt.Errorf("bossDefeated: %w", err)
		}
		transition.immediatePackets = append(transition.immediatePackets, packet)
	}
	if bossTransition.NextWaveActorCount != 0 {
		transition.bossZone = s.zone
	}
	if bossTransition.IsComplete {
		var packet []byte
		var err error
		isCorruptorFinalDeath := isDefeatedNPCFound && defeatedNPC.IsCorruptorStageTwo &&
			defeatedNPC.Plan.ObjectID == bossTransition.LeaderObjectID
		if isCorruptorFinalDeath ||
			s.zone.Boss().DisplayedBoss(bossTransition.LeaderObjectID) != bossTransition.LeaderObjectID {
			packet, err = bossraknet.CompleteWithoutDisplayedBoss()
		} else {
			packet, err = bossraknet.Complete(bossTransition.LeaderObjectID)
		}
		if err != nil {
			return campaignDamageTransition{}, fmt.Errorf("bossComplete: %w", err)
		}
		deathPresentation, isDeathPresentationFound :=
			zonenpc.DeathPresentationForNoun(defeatedNPC.Plan.NounName)
		isDestructorDefeated := isDefeatedNPCFound &&
			(isCorruptorFinalDeath || zoneboss.IsFinalBossNoun(defeatedNPC.Plan.NounName)) &&
			isDeathPresentationFound && deathPresentation.PresentationDuration > 0
		if isDestructorDefeated {
			transition.bossCompletionPacket = packet
			transition.bossCompletionDelay = deathPresentation.PresentationDuration
		} else {
			transition.immediatePackets = append(transition.immediatePackets, packet)
		}
	}
	isOrdinarySpawnGroup := result.IsLocusCleared &&
		isDefeatedNPCFound && !defeatedNPC.Plan.IsBoss &&
		defeatedNPC.Plan.Kind != sim.DirectorLocusHorde
	if isOrdinarySpawnGroup {
		s.zone.SaveSpawnGroupCheckpoint(result.LocusID)
	}
	if result.IsDefeated && isDefeatedNPCFound {
		transition.corruptorDeath, err = s.acceptCorruptorDeath(defeatedNPC)
		if err != nil {
			return campaignDamageTransition{}, fmt.Errorf("corruptorDeathAccept: %w", err)
		}
	}
	return transition, nil
}

func (s *gameplayPeerSession) applyEquippedLifeSteal(
	damage float32,
) ([][]byte, float32, error) {
	return s.applyLifeStealWithBonus(damage, 0)
}

func (s *gameplayPeerSession) applyLifeStealWithBonus(damage, bonus float32) ([][]byte, float32, error) {
	if s == nil || damage <= 0 ||
		s.deployedCreatureIndex >= uint32(len(s.binding.Creatures)) {
		return nil, 0, nil
	}
	creature := s.binding.Creatures[s.deployedCreatureIndex]
	lifeSteal := creature.LifeSteal + bonus
	if lifeSteal <= 0 {
		return nil, 0, nil
	}
	healing, err := game.ApplyTargetHealingReduction(
		damage*lifeSteal, s.healingTargetProfile(s.deployedCreatureIndex),
	)
	if err != nil {
		return nil, 0, fmt.Errorf("itemLifeStealReduction: %w", err)
	}
	maximumHitPoint, _, err := s.deployedResourceMaximum()
	if err != nil {
		return nil, 0, fmt.Errorf("itemLifeStealMaximum: %w", err)
	}
	previousHitPoint := s.deployedHitPoint()
	hitPoint := min(maximumHitPoint, previousHitPoint+healing)
	healedAmount := hitPoint - previousHitPoint
	overflowPackets, err := s.commitHeroHealing(s.deployedCreatureIndex, previousHitPoint, hitPoint, healing)
	if err != nil {
		return nil, 0, fmt.Errorf("itemLifeStealCommit: %w", err)
	}
	if healedAmount <= 0 {
		return overflowPackets, 0, nil
	}
	packets, err := abilityraknet.ChannelDrainHealing(
		s.deployedObjectID, hitPoint, healedAmount,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("itemLifeStealMarshal: %w", err)
	}
	resourcePacket, err := s.marshalCampaignCharacterResource(
		s.deployedCreatureIndex,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("itemLifeStealResource: %w", err)
	}
	packets = append(packets, resourcePacket)
	return append(packets, overflowPackets...), healedAmount, nil
}

func (s *gameplayPeerSession) planCampaignHordeFollowup(
	transition zonehorde.Transition,
) ([]zonenpc.SpawnPlan, error) {
	plans, err := s.zone.PlanHordeFollowup(
		transition, s.deployedObjectID, s.binding.GameID,
	)
	if err != nil {
		return nil, fmt.Errorf("hordePlan: %w", err)
	}
	return plans, nil
}

func (s *gameplayPeerSession) admitReservedCampaignHorde(
	markerSetName string, plans []zonenpc.SpawnPlan,
) error {
	if s == nil || len(plans) == 0 || markerSetName == "" {
		return errors.New("horde reservation invalid")
	}
	err := s.zone.AdmitHordeWave(
		s.deployedObjectID, markerSetName, plans,
	)
	if err != nil {
		return fmt.Errorf("hordeAdmit: %w", err)
	}
	return nil
}

func campaignDeathTarget(target zoneNPCDeathDefinition) deathraknet.Target {
	return deathraknet.Target{
		ObjectID: target.objectID,
		Position: sim.Position{
			X: target.position.X, Y: target.position.Y, Z: target.position.Z,
		},
		OrdinaryDeathAnimation: target.ordinaryDeathAnimation,
		IsAnimationSuppressed:  target.isDeathAnimationSuppressed,
		CorpseFadeDelay:        target.corpseFadeDelay,
		GraphicsState:          target.graphicsState,
		ReplacementNoun:        target.replacementNoun,
		ReplacementScale:       target.replacementScale,
		Rotation:               target.rotation,
		ExplosionEffectName:    target.explosionEffectName,
		IsSimpleSwarmEffect:    target.isSimpleSwarmDeathEffect,
		CreatureType:           target.creatureType, IsCreatureTypeKnown: target.isCreatureTypeKnown,
		IsFixture:           target.isFixture,
		IsBoss:              target.isBoss,
		IsRemnantRetained:   target.isRemnantRetained,
		IsImmediateDelete:   target.isImmediateDelete,
		IsCollisionRetained: target.isCollisionRetained,
		DeleteDelay:         target.deleteDelay,
	}
}

func (r campaignNPCActionRuntime) spawnLoot(
	sessionKey string, generation uint64,
	enemy zonenpc.Snapshot, sourceTime uint64,
) ([][]byte, error) {
	if !enemy.IsDefeated || enemy.Plan.IsLootSuppressed {
		return nil, nil
	}
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		!peerSession.isZoneTerminal()
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	enemy, rewardErr := peerSession.campaignDeathRewardSnapshot(enemy)
	if rewardErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("deathRewardClass: %w", rewardErr)
	}
	if r.deferDestructorLootLocked(peerSession, enemy, sourceTime) {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	packets := r.spawnLootLocked(&peerSession, enemy, sourceTime)
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	return packets, nil
}

func (e campaignNPCActionRuntime) spawnLootLocked(
	peerSession *gameplayPeerSession, enemy zonenpc.Snapshot, sourceTime uint64,
) [][]byte {
	isTutorial := peerSession.binding.Mode == game.ModeTutorial
	isVerdanthTotem := zonenpc.IsVerdanthTotem(enemy.Plan)
	equipmentPackets := make([][]byte, 0)
	var equipmentErr error
	orbPackets := make([][]byte, 0)
	var orbErr error
	if !isVerdanthTotem {
		orbPackets, _, orbErr = peerSession.spawnCampaignNPCOrb(
			enemy, sourceTime, e.now(), e.registry,
		)
	}
	crystalPackets := make([][]byte, 0)
	var crystalErr error
	if zoneunlock.AreCatalystDropsUnlocked(peerSession.binding) {
		crystalPackets, _, crystalErr = peerSession.spawnCampaignNPCCrystal(
			enemy, e.program.CrystalDefinitions,
			e.program.CrystalLevelOffsets, sourceTime,
		)
		if crystalErr == nil {
			for candidateSessionKey, candidate := range e.registry.sessions {
				if candidate.zone != peerSession.zone {
					continue
				}
				candidate.campaignCrystalDropBag = peerSession.campaignCrystalDropBag
				e.registry.sessions[candidateSessionKey] = candidate
			}
		}
	}
	dnaPackets := make([][]byte, 0)
	var dnaErr error
	if !isTutorial && !isVerdanthTotem {
		dnaPackets, _, dnaErr = peerSession.spawnCampaignNPCDNA(
			enemy, sourceTime, e.now(),
		)
	}
	if !isTutorial && !enemy.Plan.IsFixture {
		equipmentPackets, _, equipmentErr = peerSession.spawnCampaignNPCEquipment(
			enemy, e.gameplayJoin, sourceTime, false,
		)
		if equipmentErr == nil {
			for candidateSessionKey, candidate := range e.registry.sessions {
				if candidate.zone != peerSession.zone {
					continue
				}
				candidate.campaignEquipmentDropBag = peerSession.campaignEquipmentDropBag
				e.registry.sessions[candidateSessionKey] = candidate
			}
		}
	}
	if equipmentErr != nil {
		e.logger.Printf(
			"RakNet campaign enemy loot not generated actor=%d: %v",
			enemy.Plan.ObjectID, equipmentErr,
		)
	}
	if orbErr != nil {
		e.logger.Printf(
			"RakNet campaign enemy orb not generated actor=%d: %v",
			enemy.Plan.ObjectID, orbErr,
		)
	}
	if crystalErr != nil {
		e.logger.Printf(
			"RakNet campaign enemy crystal not generated actor=%d: %v",
			enemy.Plan.ObjectID, crystalErr,
		)
	}
	if dnaErr != nil {
		e.logger.Printf(
			"RakNet campaign enemy DNA not generated actor=%d: %v",
			enemy.Plan.ObjectID, dnaErr,
		)
	}
	packets := append(orbPackets, crystalPackets...)
	packets = append(packets, dnaPackets...)
	packets = append(packets, equipmentPackets...)
	return packets
}

type campaignExperienceMember struct {
	sessionKey string
	generation uint64
	userID     uint64
	gameID     uint32
	playerSlot uint16
	startingXP uint32
	bonus      float32
}

func (r campaignDamageRuntime) publishExperience(
	sessionKey string, generation uint64, objectID uint32, baseExperience uint32,
) ([][]byte, error) {
	if baseExperience == 0 {
		return nil, nil
	}
	r.registry.mutex.RLock()
	source, isSourceFound := r.registry.sessions[sessionKey]
	if !isSourceFound || source.generation != generation || source.zone == nil {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	members := make(map[uint64]campaignExperienceMember)
	for candidateKey, candidate := range r.registry.sessions {
		if candidate.zone != source.zone || candidate.binding.IsServerBot || candidate.binding.UserID == 0 ||
			candidate.deployedCreatureIndex >= uint32(len(candidate.binding.Creatures)) {
			continue
		}
		current, isFound := members[candidate.binding.UserID]
		if isFound && current.generation > candidate.generation {
			continue
		}
		startingXP := uint32(max(float32(0), candidate.binding.StartingAvatarXP))
		members[candidate.binding.UserID] = campaignExperienceMember{
			sessionKey: candidateKey, generation: candidate.generation,
			userID: candidate.binding.UserID, gameID: candidate.binding.GameID,
			playerSlot: candidate.binding.Slot, startingXP: startingXP,
			bonus: candidate.binding.Creatures[candidate.deployedCreatureIndex].
				PlayerExperienceIncrease,
		}
	}
	r.registry.mutex.RUnlock()
	partyExperience := float64(baseExperience)
	if source.binding.Mode == game.ModeChain {
		partyExperience = source.zone.PartyExperience(baseExperience)
	}
	memberAwards := make(map[uint64]uint32, len(members))
	for userID, member := range members {
		multiplier := max(float64(0), 1+float64(member.bonus))
		modified := math.Floor(partyExperience*multiplier + 0.5)
		if modified <= 0 {
			continue
		}
		if modified > float64(math.MaxUint32) {
			modified = float64(math.MaxUint32)
		}
		memberAwards[userID] = uint32(modified)
	}
	if len(memberAwards) == 0 {
		return nil, nil
	}
	totals, isAccepted, err := source.zone.RecordNPCExperience(
		objectID, baseExperience, memberAwards,
	)
	if err != nil {
		return nil, fmt.Errorf("experienceRecord: %w", err)
	}
	if !isAccepted {
		return nil, nil
	}
	var overdriveEnergy float32
	var isOverdriveRecharged bool
	r.registry.mutex.Lock()
	for userID, total := range totals {
		member, isFound := members[userID]
		if !isFound || total > ^uint32(0)-member.startingXP {
			continue
		}
		candidate, isSessionFound := r.registry.sessions[member.sessionKey]
		if !isSessionFound || candidate.generation != member.generation ||
			candidate.zone != source.zone {
			continue
		}
		cumulativeXP := member.startingXP + total
		candidate.binding.AvatarXP = float32(cumulativeXP)
		candidate.binding.AvatarLevel = sporenet.AccountLevelForExperience(cumulativeXP)
		r.registry.sessions[member.sessionKey] = candidate
	}
	killerSession, isKillerFound := r.registry.sessions[sessionKey]
	if isKillerFound && killerSession.generation == generation &&
		killerSession.zone == source.zone {
		charge := killerSession.overdriveKillCharge(objectID)
		now := time.Now()
		overdriveEnergy, isOverdriveRecharged = killerSession.rechargeOverdrive(charge, now)
		if isOverdriveRecharged {
			r.registry.sessions[sessionKey] = killerSession
		}
		if killerSession.binding.Mode == game.ModeChain && charge > 0 {
			err = r.registry.rechargeTeammatesLocked(killerSession, charge, now)
			if err != nil {
				r.registry.mutex.Unlock()
				return nil, fmt.Errorf("teamOverdrive: %w", err)
			}
		}
	}
	r.registry.mutex.Unlock()
	packets := make([][]byte, 0, 2)
	if isOverdriveRecharged {
		overdrivePacket, marshalErr := raknet.MarshalApplication(
			raknet.LabsPlayerOverdriveEnergyMessage{
				Slot: uint8(source.binding.Slot), Energy: overdriveEnergy,
			},
		)
		if marshalErr != nil {
			return nil, fmt.Errorf("experienceOverdrive: %w", marshalErr)
		}
		packets = append(packets, overdrivePacket)
	}
	for userID, total := range totals {
		member, isFound := members[userID]
		if !isFound || total > math.MaxUint32-member.startingXP {
			continue
		}
		cumulativeXP := member.startingXP + total
		level := sporenet.AccountLevelForExperience(cumulativeXP)
		update := game.PlayerLevelUpdate{Level: level, XP: float32(cumulativeXP)}
		if member.sessionKey != sessionKey {
			if r.gameplayJoin != nil {
				r.gameplayJoin.RequestPlayerLevelUpdate(int64(userID), member.gameID, update)
			}
			continue
		}
		progressionPacket, marshalErr := heroraknet.Progression(
			heroraknet.ProgressionRequest{
				PlayerIndex: uint8(member.playerSlot), AvatarLevel: level,
				AvatarXP: float32(cumulativeXP),
			},
		)
		if marshalErr != nil {
			return nil, fmt.Errorf("experienceMarshal: %w", marshalErr)
		}
		packets = append(packets, progressionPacket)
	}
	return packets, nil
}

type campaignDeathRuntime struct {
	timer  zone.Timer
	logger *log.Logger
}

type campaignDeathDeadline struct {
	zone     *zone.Zone
	objectID uint32
	run      *deathraknet.Run
	deadline time.Duration
	isFinal  bool
	logger   *log.Logger
}

func (d campaignDeathDeadline) execute() {
	if d.zone == nil || d.run == nil {
		return
	}
	death := d.zone.Death()
	event, isCurrent, err := death.Advance(
		context.Background(), d.objectID, d.run, d.deadline,
	)
	if err != nil {
		death.Remove(d.objectID, d.run)
		if d.logger != nil {
			d.logger.Printf(
				"Campaign instance death advance failed object=%d deadline=%s: %v",
				d.objectID, d.deadline, err,
			)
		}
		return
	}
	if !isCurrent {
		return
	}
	err = d.zone.RecordNPCDeaths(context.Background(), event, 0, 0)
	if err != nil {
		if d.logger != nil {
			d.logger.Printf(
				"Campaign instance death objective failed object=%d deadline=%s: %v",
				d.objectID, d.deadline, err,
			)
		}
	}
	if d.isFinal {
		death.CompleteDeadline(d.objectID, d.run, d.deadline)
	}
}

func (r campaignDeathRuntime) schedule(
	zone *zone.Zone, objectID uint32, run *deathraknet.Run,
) error {
	if run != nil && run.State().IsMarkedForDeletion {
		run.Stop()
		return nil
	}
	if r.timer == nil || zone == nil || zone.Death() == nil {
		return errors.New("campaign death timer unavailable")
	}
	if objectID == 0 || run == nil {
		return errors.New("campaign death run invalid")
	}
	death := zone.Death()
	err := death.Add(objectID, run)
	if err != nil {
		return fmt.Errorf("deathAdd: %w", err)
	}
	deadline := run.Deadlines()
	for index, current := range deadline {
		step := campaignDeathDeadline{
			zone: zone, objectID: objectID, run: run,
			deadline: current, isFinal: index == len(deadline)-1,
			logger: r.logger,
		}
		cancel, scheduleErr := r.timer.Schedule(current, step.execute)
		if scheduleErr != nil {
			death.Remove(objectID, run)
			return fmt.Errorf("deathSchedule[%d]: %w", index, scheduleErr)
		}
		scheduleErr = death.AddCancel(
			objectID, run, zonedeath.Cancel(cancel),
		)
		if scheduleErr != nil {
			cancel()
			death.Remove(objectID, run)
			return fmt.Errorf("deathCancel[%d]: %w", index, scheduleErr)
		}
	}
	return nil
}

var _ zonedeath.Run = (*deathraknet.Run)(nil)

func (r campaignNPCActionRuntime) scheduleEnemyDeath(
	packet raknet.Packet, sessionKey string, generation uint64,
	targetID uint32, run *deathraknet.Run,
) error {
	if run != nil && run.State().IsMarkedForDeletion {
		run.Stop()
		return nil
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation
	instance := peerSession.zone
	r.registry.mutex.RUnlock()
	if !isCurrent {
		return errors.New("enemy death session replaced")
	}
	if r.death.timer != nil && instance != nil {
		err := r.death.schedule(instance, targetID, run)
		if err != nil {
			return fmt.Errorf("instanceDeath: %w", err)
		}
		return nil
	}
	deathProducers := make(
		[]raknet.ScheduledPacketProducer, 0, len(run.Deadlines()),
	)
	for _, deadline := range run.Deadlines() {
		deathProducers = append(deathProducers, raknet.ScheduledPacketProducer{
			Delay: deadline,
			Produce: r.enemyDeathProducer(
				sessionKey, generation, targetID, run, deadline,
			),
		})
	}
	deathProducers = r.registry.producerGuard.scheduledProducers(sessionKey, deathProducers)
	var cancel raknet.CancelSchedule
	var err error
	if packet.ScheduleGroupResult != nil {
		cancel, err = packet.ScheduleGroupResult(
			deathProducers,
			r.retireEnemyDeath(sessionKey, generation, targetID, run),
		)
	} else if packet.ScheduleGroup != nil {
		cancel, err = packet.ScheduleGroup(deathProducers)
	} else {
		err = errors.New("enemy death scheduler unavailable")
	}
	if err != nil {
		return fmt.Errorf("peerDeath: %w", err)
	}
	if cancel == nil {
		return errors.New("peer death cancellation unavailable")
	}
	run.SetCancel(cancel)
	r.registry.mutex.Lock()
	latestSession, isLatestFound := r.registry.sessions[sessionKey]
	if isLatestFound && latestSession.generation == generation {
		if latestSession.enemyDeaths == nil {
			latestSession.enemyDeaths = make(map[uint32]*deathraknet.Run)
		}
		latestSession.enemyDeaths[targetID] = run
		r.registry.sessions[sessionKey] = latestSession
	}
	r.registry.mutex.Unlock()
	return nil
}

type campaignNPCDeathStep struct {
	registry   *gameplaySessionRegistry
	logger     *log.Logger
	sessionKey string
	generation uint64
	targetID   uint32
	run        *deathraknet.Run
	deadline   time.Duration
}

func (s campaignNPCDeathStep) produce() ([][]byte, error) {
	s.registry.mutex.Lock()
	peerSession, isFound := s.registry.sessions[s.sessionKey]
	isCurrent := isFound && peerSession.generation == s.generation &&
		peerSession.enemyDeaths[s.targetID] == s.run
	if !isCurrent {
		s.registry.mutex.Unlock()
		return nil, nil
	}
	packets, err := s.run.Advance(context.Background(), s.deadline)
	if err != nil {
		s.registry.mutex.Unlock()
		return nil, fmt.Errorf(
			"enemyDeathAdvance[%d/%s]: %w", s.targetID, s.deadline, err,
		)
	}
	if peerSession.zone != nil {
		err = peerSession.zone.RecordNPCDeaths(
			context.Background(), s.run.DrainProjection(),
			peerSession.binding.UserID, s.generation,
		)
		if err != nil {
			if s.logger != nil {
				s.logger.Printf(
					"RakNet enemy-death objective omitted object=%d: %v",
					s.targetID, err,
				)
			}
		}
	}
	if s.run.IsFinalDeadline(s.deadline) {
		if peerSession.zone != nil && peerSession.zone.Security() != nil {
			decision, activationErr := peerSession.zone.Security().
				ReserveClearedPresentation(peerSession.zone.SecurityThreats())
			if activationErr != nil {
				s.registry.mutex.Unlock()
				return nil, fmt.Errorf(
					"enemyDeathSecurityReserve[%d]: %w",
					s.targetID, activationErr,
				)
			}
			if decision.IsActivation {
				activationPackets, marshalErr := securityraknet.State(
					decision.ObjectID, decision.Teleport, true, true,
				)
				if marshalErr != nil {
					peerSession.zone.Security().CancelPresentation(
						decision.RouteIndex,
					)
					s.registry.mutex.Unlock()
					return nil, fmt.Errorf(
						"enemyDeathSecurityMarshal[%d]: %w",
						s.targetID, marshalErr,
					)
				}
				commitErr := peerSession.zone.Security().CommitPresentation(
					decision.RouteIndex,
				)
				if commitErr != nil {
					s.registry.mutex.Unlock()
					return nil, fmt.Errorf(
						"enemyDeathSecurityCommit[%d]: %w",
						s.targetID, commitErr,
					)
				}
				packets = append(packets, activationPackets...)
			}
		}
		teleporterPackets, teleporterErr := peerSession.syncCampaignTeleporterStates()
		if teleporterErr != nil {
			s.registry.mutex.Unlock()
			return nil, fmt.Errorf(
				"enemyDeathCampaignTeleporter[%d]: %w",
				s.targetID, teleporterErr,
			)
		}
		packets = append(packets, teleporterPackets...)
		activationPackets, activationErr := peerSession.activateTutorialTeleporter()
		if activationErr != nil {
			s.registry.mutex.Unlock()
			return nil, fmt.Errorf(
				"enemyDeathTutorialTeleporter[%d]: %w",
				s.targetID, activationErr,
			)
		}
		packets = append(packets, activationPackets...)
		s.run.ClearCancel()
		delete(peerSession.enemyDeaths, s.targetID)
		s.registry.sessions[s.sessionKey] = peerSession
	}
	s.registry.mutex.Unlock()
	return packets, nil
}

type campaignNPCDeathFailure struct {
	registry   *gameplaySessionRegistry
	logger     *log.Logger
	sessionKey string
	generation uint64
	targetID   uint32
	run        *deathraknet.Run
}

func (f campaignNPCDeathFailure) handle(scheduleErr error) {
	f.registry.mutex.Lock()
	peerSession, isFound := f.registry.sessions[f.sessionKey]
	isCurrent := isFound && peerSession.generation == f.generation &&
		peerSession.enemyDeaths[f.targetID] == f.run
	if isCurrent {
		f.run.ClearCancel()
		delete(peerSession.enemyDeaths, f.targetID)
		f.registry.sessions[f.sessionKey] = peerSession
	}
	f.registry.mutex.Unlock()
	if !isCurrent {
		return
	}
	f.run.Stop()
	f.logger.Printf(
		"RakNet enemy-death simulator stopped after schedule failure for %s/%d: %v",
		f.sessionKey, f.targetID, scheduleErr,
	)
}

func (r campaignNPCActionRuntime) enemyDeathProducer(
	sessionKey string, generation uint64, targetID uint32, run *deathraknet.Run,
	deadline time.Duration,
) func() ([][]byte, error) {
	step := campaignNPCDeathStep{
		registry: r.registry, logger: r.logger,
		sessionKey: sessionKey, generation: generation,
		targetID: targetID, run: run, deadline: deadline,
	}
	return step.produce
}

func (r campaignNPCActionRuntime) retireEnemyDeath(
	sessionKey string, generation uint64, targetID uint32, run *deathraknet.Run,
) func(error) {
	failure := campaignNPCDeathFailure{
		registry: r.registry, logger: r.logger, sessionKey: sessionKey,
		generation: generation, targetID: targetID, run: run,
	}
	return failure.handle
}

type campaignPlasmaModifierKey struct {
	targetID uint32
	kind     zoneability.PlasmaModifierKind
}

type campaignPlasmaModifierRun struct {
	activationID uint64
	modifier     *campaignNPCModifierRun
	kind         zoneability.PlasmaModifierKind
	targetID     uint32
	expiresAt    time.Time
	cancel       raknet.CancelSchedule
	creature     game.GameplayCreature
	sourceID     uint32
	tick         time.Duration
}

func (e *campaignPlasmaModifierRun) key() campaignPlasmaModifierKey {
	return campaignPlasmaModifierKey{targetID: e.targetID, kind: e.kind}
}

// Build 103 chunk 149 calls TakeDamage with the caster snapshot on each tick.
func (e campaignDamageRuntime) periodicCritical(random *sim.SimulatorRandom, creature game.GameplayCreature,
	difficulty uint32, damage float32,
) (sim.CriticalDamageResult, error) {
	result, err := sim.ResolveCriticalDamage(random, damage, difficulty, sim.CriticalProfile{
		Rating: creature.CriticalRating, AutoCrit: creature.AutoCrit, DamageIncrease: creature.CriticalDamageIncrease,
	}, e.npc.program.Critical)
	if err != nil {
		return sim.CriticalDamageResult{}, fmt.Errorf("periodicRoll: %w", err)
	}
	return result, nil
}

type campaignPlasmaBurnStep struct {
	creature       game.GameplayCreature
	runtime        campaignDamageRuntime
	packet         raknet.Packet
	sessionKey     string
	generation     uint64
	sourceObjectID uint32
	targetObjectID uint32
	timestamp      uint64
	binding        game.GameplayBinding
	plan           zoneability.PlasmaModifierPlan
	run            *campaignPlasmaModifierRun
	tickIndex      int
	deadline       time.Duration
}

func (s campaignPlasmaBurnStep) produce() ([][]byte, error) {
	s.runtime.registry.mutex.Lock()
	peerSession, isFound := s.runtime.registry.sessions[s.sessionKey]
	isCurrent := isFound && peerSession.generation == s.generation &&
		peerSession.campaignPlasmaModifiers[s.run.key()] == s.run &&
		peerSession.zone.NPCs() != nil
	if !isCurrent {
		s.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	target, isTargetFound := peerSession.zone.NPCs().NPC(s.targetObjectID)
	if !isTargetFound || target.IsDefeated {
		s.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	damage, err := sim.SelectRankDamage(
		peerSession.zone.Population().Random(),
		sim.DamageRange{
			Minimum: s.plan.Damage.Minimum,
			Maximum: s.plan.Damage.Maximum,
		},
	)
	if err != nil {
		s.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaBurnDamage[%d]: %w", s.tickIndex, err)
	}
	critical, err := s.runtime.periodicCritical(peerSession.zone.Population().Random(), s.creature, s.binding.Difficulty, damage)
	if err != nil {
		s.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaBurnCritical[%d]: %w", s.tickIndex, err)
	}
	damageResult, err := peerSession.zone.NPCs().Hit(zonenpc.HitRequest{
		SourceObjectID: s.sourceObjectID, TargetObjectID: s.targetObjectID, Damage: critical.Damage,
		IsCritical: critical.IsCritical, IsPeriodic: true,
		Metadata: zonenpc.DamageMetadata{DamageSource: 1, DamageType: 3, IsDamageTypeKnown: true, DescriptorMask: 36},
	})
	if err != nil {
		s.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaBurnCommit[%d]: %w", s.tickIndex, err)
	}
	transition, err := peerSession.applyCampaignDamageTransition(damageResult)
	if err != nil {
		s.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaBurnTransition[%d]: %w", s.tickIndex, err)
	}
	s.runtime.registry.sessions[s.sessionKey] = peerSession
	s.runtime.registry.mutex.Unlock()
	result := zoneability.AreaResult{Snapshot: target, Damage: damageResult, IsCritical: critical.IsCritical}
	packet, err := s.runtime.publishAreaResults(
		s.packet, s.sessionKey, s.generation, s.sourceObjectID,
		s.timestamp+uint64(s.deadline/time.Millisecond), s.binding,
		[]zoneability.AreaResult{result},
		[]campaignDamageTransition{transition}, nil, false,
	)
	if err != nil {
		return nil, fmt.Errorf("plasmaBurnPublish[%d]: %w", s.tickIndex, err)
	}
	return packet, nil
}

type campaignPlasmaModifierExpiryStep struct {
	runtime        campaignDamageRuntime
	sessionKey     string
	generation     uint64
	targetObjectID uint32
	run            *campaignPlasmaModifierRun
	modifier       *campaignNPCModifierRun
}

func (s campaignPlasmaModifierExpiryStep) produce() ([][]byte, error) {
	s.runtime.registry.mutex.Lock()
	peerSession, isFound := s.runtime.registry.sessions[s.sessionKey]
	isCurrent := isFound && peerSession.generation == s.generation &&
		peerSession.removeCampaignPlasmaModifier(s.run)
	if isCurrent {
		s.runtime.registry.sessions[s.sessionKey] = peerSession
	}
	s.runtime.registry.mutex.Unlock()
	isCreated, err := s.modifier.release(s.runtime.npc.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("plasmaModifierDeleteRelease: %w", err)
	}
	if !isCurrent || !isCreated {
		return nil, nil
	}
	packet, err := effectraknet.ModifierDelete(
		s.targetObjectID, s.modifier.instanceID,
	)
	if err != nil {
		return nil, fmt.Errorf("plasmaModifierDelete: %w", err)
	}
	return [][]byte{packet}, nil
}

func (s *gameplayPeerSession) installCampaignPlasmaModifier(
	run *campaignPlasmaModifierRun,
) (*campaignPlasmaModifierRun, error) {
	if s == nil || run == nil || run.modifier == nil || run.targetID == 0 ||
		run.expiresAt.IsZero() {
		return nil, errors.New("plasma modifier install invalid")
	}
	err := s.trackCampaignNPCModifier(run.modifier)
	if err != nil {
		return nil, fmt.Errorf("plasmaModifierTrack: %w", err)
	}
	if s.campaignPlasmaModifiers == nil {
		s.campaignPlasmaModifiers = make(map[campaignPlasmaModifierKey]*campaignPlasmaModifierRun)
	}
	key := run.key()
	previous := s.campaignPlasmaModifiers[key]
	s.campaignPlasmaModifiers[key] = run
	return previous, nil
}

func (s *gameplayPeerSession) removeCampaignPlasmaModifier(
	run *campaignPlasmaModifierRun,
) bool {
	if s == nil || run == nil || s.campaignPlasmaModifiers[run.key()] != run {
		return false
	}
	if run.kind == zoneability.PlasmaModifierShock && s.zone.NPCs() != nil {
		s.zone.NPCs().ClearStunModifier(run.targetID, run.modifier.instanceID)
	}
	delete(s.campaignPlasmaModifiers, run.key())
	s.untrackCampaignNPCModifier(run.modifier)
	return true
}

func (s *gameplayPeerSession) stopCampaignPlasmaModifiers(pool *modifierPool) {
	if s == nil {
		return
	}
	for key, run := range s.campaignPlasmaModifiers {
		if run.cancel != nil {
			run.cancel()
		}
		if run.kind == zoneability.PlasmaModifierShock &&
			s.zone.NPCs() != nil {
			s.zone.NPCs().ClearStunModifier(run.targetID, run.modifier.instanceID)
		}
		s.untrackCampaignNPCModifier(run.modifier)
		if run.modifier != nil && pool != nil {
			_, _ = run.modifier.release(pool)
		}
		delete(s.campaignPlasmaModifiers, key)
	}
}

func (r campaignDamageRuntime) publishPlasmaModifier(
	packet raknet.Packet, sessionKey string, generation uint64,
	sourceObjectID uint32, targetObjectID uint32, timestamp uint64,
	binding game.GameplayBinding, plan zoneability.PlasmaModifierPlan,
	creature game.GameplayCreature,
) ([][]byte, error) {
	if plan.Kind == zoneability.PlasmaModifierShock {
		r.registry.mutex.RLock()
		peerSession, isFound := r.registry.sessions[sessionKey]
		if isFound && peerSession.generation == generation &&
			peerSession.zone != nil && peerSession.zone.NPCs() != nil {
			target, isTargetFound := peerSession.zone.NPCs().NPC(targetObjectID)
			if isTargetFound {
				plan.Duration = zonenpc.CrowdControlDuration(target.Plan, plan.Duration)
			}
		}
		r.registry.mutex.RUnlock()
	}
	modifier, err := newCampaignNPCModifierRun(r.npc.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("plasmaModifierRun: %w", err)
	}
	run := &campaignPlasmaModifierRun{
		activationID: r.activationID,
		modifier:     modifier, kind: plan.Kind, targetID: targetObjectID,
		expiresAt: r.npc.now().Add(plan.Duration),
		creature:  creature, sourceID: sourceObjectID, tick: plan.Tick,
	}
	createPacket, err := effectraknet.ModifierCreate(
		effectraknet.ModifierCreateRequest{
			SourceObjectID: sourceObjectID,
			TargetObjectID: targetObjectID,
			ModifierID:     plan.ModifierID,
			InstanceID:     modifier.instanceID,
			Duration:       plan.Duration,
			Timestamp:      timestamp,
		},
	)
	if err != nil {
		_, releaseErr := modifier.release(r.npc.modifierPool)
		return nil, fmt.Errorf("plasmaModifierCreate: %w", errors.Join(err, releaseErr))
	}
	producers := make([]raknet.ScheduledPacketProducer, 0, 6)
	if plan.Kind == zoneability.PlasmaModifierBurn {
		if plan.Tick <= 0 || plan.Duration%plan.Tick != 0 {
			_, releaseErr := modifier.release(r.npc.modifierPool)
			if releaseErr != nil {
				return nil, fmt.Errorf("plasmaBurnTimingRelease: %w", releaseErr)
			}
			return nil, errors.New("plasma burn timing invalid")
		}
		tickCount := int(plan.Duration / plan.Tick)
		for tickIndex := 1; tickIndex <= tickCount; tickIndex++ {
			deadline := time.Duration(tickIndex) * plan.Tick
			step := campaignPlasmaBurnStep{
				creature: creature,
				runtime:  r, packet: packet, sessionKey: sessionKey,
				generation: generation, sourceObjectID: sourceObjectID,
				targetObjectID: targetObjectID, timestamp: timestamp,
				binding: binding, plan: plan, run: run,
				tickIndex: tickIndex, deadline: deadline,
			}
			producers = append(producers, raknet.ScheduledPacketProducer{
				Delay:   deadline,
				Produce: step.produce,
			})
		}
	}
	expiryStep := campaignPlasmaModifierExpiryStep{
		runtime: r, sessionKey: sessionKey, generation: generation,
		targetObjectID: targetObjectID, run: run, modifier: modifier,
	}
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay:   plan.Duration,
		Produce: expiryStep.produce,
	})
	sortScheduledPacketProducersByDelay(producers)
	cancel, scheduleErr := scheduleNPCProducers(r.registry, packet, producers)
	if scheduleErr != nil {
		_, releaseErr := modifier.release(r.npc.modifierPool)
		return nil, fmt.Errorf("plasmaModifierSchedule: %w", errors.Join(scheduleErr, releaseErr))
	}
	run.cancel = cancel
	r.registry.mutex.Lock()
	currentSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && currentSession.generation == generation &&
		currentSession.zone.NPCs() != nil
	var previous *campaignPlasmaModifierRun
	reaction := laserModifierReaction{}
	if isCurrent && plan.Kind == zoneability.PlasmaModifierShock {
		var isAdmitted bool
		reaction, isAdmitted, err = r.registry.admitLaserControlModifierLocked(&currentSession,
			sourceObjectID, targetObjectID, modifier.instanceID, sim.AbilityStatusKindStun, r.npc.now(), run.expiresAt)
		isCurrent = err == nil && isAdmitted
	}
	if isCurrent {
		previous, err = currentSession.installCampaignPlasmaModifier(run)
		isCurrent = err == nil
	}
	if !isCurrent && plan.Kind == zoneability.PlasmaModifierShock &&
		currentSession.zone.NPCs() != nil {
		currentSession.zone.NPCs().ClearStunModifier(targetObjectID, run.modifier.instanceID)
	}
	if isCurrent {
		r.registry.queueLaserControlReactionLocked(sessionKey, &currentSession, reaction)
	}
	r.registry.mutex.Unlock()
	if !isCurrent {
		cancel()
		_, releaseErr := modifier.release(r.npc.modifierPool)
		if err != nil {
			return nil, fmt.Errorf("plasmaModifierInstall: %w", errors.Join(err, releaseErr))
		}
		if releaseErr != nil {
			return nil, fmt.Errorf("plasmaModifierRelease: %w", releaseErr)
		}
		return nil, nil
	}
	packets := make([][]byte, 0, 2)
	if previous != nil {
		if previous.cancel != nil {
			previous.cancel()
		}
		r.registry.mutex.Lock()
		latestSession, isLatestFound := r.registry.sessions[sessionKey]
		if isLatestFound && latestSession.generation == generation {
			latestSession.untrackCampaignNPCModifier(previous.modifier)
			if previous.kind == zoneability.PlasmaModifierShock &&
				latestSession.zone.NPCs() != nil {
				latestSession.zone.NPCs().ClearStunModifier(
					previous.targetID, previous.modifier.instanceID,
				)
			}
			r.registry.sessions[sessionKey] = latestSession
		}
		r.registry.mutex.Unlock()
		isCreated, releaseErr := previous.modifier.release(r.npc.modifierPool)
		if releaseErr != nil {
			return nil, fmt.Errorf("plasmaModifierReplaceRelease: %w", releaseErr)
		}
		if isCreated {
			deletePacket, deleteErr := effectraknet.ModifierDelete(
				targetObjectID, previous.modifier.instanceID,
			)
			if deleteErr != nil {
				return nil, fmt.Errorf("plasmaModifierReplaceDelete: %w", deleteErr)
			}
			packets = append(packets, deletePacket)
		}
	}
	if modifier.create() {
		packets = append(packets, createPacket)
	}
	return packets, nil
}

func campaignNPCProjectileAbility(
	profile zonenpc.ActionProfile,
) (sim.AbilityDefinition, error) {
	if profile.ProjectileNoun == "" || profile.ProjectileSpeed <= 0 ||
		profile.ProjectileDistance <= 0 || profile.HitDelay <= 0 ||
		profile.ReleaseDelay < profile.HitDelay ||
		profile.Cooldown <= 0 {
		return sim.AbilityDefinition{}, errors.New("enemy projectile invalid")
	}
	return sim.AbilityDefinition{
		Name: profile.AbilityName, Kind: sim.AbilityKindProjectile,
		AnimationName:    profile.AnimationName,
		ProjectileNoun:   profile.ProjectileNoun,
		TrailEffectName:  profile.TrailEffectName,
		MuzzleEffectName: profile.SourceEffectName,
		ImpactEffectName: profile.ImpactEffectName,
		HitEffectName:    profile.ProjectileHitEffectName,
		MissEffectName:   profile.MissEffectName,
		Speed:            profile.ProjectileSpeed, Distance: profile.ProjectileDistance,
		HitDelay: profile.HitDelay, ReleaseDelay: profile.ReleaseDelay,
		Cooldown: profile.Cooldown, MinimumDamage: profile.MinimumDamage,
		MaximumDamage:     profile.MaximumDamage,
		DamageCoefficient: profile.DamageCoefficient, Range: profile.Range,
	}, nil
}

func campaignNPCProjectileEndpoints(
	enemy zonenpc.Snapshot, target zone.NPCTarget,
	geometry zoneability.ProjectileCollisionGeometry,
	physics zoneNounPhysics,
) (game.Vec3, game.Vec3) {
	source := enemy.Plan.Position
	targetPosition := target.Position
	sourceHeight := max(
		enemy.Plan.NPCProfile.FootprintRadius,
		(physics.BoundMinimum.Z+physics.BoundMaximum.Z)*0.5,
	)
	targetHeight := max(
		target.FootprintRadius,
		(geometry.TargetMinimum.Z+geometry.TargetMaximum.Z)*0.5,
	)
	if footprint := enemy.Plan.NPCProfile.ActorFootprint; footprint != nil {
		sourceHeight = footprint.ProjectileCenterHeight(enemy.Plan.RuntimeObjectScale(), sourceHeight)
	}
	source.Z += max(float32(0), sourceHeight)
	targetPosition.Z += max(float32(0), targetHeight)
	return source, targetPosition
}

func campaignProjectileLaunchPosition(
	sourcePosition game.Vec3, targetPosition game.Vec3, footprintRadius float32,
) game.Vec3 {
	direction := targetPosition.Sub(sourcePosition)
	distance := direction.Length()
	if distance <= 0 || footprintRadius <= 0 {
		return sourcePosition
	}
	return sourcePosition.Add(direction.Scale(footprintRadius / distance))
}

func campaignProjectileAimPosition(
	targetPosition game.Vec3,
	footprintRadius float32,
	geometry zonenpc.ProjectileGeometry,
) game.Vec3 {
	centerHeight := (geometry.TargetMinimum.Z + geometry.TargetMaximum.Z) * 0.5
	targetHeight := max(float32(0), footprintRadius, centerHeight)
	// Navigation footprints can be taller than the projectile collision box
	// when interpreted as an aim height, as with the tutorial Quadra Killer.
	if targetHeight >= geometry.TargetMaximum.Z || targetHeight <= geometry.TargetMinimum.Z {
		targetHeight = centerHeight
	}
	targetPosition.Z += targetHeight
	return targetPosition
}

func campaignTargetProjectileGeometry(
	program *Programs, target zonenpc.Snapshot,
) (zonenpc.ProjectileGeometry, bool, error) {
	physics, isFound := program.NounPhysics[target.Plan.NounName]
	footprint := target.Plan.NPCProfile.ActorFootprint
	if footprint != nil && (!target.Plan.IsFixture || footprint.SizeClass == 0) && !zonenpc.IsGraviticStabilizer(target.Plan) {
		lower, upper, isValid := footprint.ProjectileBounds(target.Plan.InitialObjectScale())
		if isValid {
			physics.BoundMinimum, physics.BoundMaximum = sim.Position(lower), sim.Position(upper)
			isFound = true
		}
	}
	geometry, isFallback, err := campaignTargetProjectileGeometryForPhysics(program, target, physics, isFound)
	if err != nil {
		return zonenpc.ProjectileGeometry{}, false, fmt.Errorf("targetPhysics: %w", err)
	}
	return geometry, isFallback, nil
}

func campaignTargetProjectileGeometryForPhysics(program *Programs, target zonenpc.Snapshot, physics zonecontent.NounPhysics, isFound bool) (zonenpc.ProjectileGeometry, bool, error) {
	halfExtent := program.ProjectileHalfExtent
	if halfExtent.X <= 0 || halfExtent.Y <= 0 || halfExtent.Z <= 0 {
		return zonenpc.ProjectileGeometry{}, false,
			errors.New("projectile geometry unavailable")
	}
	if zonenpc.IsGraviticStabilizer(target.Plan) && hasGraviticFoundationGeometry(target.Plan.NounName) {
		return graviticProjectileGeometry(target.Plan, halfExtent), false, nil
	}
	isTargetGeometryFound := isFound &&
		physics.BoundMinimum.X < physics.BoundMaximum.X &&
		physics.BoundMinimum.Y < physics.BoundMaximum.Y &&
		physics.BoundMinimum.Z < physics.BoundMaximum.Z
	if isTargetGeometryFound {
		return zonenpc.ProjectileGeometry{
			ProjectileHalfExtent: halfExtent,
			TargetMinimum:        physics.BoundMinimum,
			TargetMaximum:        physics.BoundMaximum,
		}, false, nil
	}
	footprint := target.Plan.NPCProfile.FootprintRadius
	if footprint <= 0 || math.IsNaN(float64(footprint)) ||
		math.IsInf(float64(footprint), 0) {
		return zonenpc.ProjectileGeometry{}, false, fmt.Errorf(
			"targetGeometry: %q unavailable", target.Plan.NounName,
		)
	}
	return zonenpc.ProjectileGeometry{
		ProjectileHalfExtent: halfExtent,
		TargetMinimum: sim.Position{
			X: -footprint, Y: -footprint,
		},
		TargetMaximum: sim.Position{
			X: footprint, Y: footprint, Z: footprint * 2,
		},
	}, true, nil
}

func campaignNPCParallelProjectileSource(
	source game.Vec3, target game.Vec3, offset game.Vec3, shotIndex int,
) game.Vec3 {
	lateralOffset := offset.X
	if shotIndex%2 == 1 {
		lateralOffset = -lateralOffset
	}
	offset.X = lateralOffset
	return campaignNPCProjectileSourceOffset(source, target, offset)
}

func campaignNPCProjectileSourceOffset(
	source game.Vec3, target game.Vec3, offset game.Vec3,
) game.Vec3 {
	deltaX := target.X - source.X
	deltaY := target.Y - source.Y
	length := float32(math.Hypot(float64(deltaX), float64(deltaY)))
	if length <= 0 {
		return source
	}
	forwardX := deltaX / length
	forwardY := deltaY / length
	source.X += -forwardY*offset.X + forwardX*offset.Y
	source.Y += forwardX*offset.X + forwardY*offset.Y
	return source
}

func campaignNPCFirstAction(
	plan zonenpc.SpawnPlan, deployedObjectID uint32,
	deployedPosition game.Vec3, targetFootprintRadius float32,
) (zonenpc.FirstActionPlan, bool, error) {
	profile, isFound := campaignNPCActionProfile(
		plan, deployedPosition, targetFootprintRadius,
	)
	if !isFound {
		return zonenpc.FirstActionPlan{}, false, nil
	}
	if plan.OwnerObjectID != 0 && zonenpc.IsNashiraNoun(plan.NounName) {
		// Build 103 chunk 970 skips the entrance for duplicates.
		profile = zonenpc.NashiraCloneProfile(profile)
	}
	profile = zonenpc.IntroductionProfile(plan, profile)
	action, err := zonenpc.PlanActionWithProfile(
		campaignNPCActionCommand(
			plan,
			deployedObjectID,
			deployedPosition,
			targetFootprintRadius,
		),
		profile,
	)
	if err != nil {
		return zonenpc.FirstActionPlan{}, false,
			fmt.Errorf("npcFirstAction: %w", err)
	}
	return action, true, nil
}

func campaignNPCWithinStopDistance(
	plan zonenpc.SpawnPlan, targetPosition game.Vec3,
	targetFootprintRadius float32, profile zonenpc.ActionProfile,
) bool {
	stopDistance, err := zoneaction.NPCStopDistance(
		profile.Range, plan.ActorFootprintRadius(), targetFootprintRadius,
	)
	if err != nil {
		return false
	}
	return zonegeometry.Distance(plan.Position, targetPosition) < stopDistance
}

// Build-103 nGameObject.GetObjectDistance gives AI conditions the 3D gap
// between the caster and recipient footprints, clamped at zero.
func campaignNPCSurfaceDistance(plan zonenpc.SpawnPlan, targetPosition game.Vec3, targetFootprintRadius float32) float32 {
	return max(float32(0), zonegeometry.Distance(plan.Position, targetPosition)-plan.ActorFootprintRadius()-targetFootprintRadius)
}

func campaignNPCActionProfile(
	plan zonenpc.SpawnPlan, targetPosition game.Vec3,
	targetFootprintRadius float32,
) (zonenpc.ActionProfile, bool) {
	profile, isFound := zonenpc.ActionProfileForPlan(plan)
	if !isFound {
		return zonenpc.ActionProfile{}, false
	}
	surfaceDistance := campaignNPCSurfaceDistance(plan, targetPosition, targetFootprintRadius)
	if zonenpc.ArcturusRank(plan.NounName) != 0 {
		// CitadelBoss.Phase and its rank variants test the saw blade at 6.
		if surfaceDistance >= 6 {
			sawBladeProfile, isSawBladeFound := zonenpc.ArcturusSawBladeProfile(plan.NounName)
			return campaignAffixActionProfile(plan, sawBladeProfile, isSawBladeFound)
		}
	}
	cryosBossMeleeProfile, isCryosBossMeleeFound :=
		zonenpc.CryosBossMeleeProfile(plan.NounName)
	if isCryosBossMeleeFound && campaignNPCWithinStopDistance(plan, targetPosition, targetFootprintRadius, cryosBossMeleeProfile) {
		return campaignAffixActionProfile(plan, cryosBossMeleeProfile, true)
	}
	stealthProfile, isStealthFound := zonenpc.StealtherStealthProfile(zonenpc.ActionNounName(plan))
	if isStealthFound {
		deltaX := targetPosition.X - plan.Position.X
		deltaY := targetPosition.Y - plan.Position.Y
		centerDistance := float32(math.Hypot(float64(deltaX), float64(deltaY)))
		surfaceDistance := max(
			float32(0), centerDistance-plan.ActorFootprintRadius()-
				targetFootprintRadius,
		)
		if surfaceDistance > profile.Range {
			return campaignAffixActionProfile(plan, stealthProfile, true)
		}
	}
	hybridMeleeProfile, isHybridMeleeFound :=
		zonenpc.ZelemBasicHybridMeleeProfile(plan.NounName)
	// Build 103 ZelemBasicHybrid.Phase checks the projectile gambit first
	// at distance >= 8. Melee has its own shorter reach and pursues into it.
	if isHybridMeleeFound && surfaceDistance < cannonatorRangedDistance {
		return campaignAffixActionProfile(plan, hybridMeleeProfile, true)
	}
	specialTwoMeleeProfile, isSpecialTwoMeleeFound :=
		zonenpc.CitadelSpecialTwoMeleeProfile(plan.NounName)
	if isSpecialTwoMeleeFound && surfaceDistance < 10 {
		return campaignAffixActionProfile(plan, specialTwoMeleeProfile, true)
	}
	jumpProfile, isJumpFound := zonenpc.NomadBioSpecialTwoJumpProfile(plan.NounName)
	if isJumpFound && surfaceDistance >= 10 {
		return campaignAffixActionProfile(plan, jumpProfile, true)
	}
	return profile, true
}

func campaignNPCActionWithProfile(
	plan zonenpc.SpawnPlan, deployedObjectID uint32,
	deployedPosition game.Vec3, profile zonenpc.ActionProfile,
	targetFootprintRadius float32,
) (zonenpc.FirstActionPlan, error) {
	return zonenpc.PlanActionWithProfile(campaignNPCActionCommand(
		plan, deployedObjectID, deployedPosition, targetFootprintRadius,
	), profile)
}

func campaignNPCActionCommand(
	plan zonenpc.SpawnPlan, deployedObjectID uint32,
	deployedPosition game.Vec3, targetFootprintRadius float32,
) zonenpc.FirstActionCommand {
	return zonenpc.FirstActionCommand{
		ObjectID: plan.ObjectID, NounName: plan.NounName,
		SourcePosition:       plan.Position,
		ActorFootprintRadius: plan.ActorFootprintRadius(),
		TargetObjectID:       deployedObjectID, TargetPosition: deployedPosition,
		TargetFootprintRadius: targetFootprintRadius,
	}
}

type campaignNPCActionRuntime struct {
	allyAlertRuleSource AllyAlertRuleSource
	registry            *gameplaySessionRegistry
	projectile          campaignNPCProjectileAuthority
	pursuit             campaignNPCPursuitRuntime
	program             *Programs
	logger              *log.Logger
	stats               *playerstat.Recorder
	modifierPool        *modifierPool
	now                 func() time.Time
	gameplayJoin        *game.GameplayJoin
	death               campaignDeathRuntime
	timer               zone.Timer
	projection          gameplayProjectionRuntime
	effectPool          *attachedEffectPool
}

func (r campaignNPCActionRuntime) reserveSageCompanionRespawnLocked(
	peerSession *gameplayPeerSession, sessionKey string, generation uint64, objectID uint32,
) {
	if peerSession == nil || peerSession.generation != generation || peerSession.sagePassive == nil ||
		peerSession.zone == nil || peerSession.zone.Companion() == nil {
		return
	}
	actor, isFound := peerSession.zone.Companion().Snapshot(objectID)
	if !isFound || actor.HitPoint > 0 {
		return
	}
	requests, err := peerSession.retireSageCompanion(objectID, false)
	if err != nil {
		r.logger.Printf("RakNet Sage shared refill admission failed remote=%s object=%d requests=%d: %v", sessionKey, objectID, len(requests), err)
	}
}
func (r campaignNPCActionRuntime) releaseAction(
	sessionKey string, generation uint64, objectID uint32,
) bool {
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil
	r.registry.mutex.RUnlock()
	if !isCurrent {
		return false
	}
	return peerSession.zone.NPCs().ReleaseAction(
		objectID, zonenpc.ActionOwner{
			UserID: peerSession.binding.UserID, PeerGeneration: generation,
		},
	)
}

func (r campaignNPCActionRuntime) releaseActionGeneration(
	sessionKey string, generation uint64, objectID uint32,
	actionGeneration uint64,
) bool {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil
	if isCurrent {
		err := peerSession.retireSpacetimeBlinkLocked(objectID, actionGeneration)
		if err != nil && r.logger != nil {
			r.logger.Printf("NPC blink retirement failed object=%d: %v", objectID, err)
		}
		moveErr := peerSession.retireAdditionalKitMovesLocked(objectID, actionGeneration)
		if moveErr != nil {
			log.Printf("NPC additional movement retirement failed object=%d: %v", objectID, moveErr)
		}
		r.registry.sessions[sessionKey] = peerSession
	}
	r.registry.mutex.Unlock()
	if !isCurrent {
		return false
	}
	return peerSession.zone.NPCs().ReleaseActionGeneration(
		objectID, zonenpc.ActionOwner{
			UserID: peerSession.binding.UserID, PeerGeneration: generation,
		}, actionGeneration,
	)
}

type campaignNPCAttackKind uint8

const (
	campaignNPCAttackDronePunch campaignNPCAttackKind = iota + 1
	campaignNPCAttackSnipeMelee
	campaignNPCAttackPlunge
	campaignNPCAttackBoomerSmash
	campaignNPCAttackChargeFollowup
	campaignNPCAttackCryosRezMelee
	campaignNPCAttackCryosChargeHeadbutt
	campaignNPCAttackPickyCharging
	campaignNPCAttackPickyMelee
	campaignNPCAttackMelee
	campaignNPCAttackNomadDragMeteor
	campaignNPCAttackExploderScarab
)

type campaignNPCAttackRequest struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	objectID         uint32
	targetObjectID   uint32
	timestamp        uint64
	isPullSuppressed bool
	kind             campaignNPCAttackKind
}

func (e campaignNPCAttackRequest) produce() ([][]byte, error) {
	return e.resume(e.timestamp)
}

func (e campaignNPCAttackRequest) resume(timestamp uint64) ([][]byte, error) {
	additionalPackets, isAdditionalHandled, additionalErr := e.runtime.produceAdditionalKitAction(e.packet, e.sessionKey, e.generation, e.objectID, timestamp)
	if additionalErr != nil {
		return nil, fmt.Errorf("additionalResume: %w", additionalErr)
	}
	if isAdditionalHandled {
		return additionalPackets, nil
	}
	switch e.kind {
	case campaignNPCAttackDronePunch:
		return e.runtime.produceDronePunch(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
		)
	case campaignNPCAttackSnipeMelee:
		return e.runtime.produceSnipeSlow(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
		)
	case campaignNPCAttackPlunge:
		return e.runtime.producePlunge(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
		)
	case campaignNPCAttackBoomerSmash:
		return e.runtime.produceEnemyCharge(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
		)
	case campaignNPCAttackChargeFollowup:
		return e.runtime.produceNomadChargeAttack(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
		)
	case campaignNPCAttackCryosRezMelee:
		return e.runtime.produceZelemShot(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
		)
	case campaignNPCAttackCryosChargeHeadbutt:
		isDeferred, err := e.runtime.pursuit.deferAction(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp, e.resume,
		)
		if err != nil {
			return nil, fmt.Errorf("grendelPhaseControl: %w", err)
		}
		if isDeferred {
			return nil, nil
		}
		return e.runtime.produceEnemyCharge(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
		)
	case campaignNPCAttackPickyCharging:
		return e.runtime.produceVerdanthBasicPickyAttack(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp, true, e.targetObjectID,
		)
	case campaignNPCAttackPickyMelee:
		return e.runtime.produceVerdanthBasicPickyAttack(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp, false, e.targetObjectID,
		)
	case campaignNPCAttackMelee:
		if e.isPullSuppressed {
			return e.runtime.produceEnemyMeleeWithPull(
				e.packet, e.sessionKey, e.generation, e.objectID, timestamp, false,
			)
		}
		return e.runtime.produceEnemyMelee(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
		)
	case campaignNPCAttackNomadDragMeteor:
		return e.runtime.producePlunge(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
		)
	case campaignNPCAttackExploderScarab:
		return e.runtime.produceExploderScarab(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
		)
	default:
		return nil, errors.New("enemy attack kind unsupported")
	}
}

type campaignNPCAttackSchedule struct {
	request   campaignNPCAttackRequest
	plan      zonenpc.AttackPlan
	startedAt time.Time
	meteor    *campaignNPCMeteorRun
	blink     *campaignScaldronBlinkBurstRun
}

func (e campaignNPCAttackSchedule) fail(
	step string, err error,
) ([][]byte, error) {
	e.request.runtime.releaseActionGeneration(
		e.request.sessionKey, e.request.generation, e.request.objectID,
		e.plan.ActionGeneration,
	)
	return nil, fmt.Errorf("%s: %w", step, err)
}

func (e campaignNPCAttackSchedule) terminate() {
	e.request.runtime.releaseActionGeneration(
		e.request.sessionKey, e.request.generation, e.request.objectID,
		e.plan.ActionGeneration,
	)
}

func (e campaignNPCAttackSchedule) emerge() ([][]byte, error) {
	if e.request.kind != campaignNPCAttackPlunge &&
		e.request.kind != campaignNPCAttackNomadDragMeteor {
		return e.fail("enemyEmergeKind", errors.New("unsupported"))
	}
	if e.plan.Profile.EmergeDelay < 0 {
		return e.fail("enemyEmergeDelay", errors.New("invalid"))
	}
	runtime := e.request.runtime
	runtime.registry.mutex.RLock()
	current, isFound := runtime.registry.sessions[e.request.sessionKey]
	isCurrent := isFound && current.isCampaignNPCAttackGenerationActiveAt(
		e.request.generation, e.request.objectID,
		e.plan.TargetObjectID, e.plan.ActionGeneration, runtime.now(),
	)
	runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	position := e.plan.TargetPosition
	if e.meteor != nil {
		position = e.meteor.positionSnapshot()
	}
	packet, err := npcraknet.PositionedEffect(
		e.plan.Profile.EmergeEffectName, position,
	)
	if err != nil {
		return e.fail("enemyPlungeEmerge", err)
	}
	return [][]byte{packet}, nil
}

func (e campaignNPCAttackSchedule) hit() ([][]byte, error) {
	if e.request.kind == campaignNPCAttackNomadDragMeteor {
		return e.hitNomadDragMeteor()
	}
	if e.request.kind == campaignNPCAttackPlunge {
		return e.hitVerdanthBasicPlunge()
	}
	req := e.request
	runtime := req.runtime
	runtime.registry.mutex.Lock()
	current, isFound := runtime.registry.sessions[req.sessionKey]
	if isFound && !e.startedAt.IsZero() && current.zone != nil && current.zone.NPCs() != nil {
		// Leave the next AI decision scheduled, but discard interrupted hits before payment.
		caster, isCasterFound := current.zone.NPCs().NPC(req.objectID)
		if !isCasterFound || e.plan.IsInterrupted(caster) {
			runtime.registry.mutex.Unlock()
			return nil, nil
		}
	}
	if isFound && (e.plan.Profile.AbilityName == "NomadRuptionMeleeAttack" || e.plan.Profile.AbilityName == "CitadelSpecialTwo_Melee" ||
		e.plan.Profile.AbilityName == "ZelemBasicHybridMelee" || e.plan.Profile.AbilityName == "CryosBasicChargeHeadbutt") &&
		!e.startedAt.IsZero() &&
		current.isCampaignNPCSourceGenerationActive(req.generation, req.objectID, e.plan.ActionGeneration) &&
		current.isCampaignNPCActionActiveAt(req.generation, req.objectID, runtime.now()) {
		// The inherited melee Tick pays on contact timing before testing
		// the target. Its cooldown still counts from the cast start.
		switch e.plan.Profile.AbilityName {
		case "NomadRuptionMeleeAttack":
			current.zone.NPCs().PayRuptionMeleeCooldown(e.plan, e.startedAt)
		case "CitadelSpecialTwo_Melee":
			current.zone.NPCs().PayCitadelMeleeCooldown(e.plan, e.startedAt)
		case "ZelemBasicHybridMelee":
			current.zone.NPCs().PayCannonatorMeleeCooldown(e.plan, e.startedAt)
		case "CryosBasicChargeHeadbutt":
			current.zone.NPCs().PayGrendelHeadbuttCooldown(e.plan, e.startedAt)
		}
	}
	arcLength := e.plan.Profile.MeleeHitArcLength()
	isCurrent := isFound && current.isCampaignNPCSourceGenerationActive(
		req.generation, req.objectID, e.plan.ActionGeneration,
	) && current.isCampaignNPCActionActiveAt(req.generation, req.objectID, runtime.now())
	if !isCurrent {
		runtime.registry.mutex.Unlock()
		return nil, nil
	}
	currentNPC, isNPCFound := current.zone.NPCs().NPC(req.objectID)
	isMerakMelee := e.plan.Profile.AbilityName == "CryosBossMelee"
	isOrcusMelee := e.plan.Profile.AbilityName == "VerdanthBossMelee"
	isPickyAttack := req.kind == campaignNPCAttackPickyCharging || req.kind == campaignNPCAttackPickyMelee
	// Build 103 chunk 50 validates the original hostile target after the wait.
	isInstantCast := e.plan.Profile.AbilityName == "CitadelDischarge" ||
		e.plan.Profile.AbilityName == "NomadCyberOne_Cage" || e.plan.Profile.AbilityName == "NomadSpacetimeAgent_Cage"
	if !isNPCFound || (arcLength == 0 && !isInstantCast && !isOrcusMelee && !isPickyAttack && currentNPC.TargetObjectID != e.plan.TargetObjectID) ||
		(isPickyAttack && !currentNPC.IsGambitTargetAllowed(e.plan.TargetObjectID, runtime.now())) {
		// This windup belongs to its captured target. A changed aggro target
		// waits for the source-scoped next cycle rather than inheriting a hit.
		runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if currentNPC.IsShieldActive && e.plan.Profile.AbilityName != "NomadShielderBash" {
		runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if e.blink != nil && !e.blink.isCooldownPaid {
		e.blink.isCooldownPaid = !currentNPC.IsScenarioAIEnabled() ||
			current.zone.NPCs().PayScaldronBlinkCooldown(e.plan, e.blink.startedAt)
		if !e.blink.isCooldownPaid {
			runtime.registry.mutex.Unlock()
			return nil, nil
		}
	}
	currentTarget, isTargetFound := current.campaignNPCAttackTarget(
		req.generation, req.objectID, e.plan.TargetObjectID,
	)
	// Build 103 melee template 832 searches the arc when the original
	// target is no longer hostile or valid at the contact frame.
	if arcLength > 0 && (!isTargetFound || runtime.isNPCTargetIntangibleLocked(&current, currentTarget, runtime.now())) {
		arc, arcErr := zoneability.NewMeleeArc(currentNPC.Plan.Position, currentNPC.Facing,
			arcLength+currentNPC.Plan.ActorFootprintRadius(), 90)
		if arcErr != nil {
			runtime.registry.mutex.Unlock()
			return e.fail("meleeLostArc", arcErr)
		}
		alternate, targetErr := runtime.alternateMeleeTargetLocked(&current, req.objectID,
			e.plan.TargetObjectID, arc, runtime.now())
		if targetErr != nil {
			runtime.registry.mutex.Unlock()
			return e.fail("meleeLostTarget", targetErr)
		}
		currentTarget, isTargetFound = alternate, alternate.ObjectID != 0
	}
	if !isTargetFound || currentTarget.HitPoint <= 0 {
		if e.blink != nil {
			e.blink.isAborted = true
		}
		runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if isMerakMelee {
		at := runtime.now()
		if runtime.isNPCTargetIntangibleLocked(&current, currentTarget, at) ||
			!current.zone.NPCs().PayMerakCooldown(e.plan, e.startedAt) {
			runtime.registry.mutex.Unlock()
			return nil, nil
		}
		currentNPC.TargetObjectID = currentTarget.ObjectID
	}
	if isPickyAttack || isOrcusMelee {
		currentNPC.TargetObjectID = currentTarget.ObjectID
	}
	currentPlan := e.plan
	isTrioculistChain := e.plan.Profile.AbilityName == "ChainLightning"
	var impactPacket []byte
	var err error
	currentTarget, err = runtime.registry.sampleNPCTargetLocked(current.zone, currentTarget, runtime.now())
	if err != nil {
		runtime.registry.mutex.Unlock()
		return e.fail("enemyHitTarget", err)
	}
	if isInstantCast {
		if runtime.isNPCTargetIntangibleLocked(&current, currentTarget, runtime.now()) {
			runtime.registry.mutex.Unlock()
			return nil, nil
		}
		profile := e.plan.Profile
		if profile.AbilityName == "CitadelDischarge" {
			profile = voltroidDischargeImpactProfile(profile, currentNPC.VoltroidChargeCount(runtime.now()))
		}
		currentPlan, err = zonenpc.PlanAreaAttackWithProfile(currentNPC, currentTarget.ObjectID, currentTarget.Position, profile)
		if err == nil && profile.ImpactEffectName != "" {
			impactPacket, err = npcraknet.AttackImpact(currentPlan)
		}
	} else if req.kind == campaignNPCAttackSnipeMelee && arcLength == 0 {
		currentPlan, err = zonenpc.PlanAttackWithProfile(
			currentNPC, currentTarget.ObjectID, currentTarget.Position,
			e.plan.Profile,
			currentTarget.ActorFootprintRadius,
		)
	} else if req.kind == campaignNPCAttackBoomerSmash {
		// Smash uses the accepted cast snapshot and rechecks hostility at
		// impact without imposing a second distance gate.
		currentPlan.TargetPosition = currentTarget.Position
		impactPacket, err = npcraknet.AttackImpact(currentPlan)
	} else if arcLength > 0 || req.kind == campaignNPCAttackMelee || e.plan.Profile.AbilityName == "VerdanthBossMelee" ||
		req.kind == campaignNPCAttackChargeFollowup ||
		req.kind == campaignNPCAttackCryosRezMelee ||
		req.kind == campaignNPCAttackCryosChargeHeadbutt ||
		req.kind == campaignNPCAttackPickyCharging ||
		req.kind == campaignNPCAttackPickyMelee {
		isNashiraSwipe := e.plan.Profile.AbilityName == "ShadowBossSwipe"
		if e.plan.Profile.AbilityName == "NomadShielderBash" || e.plan.Profile.AbilityName == "VerdanthBossMelee" || isTrioculistChain || isNashiraSwipe {
			arcLength = e.plan.Profile.Radius
		}
		if arcLength > 0 {
			// Build 103 retains the admitted target for small movements,
			// otherwise its live footprint must intersect the facing arc.
			isRetained := e.blink == nil && e.plan.Profile.AbilityName != "NomadShielderBash" &&
				currentTarget.Position.Sub(e.plan.TargetPosition).Length() < 1
			if !isRetained {
				arc, arcErr := zoneability.NewMeleeArc(currentNPC.Plan.Position, currentNPC.Facing,
					arcLength+currentNPC.Plan.ActorFootprintRadius(), 90)
				if arcErr != nil {
					runtime.registry.mutex.Unlock()
					return e.fail("meleeArc", arcErr)
				}
				if !arc.Contains(currentTarget.Position, currentTarget.ActorFootprintRadius) {
					if e.plan.Profile.MeleeHitArcLength() == 0 {
						runtime.registry.mutex.Unlock()
						return nil, nil
					}
					currentTarget, err = runtime.alternateMeleeTargetLocked(&current, req.objectID,
						currentTarget.ObjectID, arc, runtime.now())
					if err != nil {
						runtime.registry.mutex.Unlock()
						return e.fail("meleeAlternate", err)
					}
					if currentTarget.ObjectID == 0 {
						if e.blink != nil {
							e.blink.isAborted = true
						}
						runtime.registry.mutex.Unlock()
						return nil, nil
					}
				}
			}
			currentPlan, err = zonenpc.PlanAreaAttackWithProfile(
				currentNPC, currentTarget.ObjectID, currentTarget.Position, e.plan.Profile,
			)
		} else if e.plan.Profile.AbilityName == "FastSwipe" {
			currentPlan, err = zonenpc.PlanFastSwipeHit(
				currentNPC, currentTarget.ObjectID, currentTarget.Position,
				e.plan.Profile, currentTarget.ActorFootprintRadius,
			)
		} else {
			currentPlan, err = zonenpc.PlanAttackWithProfile(
				currentNPC, currentTarget.ObjectID, currentTarget.Position,
				e.plan.Profile, currentTarget.ActorFootprintRadius,
			)
		}
		if err == nil && currentPlan.Profile.ImpactEffectName != "" {
			impactPacket, err = npcraknet.AttackImpact(currentPlan)
		}
	} else {
		currentPlan, err = zonenpc.PlanAttack(
			currentNPC, currentTarget.ObjectID, currentTarget.Position,
			currentTarget.ActorFootprintRadius,
		)
	}
	if err == nil && impactPacket == nil && currentPlan.Profile.ImpactEffectName != "" &&
		(req.kind == campaignNPCAttackSnipeMelee || req.kind == campaignNPCAttackDronePunch) {
		impactPacket, err = npcraknet.AttackImpact(currentPlan)
	}
	if err != nil {
		runtime.registry.mutex.Unlock()
		if errors.Is(err, zonenpc.ErrControlTargetOutOfRange) {
			return nil, nil
		}
		return e.fail("enemyAttackPlan", err)
	}
	// Recheck melee reach and victim at impact, retaining the cast's damage range.
	if !isInstantCast && e.plan.Profile.Family == zonenpc.ActionMelee &&
		currentPlan.Profile.AbilityName == e.plan.Profile.AbilityName && e.plan.Damage.Maximum > 0 {
		currentPlan.Damage = e.plan.Damage
	}
	if currentPlan.Profile.AbilityName == "CitadelDischarge" {
		beamErr := runtime.startVoltroidDischargeBeamLocked(&current, req.sessionKey, currentPlan)
		if beamErr != nil {
			runtime.logger.Printf("RakNet Voltroid discharge beam omitted object=%d: %v", req.objectID, beamErr)
		}
	}
	if current.zone.NPCRandom() == nil {
		runtime.registry.mutex.Unlock()
		return e.fail("enemyAttackRandom", errors.New("unavailable"))
	}
	result, err := zonenpc.CommitAttack(
		current.zone.NPCRandom(), currentPlan,
		currentNPC.EffectiveCriticalRating(), runtime.program.Critical,
	)
	if err != nil {
		runtime.registry.mutex.Unlock()
		return e.fail("enemyAttackCommit", err)
	}
	packets, statDelta, reflection, isApplied, err := runtime.applyEnemyAttackDamage(
		&current, req.generation, currentPlan, result, req.timestamp,
	)
	if err != nil {
		runtime.registry.mutex.Unlock()
		return e.fail("enemyAttackDamage", err)
	}
	if !isApplied {
		runtime.registry.mutex.Unlock()
		if impactPacket != nil {
			packets = append(packets, impactPacket)
		}
		// A resisted or fully blocked hit still carries combat feedback.
		// Only damage-dependent reactions below require an applied hit.
		return packets, nil
	}
	if impactPacket != nil {
		packets = append([][]byte{impactPacket}, packets...)
	}
	isForcedMovement := req.kind == campaignNPCAttackChargeFollowup ||
		currentPlan.Profile.AbilityName == "ZelemChargeupDischargeAttack" ||
		currentPlan.Profile.AbilityName == "NomadShielderBash" ||
		currentPlan.Profile.AbilityName == "ScaldronBoss_ShadowCharge" ||
		currentPlan.Profile.AbilityName == "CryosBossMelee"
	if isForcedMovement && current.deployedHitPoint() > 0 {
		forcedPackets, forcedErr := runtime.applyEnemyForcedMovement(
			&current, currentPlan, currentTarget, req.timestamp,
		)
		if forcedErr != nil {
			runtime.logger.Printf(
				"RakNet campaign NPC forced movement omitted object=%d: %v",
				req.objectID, forcedErr,
			)
		} else {
			packets = append(packets, forcedPackets...)
		}
	}
	liveTarget, isLiveTargetFound := current.campaignNPCAttackTarget(
		req.generation, currentPlan.SourceObjectID, currentPlan.TargetObjectID,
	)
	isDamageOverTimeApplied := isLiveTargetFound && liveTarget.HitPoint > 0 &&
		liveTarget.HitPoint < currentTarget.HitPoint &&
		isCampaignNPCDamageOverTimeProfile(currentPlan.Profile)
	isPhysicalVulnerabilityApplied :=
		currentPlan.Profile.ModifierName == "PhysicalVulnerabilityModifier" ||
			currentPlan.Profile.ModifierName ==
				"ScaldronBasicDog_VulnerabilityModifier"
	isTimedModifierApplied := !isDamageOverTimeApplied &&
		!isPhysicalVulnerabilityApplied &&
		currentPlan.Profile.ModifierName != "" &&
		currentPlan.Profile.ModifierDuration > 0
	if currentPlan.Profile.ModifierGUID() == fistTauntGUID {
		isTimedModifierApplied = isLiveTargetFound && liveTarget.HitPoint > 0 &&
			liveTarget.HitPoint < currentTarget.HitPoint
	}
	if isTimedModifierApplied && currentPlan.Profile.ModifierChance > 0 {
		draw := current.zone.NPCRandom().Float64() * 100
		isTimedModifierApplied = draw < float64(currentPlan.Profile.ModifierChance)
	}
	isEnergyVulnerabilityApplied := isLiveTargetFound && liveTarget.HitPoint > 0 &&
		currentPlan.Profile.ModifierName == "CryosBasicLightningDebuff"
	if currentPlan.Profile.AbilityName == "Entangle" {
		recovery := max(zonenpc.EntangleRecovery, currentPlan.Profile.ReleaseDelay)
		if !current.zone.NPCs().MarkCombatIdleWindow(req.objectID, currentNPC.ActionOwner,
			currentNPC.ActionGeneration, e.startedAt, recovery, max(recovery, currentPlan.Profile.Cooldown)) {
			runtime.logger.Printf("Mending Tanglid recovery window unavailable object=%d", req.objectID)
		}
		runtime.recordEntangleThreatLocked(current.zone, req.objectID, currentPlan.TargetObjectID)
		animation, animationErr := npcraknet.AnimationState(req.objectID, "healer_idle_combat", req.timestamp)
		if animationErr != nil {
			runtime.logger.Printf("Mending Tanglid post-root animation omitted object=%d: %v", req.objectID, animationErr)
		} else {
			packets = append(packets, animation)
		}
	}
	binding := current.binding
	runtime.registry.sessions[req.sessionKey] = current
	runtime.registry.mutex.Unlock()
	reflectionPackets, reflectionErr := runtime.publishThornBarkReflection(
		req.packet, req.sessionKey, req.generation, req.timestamp, binding,
		reflection,
	)
	if reflectionErr != nil {
		runtime.logger.Printf(
			"RakNet campaign Thorn Bark reflection omitted object=%d: %v",
			req.objectID, reflectionErr,
		)
	} else {
		packets = append(packets, reflectionPackets...)
	}
	if isTrioculistChain {
		chainPackets, chainErr := e.startNPCChainLightning(currentPlan, currentNPC, currentTarget)
		if chainErr != nil {
			runtime.logger.Printf("RakNet NPC Chain Lightning omitted source=%d: %v", req.objectID, chainErr)
		}
		packets = append(packets, chainPackets...)
	}
	err = runtime.stats.Record(context.Background(), binding, statDelta)
	if err != nil {
		runtime.logger.Printf(
			"RakNet campaign NPC attack stats omitted object=%d: %v",
			req.objectID, err,
		)
	}
	if isDamageOverTimeApplied {
		modifierPackets, modifierErr := runtime.applyCampaignNPCPoison(
			req.packet, req.sessionKey, req.generation, currentPlan, req.timestamp,
		)
		if modifierErr != nil {
			runtime.logger.Printf(
				"RakNet campaign NPC damage-over-time omitted object=%d: %v",
				req.objectID, modifierErr,
			)
		} else {
			packets = append(packets, modifierPackets...)
		}
	}
	if isTimedModifierApplied {
		modifierPackets, modifierErr := runtime.applyCampaignNPCTimedModifier(
			req.packet, req.sessionKey, req.generation, currentPlan, req.timestamp,
		)
		if modifierErr != nil {
			runtime.logger.Printf(
				"RakNet campaign NPC timed modifier omitted object=%d: %v",
				req.objectID, modifierErr,
			)
		} else {
			packets = append(packets, modifierPackets...)
		}
	}
	if isPhysicalVulnerabilityApplied {
		modifierPackets, modifierErr :=
			runtime.applyCampaignNPCPhysicalVulnerability(
				req.packet, req.sessionKey, req.generation,
				currentPlan, req.timestamp,
			)
		if modifierErr != nil {
			runtime.logger.Printf(
				"RakNet campaign NPC physical vulnerability omitted object=%d: %v",
				req.objectID, modifierErr,
			)
		} else {
			packets = append(packets, modifierPackets...)
		}
	}
	if isEnergyVulnerabilityApplied {
		modifierPackets, modifierErr :=
			runtime.stackCampaignNPCEnergyVulnerability(
				req.sessionKey, req.generation, currentPlan, req.timestamp,
			)
		if modifierErr != nil {
			runtime.logger.Printf(
				"RakNet campaign NPC energy vulnerability omitted object=%d: %v",
				req.objectID, modifierErr,
			)
		} else {
			packets = append(packets, modifierPackets...)
		}
	}
	return packets, nil
}

func (e campaignNPCAttackSchedule) next() ([][]byte, error) {
	e.request.runtime.registry.mutex.RLock()
	current, isFound := e.request.runtime.registry.sessions[e.request.sessionKey]
	isCurrent := isFound && current.isCampaignNPCSourceGenerationActive(
		e.request.generation, e.request.objectID, e.plan.ActionGeneration,
	)
	e.request.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	timeline, err := zonenpc.TimelineForAttack(e.plan)
	if err != nil {
		return e.fail("enemyAttackTimeline", err)
	}
	timestamp := e.request.timestamp + uint64(timeline.NextDelay/time.Millisecond)
	if strings.HasPrefix(e.plan.Profile.AbilityName, "ScaldronBoss_Melee") {
		step := campaignNPCFirstActionStep{
			runtime: e.request.runtime, packet: e.request.packet,
			sessionKey: e.request.sessionKey, generation: e.request.generation,
			objectID: e.request.objectID, actionGeneration: e.plan.ActionGeneration,
			timestamp: timestamp,
		}
		return step.produce()
	}
	if e.plan.Profile.AbilityName == "DrainerMelee" {
		packets, produceErr := e.request.runtime.produceManaDrain(
			e.request.packet, e.request.sessionKey, e.request.generation,
			e.request.objectID, timestamp,
		)
		if produceErr != nil {
			return e.fail("enemyAttackNextDrain", produceErr)
		}
		return packets, nil
	}
	if e.plan.Profile.AbilityName == "NomadDrag_Meteor" {
		timestamp = e.request.timestamp + uint64(e.plan.Profile.ReleaseDelay/time.Millisecond)
	}
	if e.request.runtime.finishScenarioNPCManualAction(e.request.sessionKey,
		e.request.generation, e.request.objectID, e.plan.ActionGeneration) {
		return nil, nil
	}
	packets, produceErr := e.request.resume(timestamp)
	if produceErr != nil {
		return e.fail("enemyAttackNext", produceErr)
	}
	return packets, nil
}

type campaignNPCFirstActionStep struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	actionGeneration uint64
	objectID         uint32
	timestamp        uint64
	isDelayedReveal  bool
}

type campaignNPCFirstAggroRevealStep struct {
	runtime               campaignNPCActionRuntime
	sessionKey            string
	generation            uint64
	actionGeneration      uint64
	objectID              uint32
	timestamp             uint64
	isPublicationDeferred bool
}

type campaignNPCFirstAggroEffectStep struct {
	runtime          campaignNPCActionRuntime
	sessionKey       string
	generation       uint64
	actionGeneration uint64
	objectID         uint32
}

func (e campaignNPCFirstAggroEffectStep) produce() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		!peerSession.isZoneTerminal() && peerSession.zone != nil &&
		peerSession.zone.NPCs() != nil
	if !isCurrent {
		e.runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	npc, isNPCFound := peerSession.zone.NPCs().NPC(e.objectID)
	e.runtime.registry.mutex.RUnlock()
	owner := zonenpc.ActionOwner{
		UserID: peerSession.binding.UserID, PeerGeneration: e.generation,
	}
	if !isNPCFound || npc.IsDefeated || !npc.IsActionStarted ||
		npc.ActionOwner != owner ||
		npc.ActionGeneration != e.actionGeneration {
		return nil, nil
	}
	profile, isProfileFound := zonenpc.ActionProfileForPlan(npc.Plan)
	if !isProfileFound || profile.FirstAggroEffectName == "" ||
		profile.FirstAggroEffectDelay <= 0 {
		return nil, nil
	}
	plan := zonenpc.FirstActionPlan{
		ObjectID: e.objectID, TargetObjectID: npc.TargetObjectID,
		ActionGeneration: e.actionGeneration,
		SourcePosition:   npc.RevealPosition(), Profile: profile,
	}
	packets, err := npcraknet.FirstAggroEffect(plan)
	if err != nil {
		return nil, fmt.Errorf("enemyFirstAggroEffect: %w", err)
	}
	return packets, nil
}

func (e campaignNPCFirstAggroRevealStep) produce() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		!peerSession.isZoneTerminal() && peerSession.zone != nil &&
		peerSession.zone.NPCs() != nil
	if !isCurrent {
		e.runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	npc, isNPCFound := peerSession.zone.NPCs().NPC(e.objectID)
	e.runtime.registry.mutex.RUnlock()
	owner := zonenpc.ActionOwner{
		UserID: peerSession.binding.UserID, PeerGeneration: e.generation,
	}
	if !isNPCFound || npc.IsDefeated || !npc.IsActionStarted ||
		npc.ActionOwner != owner ||
		npc.ActionGeneration != e.actionGeneration {
		return nil, nil
	}
	profile, isProfileFound := zonenpc.ActionProfileForPlan(npc.Plan)
	if !isProfileFound || profile.FirstAggroRevealDelay <= 0 {
		return nil, nil
	}
	plan := zonenpc.FirstActionPlan{
		ObjectID: e.objectID, TargetObjectID: npc.TargetObjectID,
		ActionGeneration: e.actionGeneration,
		SourcePosition:   npc.RevealPosition(), Profile: profile,
	}
	packets, err := npcraknet.FirstAggroReveal(plan, e.timestamp)
	if err != nil {
		return nil, fmt.Errorf("enemyFirstAggroReveal: %w", err)
	}
	if !e.isPublicationDeferred && !peerSession.zone.NPCs().RevealIntroduction(e.objectID, owner, e.actionGeneration) {
		return nil, nil
	}
	e.runtime.logger.Printf(
		"RakNet campaign enemy first-aggro reveal object=%d timestamp=%d",
		e.objectID, e.timestamp,
	)
	return packets, nil
}

func (e campaignNPCFirstActionStep) droneArrival(
	timestamp uint64,
) ([][]byte, error) {
	dronePackets, err := e.runtime.ensureInvincitronDrone(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyDroneSpawn: %w", err)
	}
	punchPackets, err := e.runtime.produceDronePunch(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyDronePunch: %w", err)
	}
	return append(dronePackets, punchPackets...), nil
}

func (e campaignNPCFirstActionStep) snipeArrival(
	timestamp uint64,
) ([][]byte, error) {
	return e.runtime.produceSnipeSlow(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignNPCFirstActionStep) rangedArrival(
	timestamp uint64,
) ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	current, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || current.zone == nil || current.zone.NPCs() == nil {
		e.runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	npc, isNPCFound := current.zone.NPCs().NPC(e.objectID)
	e.runtime.registry.mutex.RUnlock()
	if !isNPCFound {
		return nil, nil
	}
	profile, isProfileFound := zonenpc.ActionProfileForPlan(npc.Plan)
	if !isProfileFound {
		return nil, nil
	}
	if profile.TeleportNormalDistance <= 0 {
		return e.runtime.produceZelemShot(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
		)
	}
	return e.runtime.produceZelemBlink(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignNPCFirstActionStep) projectileArrival(
	timestamp uint64,
) ([][]byte, error) {
	return e.runtime.produceZelemShot(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignNPCFirstActionStep) plungeArrival(
	timestamp uint64,
) ([][]byte, error) {
	return e.runtime.producePlunge(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignNPCFirstActionStep) pushPullArrival(
	timestamp uint64,
) ([][]byte, error) {
	return e.runtime.producePushPull(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignNPCFirstActionStep) channelDrainArrival(
	timestamp uint64,
) ([][]byte, error) {
	return e.runtime.produceChannelDrain(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignNPCFirstActionStep) resurrectArrival(
	timestamp uint64,
) ([][]byte, error) {
	return e.runtime.produceResurrection(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignNPCFirstActionStep) chargeArrival(
	timestamp uint64,
) ([][]byte, error) {
	return e.runtime.produceEnemyCharge(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignNPCFirstActionStep) coneArrival(
	timestamp uint64,
) ([][]byte, error) {
	return e.runtime.produceEnemyCone(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignNPCFirstActionStep) leapArrival(
	timestamp uint64,
) ([][]byte, error) {
	return e.runtime.produceEnemyLeap(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignNPCFirstActionStep) meleeArrival(
	timestamp uint64,
) ([][]byte, error) {
	return e.runtime.produceEnemyMelee(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignNPCFirstActionStep) detonateArrival(
	timestamp uint64,
) ([][]byte, error) {
	return e.runtime.produceExploderScarab(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignNPCFirstActionStep) produceArrival(
	family zonenpc.ActionFamily, timestamp uint64,
) ([][]byte, error) {
	// This producer already owns the admitted entrance/pursuit wait. Its
	// introduction completion may commit after this same-deadline producer.
	additionalPackets, isAdditionalHandled, additionalErr := e.runtime.produceAdditionalKitAction(e.packet, e.sessionKey, e.generation, e.objectID, timestamp)
	if additionalErr != nil {
		return nil, fmt.Errorf("additionalArrival: %w", additionalErr)
	}
	if isAdditionalHandled {
		return additionalPackets, nil
	}
	switch family {
	case zonenpc.ActionNomadDrone:
		return e.droneArrival(timestamp)
	case zonenpc.ActionNomadSnipe:
		return e.snipeArrival(timestamp)
	case zonenpc.ActionZelemHaster:
		return e.runtime.produceHasterBuff(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
		)
	case zonenpc.ActionZelemRanged:
		return e.rangedArrival(timestamp)
	case zonenpc.ActionProjectile:
		return e.projectileArrival(timestamp)
	case zonenpc.ActionRetainedArea:
		return e.plungeArrival(timestamp)
	case zonenpc.ActionPushPull:
		return e.pushPullArrival(timestamp)
	case zonenpc.ActionChannelDrain:
		return e.channelDrainArrival(timestamp)
	case zonenpc.ActionResurrect:
		return e.resurrectArrival(timestamp)
	case zonenpc.ActionCharge:
		return e.chargeArrival(timestamp)
	case zonenpc.ActionCone:
		return e.coneArrival(timestamp)
	case zonenpc.ActionLeap:
		return e.leapArrival(timestamp)
	case zonenpc.ActionMelee:
		return e.meleeArrival(timestamp)
	case zonenpc.ActionDetonate:
		return e.detonateArrival(timestamp)
	default:
		return nil, nil
	}
}

func (e campaignNPCFirstActionStep) produce() ([][]byte, error) {
	recovery := npcActionRecovery{
		runtime: e.runtime, sessionKey: e.sessionKey, generation: e.generation,
		objectID: e.objectID, actionGeneration: e.actionGeneration,
	}
	e.packet.ScheduleFailure = recovery.release
	e.runtime.registry.mutex.RLock()
	latest, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && latest.generation == e.generation &&
		!latest.isZoneTerminal() && latest.zone != nil && latest.zone.NPCs() != nil &&
		(latest.zone.Boss() == nil || !latest.zone.Boss().IsBeamOutCommitted())
	if !isCurrent {
		e.runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	npc, isNPCFound := latest.zone.NPCs().NPC(e.objectID)
	isNomadDrone := isNPCFound && isAutonomousNomadDrone(npc)
	if isNPCFound && npc.Plan.IsSubsequentAggroPending {
		npc, isNPCFound = latest.zone.NPCs().CompleteSubsequentAggro(e.objectID, e.actionGeneration)
	}
	target, isTargetFound := latest.campaignNPCAttackTarget(
		e.generation, e.objectID, npc.TargetObjectID,
	)
	if isTargetFound && !isNomadDrone {
		// Recovery can reserve a new first action while a hero's retained
		// command is still advancing. Do not repeatedly admit the old start
		// pose as in range before the current melee producer rejects it.
		sampledTarget, sampleErr := e.runtime.registry.sampleNPCTargetLocked(latest.zone, target, e.runtime.now())
		if sampleErr != nil {
			e.runtime.registry.mutex.RUnlock()
			e.releaseAction(latest)
			return nil, fmt.Errorf("firstTargetSample: %w", sampleErr)
		}
		target = sampledTarget
	}
	slowMovementScale := e.runtime.registry.movementScaleLocked(latest, npc, e.runtime.now())
	e.runtime.registry.mutex.RUnlock()
	owner := zonenpc.ActionOwner{
		UserID: latest.binding.UserID, PeerGeneration: e.generation,
	}
	if !isNPCFound || npc.IsDefeated || !npc.IsActionStarted || npc.ActionOwner != owner ||
		npc.ActionGeneration != e.actionGeneration {
		return nil, nil
	}
	if isNomadDrone {
		return e.projectileArrival(e.timestamp)
	}
	if !isTargetFound {
		e.releaseAction(latest)
		return nil, nil
	}
	if zonenpc.IsCorruptorNoun(npc.Plan.NounName) {
		randomRoll := 0.5
		if latest.zone.NPCRandom() != nil {
			randomRoll = latest.zone.NPCRandom().Float64()
		}
		npc, isNPCFound = latest.zone.NPCs().SelectCorruptorAction(zonenpc.CorruptorActionRequest{
			ObjectID: e.objectID, ActionGeneration: e.actionGeneration,
			Timestamp: e.timestamp, TargetPosition: target.Position,
			RandomRoll: randomRoll,
		})
		if !isNPCFound {
			e.releaseAction(latest)
			return nil, nil
		}
	}
	repairPackets, isRepairHandled, repairErr := e.runtime.produceZelemBasicRepair(
		e.packet, e.sessionKey, e.generation, e.objectID, e.timestamp,
	)
	if repairErr != nil {
		e.releaseAction(latest)
		return nil, fmt.Errorf("enemyFirstRepair: %w", repairErr)
	}
	if isRepairHandled {
		return repairPackets, nil
	}
	action, isActionFound, err := campaignNPCFirstAction(
		npc.Plan, target.ObjectID, target.Position, target.ActorFootprintRadius,
	)
	if err != nil {
		e.releaseAction(latest)
		return nil, fmt.Errorf("enemyPursuitAction: %w", err)
	}
	if !isActionFound {
		e.releaseAction(latest)
		return nil, nil
	}
	action.ActionGeneration = e.actionGeneration
	action.Profile.MovementSpeed *= slowMovementScale
	actionTimestamp := e.timestamp
	activationPackets := make([][]byte, 0)
	if e.isDelayedReveal {
		activationPackets, err = npcraknet.FirstAggroActivate(action)
		if err != nil {
			e.releaseAction(latest)
			return nil, fmt.Errorf("enemyFirstActivate: %w", err)
		}
		e.runtime.logger.Printf(
			"RakNet campaign enemy first-aggro activation object=%d timestamp=%d position=(%.3f,%.3f,%.3f) target=%d",
			e.objectID, actionTimestamp,
			action.SourcePosition.X, action.SourcePosition.Y,
			action.SourcePosition.Z, action.TargetObjectID,
		)
	}
	if !npc.IsIntroductionPending() && latest.isCampaignNPCActionActiveAt(e.generation, e.objectID, e.runtime.now()) {
		additionalPackets, isAdditionalHandled, additionalErr := e.runtime.produceAdditionalKitAction(e.packet, e.sessionKey, e.generation, e.objectID, actionTimestamp)
		if additionalErr != nil {
			e.releaseAction(latest)
			return nil, fmt.Errorf("additionalFirst: %w", additionalErr)
		}
		if isAdditionalHandled {
			return append(activationPackets, additionalPackets...), nil
		}
		priorityPackets, isPriorityHandled, priorityErr := e.runtime.producePriorityNPCAbility(
			e.packet, e.sessionKey, e.generation, npc, actionTimestamp,
		)
		if priorityErr != nil {
			e.releaseAction(latest)
			return nil, fmt.Errorf("enemyPriority: %w", priorityErr)
		}
		if isPriorityHandled {
			return append(activationPackets, priorityPackets...), nil
		}
	}
	if action.IsPursuitNeeded && action.Profile.MovementSpeed <= 0 {
		e.releaseAction(latest)
		released, isReleased := latest.zone.NPCs().ReleaseHerbipodTarget(action)
		if isReleased {
			updates, err := npcraknet.TargetUpdates([]zonenpc.Snapshot{released})
			if err != nil {
				return nil, fmt.Errorf("herbipodRelease: %w", err)
			}
			latest.zone.PublishNPCTargets([]zonenpc.Snapshot{released}, latest.binding.UserID, e.generation)
			return append(activationPackets, updates...), nil
		}
		return nil, nil
	}
	if action.IsPursuitNeeded && action.Profile.AbilityName == "NocturnaSpecialHauntLockdown" {
		packets, phaseErr := e.meleeArrival(actionTimestamp)
		if phaseErr != nil {
			e.releaseAction(latest)
			return nil, fmt.Errorf("hauntPhase: %w", phaseErr)
		}
		return append(activationPackets, packets...), nil
	}
	if action.IsPursuitNeeded && action.Profile.Family == zonenpc.ActionZelemHaster {
		packets, phaseErr := e.produceArrival(action.Profile.Family, actionTimestamp)
		if phaseErr != nil {
			e.releaseAction(latest)
			return nil, fmt.Errorf("enemyHasterPhase: %w", phaseErr)
		}
		return append(activationPackets, packets...), nil
	}
	if action.IsPursuitNeeded && action.Profile.AbilityName == "ZelemSpecialThree" {
		packets, phaseErr := e.projectileArrival(actionTimestamp)
		if phaseErr != nil {
			e.releaseAction(latest)
			return nil, fmt.Errorf("enemyRayKillerPhase: %w", phaseErr)
		}
		return append(activationPackets, packets...), nil
	}
	if action.IsPursuitNeeded && action.Profile.AbilityName == "CryosBasicCharge" &&
		latest.isCampaignNPCActionActiveAt(e.generation, e.objectID, e.runtime.now()) {
		packets, phaseErr := e.chargeArrival(actionTimestamp)
		if phaseErr != nil {
			e.releaseAction(latest)
			return nil, fmt.Errorf("enemyGrendelPhase: %w", phaseErr)
		}
		return append(activationPackets, packets...), nil
	}
	if action.IsPursuitNeeded && action.Profile.Family == zonenpc.ActionNomadSnipe && action.Profile.AbilityName == "NomadSnipe_Slow" {
		packets, phaseErr := e.snipeArrival(actionTimestamp)
		if phaseErr != nil {
			e.releaseAction(latest)
			return nil, fmt.Errorf("enemySnipePhase: %w", phaseErr)
		}
		return append(activationPackets, packets...), nil
	}
	if !action.IsPursuitNeeded {
		e.runtime.logger.Printf(
			"RakNet campaign enemy remains in attack range object=%d noun=%q source=(%.3f,%.3f,%.3f) target=%d position=(%.3f,%.3f,%.3f) range=%.3f",
			e.objectID, npc.Plan.NounName,
			action.SourcePosition.X, action.SourcePosition.Y, action.SourcePosition.Z,
			action.TargetObjectID,
			action.TargetPosition.X, action.TargetPosition.Y, action.TargetPosition.Z,
			action.Profile.Range,
		)
		packets, arrivalErr := e.produceArrival(
			action.Profile.Family, actionTimestamp,
		)
		if arrivalErr != nil {
			e.releaseAction(latest)
			return nil, fmt.Errorf("enemyFirstArrival: %w", arrivalErr)
		}
		stopPackets, stopErr := npcraknet.ActionMovementStop(
			e.objectID, action.SourcePosition, action.Profile,
		)
		if stopErr != nil {
			e.releaseAction(latest)
			return nil, fmt.Errorf("enemyFirstStop: %w", stopErr)
		}
		packets = append(stopPackets, packets...)
		packets = append(activationPackets, packets...)
		// The committed producer forwards the actual cast presentation to peers.
		return packets, nil
	}
	var arrival func(uint64) ([][]byte, error)
	switch action.Profile.Family {
	case zonenpc.ActionNomadDrone:
		arrival = e.droneArrival
	case zonenpc.ActionNomadSnipe:
		arrival = e.snipeArrival
	case zonenpc.ActionZelemRanged:
		arrival = e.rangedArrival
	case zonenpc.ActionProjectile:
		arrival = e.projectileArrival
	case zonenpc.ActionRetainedArea:
		arrival = e.plungeArrival
	case zonenpc.ActionPushPull:
		arrival = e.pushPullArrival
	case zonenpc.ActionChannelDrain:
		arrival = e.channelDrainArrival
	case zonenpc.ActionResurrect:
		arrival = e.resurrectArrival
	case zonenpc.ActionCharge:
		arrival = e.chargeArrival
	case zonenpc.ActionCone:
		arrival = e.coneArrival
	case zonenpc.ActionLeap:
		arrival = e.leapArrival
	case zonenpc.ActionMelee:
		arrival = e.meleeArrival
	case zonenpc.ActionDetonate:
		arrival = e.detonateArrival
	}
	if arrival == nil {
		e.releaseAction(latest)
		return nil, fmt.Errorf(
			"enemyPursuitFamily[%d]: arrival unavailable",
			action.Profile.Family,
		)
	}
	isFollowing, followErr := e.runtime.pursuit.startTargetTooFar(e.packet, e.sessionKey, e.generation,
		e.objectID, 0, actionTimestamp, action.Profile, arrival)
	if followErr != nil {
		e.releaseAction(latest)
		return nil, fmt.Errorf("firstFollow: %w", followErr)
	}
	if isFollowing {
		return activationPackets, nil
	}
	pursuitGoalFlags := uint8(0x41)
	if action.Profile.Family == zonenpc.ActionProjectile {
		pursuitGoalFlags = 0x01
	}
	e.runtime.logger.Printf(
		"RakNet campaign enemy pursuit starting object=%d noun=%q source=(%.3f,%.3f,%.3f) target=%d position=(%.3f,%.3f,%.3f) range=%.3f speed=%.3f flags=0x%02x",
		e.objectID, npc.Plan.NounName,
		action.SourcePosition.X, action.SourcePosition.Y, action.SourcePosition.Z,
		action.TargetObjectID,
		action.TargetPosition.X, action.TargetPosition.Y, action.TargetPosition.Z,
		action.Profile.Range, action.Profile.MovementSpeed, pursuitGoalFlags,
	)
	// The first authoritative path step publishes movement after it succeeds.
	// Publishing a target-follow command here lets the client chase even when
	// the next server step rejects that same route.
	// Zero selects the live player target; nonzero IDs select NPC targets.
	err = e.runtime.pursuit.scheduleActionCorrection(
		e.packet, e.sessionKey, e.generation, e.actionGeneration, e.objectID,
		0, actionTimestamp, action.TargetPosition, actionTimestamp,
		action.Profile, arrival, e.runtime.now(), true, false, nil,
	)
	if err != nil {
		e.releaseAction(latest)
		e.runtime.logger.Printf(
			"RakNet campaign first pursuit not scheduled object=%d: %v",
			e.objectID, err,
		)
		return nil, nil
	}
	return activationPackets, nil
}

func (e campaignNPCFirstActionStep) releaseAction(
	peerSession gameplayPeerSession,
) {
	if peerSession.zone == nil || peerSession.zone.NPCs() == nil {
		return
	}
	peerSession.zone.NPCs().ReleaseActionGeneration(
		e.objectID, zonenpc.ActionOwner{
			UserID: peerSession.binding.UserID, PeerGeneration: e.generation,
		}, e.actionGeneration,
	)
}

func (r campaignNPCActionRuntime) produceDronePunch(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	additionalPackets, isAdditionalHandled, additionalErr := r.produceAdditionalKitAction(packet, sessionKey, generation, objectID, timestamp)
	if additionalErr != nil {
		return nil, fmt.Errorf("additionalPunch: %w", additionalErr)
	}
	if isAdditionalHandled {
		return additionalPackets, nil
	}
	orcusPackets, isOrcusHandled, orcusErr := r.produceOrcusConsume(
		packet, sessionKey, generation, objectID, timestamp,
	)
	if orcusErr != nil {
		return nil, fmt.Errorf("enemyPunchOrcus: %w", orcusErr)
	}
	if isOrcusHandled {
		return orcusPackets, nil
	}
	orcusPackets, isOrcusHandled, orcusErr = r.produceOrcusSpawn(
		packet, sessionKey, generation, objectID, timestamp,
	)
	if orcusErr != nil {
		return nil, fmt.Errorf("enemyPunchOrcusConsume: %w", orcusErr)
	}
	if isOrcusHandled {
		return orcusPackets, nil
	}
	orcusPackets, isOrcusHandled, orcusErr = r.produceOrcusAbility(
		packet, sessionKey, generation, objectID, timestamp,
	)
	if orcusErr != nil {
		return nil, fmt.Errorf("enemyPunchOrcusAbility: %w", orcusErr)
	}
	if isOrcusHandled {
		return orcusPackets, nil
	}
	repairPackets, isRepairHandled, repairErr := r.produceZelemBasicRepair(
		packet, sessionKey, generation, objectID, timestamp,
	)
	if repairErr != nil {
		return nil, fmt.Errorf("enemyPunchRepair: %w", repairErr)
	}
	if isRepairHandled {
		return repairPackets, nil
	}
	request := campaignNPCAttackRequest{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		kind: campaignNPCAttackDronePunch,
	}
	isDeferred, err := r.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp,
		request.resume,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyPunchStun: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound &&
		peerSession.isCampaignNPCSourceActive(generation, objectID) &&
		peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	target, isTargetFound := peerSession.campaignNPCAttackTarget(
		generation, objectID, enemy.TargetObjectID,
	)
	orcusMeleeProfile, isOrcus := zonenpc.OrcusFallbackProfile(enemy.Plan.NounName)
	if isOrcus {
		target, err = r.closestOrcusTargetLocked(peerSession.zone, enemy, 30)
		if err != nil {
			r.registry.mutex.RUnlock()
			return nil, fmt.Errorf("orcusMeleeTarget: %w", err)
		}
		isTargetFound = target.ObjectID != 0
		enemy.TargetObjectID = target.ObjectID
	}
	r.registry.mutex.RUnlock()
	if !isEnemyFound || enemy.IsDefeated || !isTargetFound {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	if enemy.IsShieldActive {
		const shieldPollDelay = 250 * time.Millisecond
		request.timestamp = timestamp + uint64(shieldPollDelay/time.Millisecond)
		producers := []raknet.ScheduledPacketProducer{{
			Delay: shieldPollDelay, Produce: request.produce,
		}}
		producers = r.registry.producerGuard.scheduledProducers(sessionKey, producers)
		cancel, scheduleErr := packet.ScheduleProducers(producers)
		if scheduleErr == nil && cancel == nil {
			scheduleErr = errors.New("nil cancellation")
		}
		if scheduleErr != nil {
			r.releaseAction(sessionKey, generation, objectID)
			return nil, fmt.Errorf("enemyPunchShieldSchedule: %w", scheduleErr)
		}
		return nil, nil
	}
	if isOrcus {
		enemy.Plan.ActionProfile = orcusMeleeProfile
		enemy.Plan.IsActionKnown = true
	}
	attackPlan, err := zonenpc.PlanAttack(
		enemy, target.ObjectID, target.Position, target.ActorFootprintRadius,
	)
	if err != nil {
		action, isActionFound, actionErr := campaignNPCFirstAction(
			enemy.Plan, target.ObjectID, target.Position, target.ActorFootprintRadius,
		)
		if actionErr != nil {
			return nil, fmt.Errorf("enemyPunchPursuitAction: %w", actionErr)
		}
		if !isActionFound || !action.IsPursuitNeeded {
			return nil, nil
		}
		pursuitPackets, marshalErr := npcraknet.Pursuit(action)
		if marshalErr != nil {
			return nil, fmt.Errorf("enemyPunchPursuitMarshal: %w", marshalErr)
		}
		scheduleErr := r.pursuit.schedule(
			packet, sessionKey, generation, objectID, timestamp,
			action.TargetPosition, action.Profile, request.resume,
		)
		if scheduleErr != nil {
			r.releaseAction(sessionKey, generation, objectID)
			r.logger.Printf("RakNet campaign enemy pursuit not scheduled object=%d: %v", objectID, scheduleErr)
		}
		return pursuitPackets, nil
	}
	revealPackets := make([][]byte, 0)
	if enemy.IsSpawnStealthActive && attackPlan.Profile.RevealEffectName != "" {
		r.registry.mutex.Lock()
		currentSession, isCurrentFound := r.registry.sessions[sessionKey]
		isCurrent = isCurrentFound &&
			currentSession.isCampaignNPCSourceActive(generation, objectID) &&
			currentSession.zone.NPCs() != nil
		isRevealed := false
		if isCurrent {
			isRevealed, err = currentSession.zone.NPCs().RevealSpawnStealth(objectID)
			if err == nil && isRevealed {
				r.registry.sessions[sessionKey] = currentSession
			}
		}
		r.registry.mutex.Unlock()
		if err != nil {
			return nil, fmt.Errorf("enemyPunchStealth: %w", err)
		}
		if !isCurrent {
			return nil, nil
		}
		if isRevealed {
			revealPackets, err = npcraknet.StealthReveal(
				objectID, enemy.Plan.Position, attackPlan.Profile.RevealEffectName,
			)
			if err != nil {
				return nil, fmt.Errorf("enemyPunchReveal: %w", err)
			}
		}
	}
	startPackets, err := r.startNPCAttack(sessionKey, generation, attackPlan, timestamp)
	if err != nil {
		return nil, fmt.Errorf("enemyPunchStart: %w", err)
	}
	timeline, err := zonenpc.TimelineForAttack(attackPlan)
	if err != nil {
		return nil, fmt.Errorf("enemyPunchTimeline: %w", err)
	}
	schedule := campaignNPCAttackSchedule{request: request, plan: attackPlan}
	hitProducer := raknet.ScheduledPacketProducer{
		Delay: timeline.HitDelay, Produce: schedule.hit,
	}
	nextProducer := raknet.ScheduledPacketProducer{
		Delay: timeline.NextDelay, Produce: schedule.next,
	}
	producers := []raknet.ScheduledPacketProducer{hitProducer, nextProducer}
	producers = r.registry.producerGuard.scheduledProducers(sessionKey, producers)
	cancel, scheduleErr := packet.ScheduleProducers(producers)
	if scheduleErr == nil && cancel == nil {
		scheduleErr = errors.New("nil cancellation")
	}
	if scheduleErr != nil {
		r.releaseAction(sessionKey, generation, objectID)
		r.logger.Printf("RakNet campaign enemy punch continuation not scheduled object=%d: %v", objectID, scheduleErr)
	}
	packets := append(revealPackets, startPackets...)
	return packets, nil
}

func (r campaignNPCActionRuntime) producePlunge(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	request := campaignNPCAttackRequest{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		kind: campaignNPCAttackPlunge,
	}
	isDeferred, err := r.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp,
		request.resume,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyPlungeStun: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	posePackets, isPoseHandled, poseErr := r.produceCorruptorPose(
		packet, sessionKey, generation, objectID, timestamp,
	)
	if poseErr != nil {
		return nil, fmt.Errorf("corruptorPose: %w", poseErr)
	}
	if isPoseHandled {
		return posePackets, nil
	}
	gravityPackets, isGravityHandled, gravityErr := r.produceCorruptorGravityOrb(
		packet, sessionKey, generation, objectID, timestamp,
	)
	if gravityErr != nil {
		return nil, fmt.Errorf("enemyPlungeCorruptorGravityOrb: %w", gravityErr)
	}
	if isGravityHandled {
		return gravityPackets, nil
	}
	panicPackets, isPanicHandled, panicErr := r.produceNashiraPanic(
		packet, sessionKey, generation, objectID, timestamp,
	)
	if panicErr != nil {
		return nil, fmt.Errorf("enemyPlungeShadowPanic: %w", panicErr)
	}
	if isPanicHandled {
		return panicPackets, nil
	}
	cursePackets, isCurseHandled, curseErr := r.produceNashiraCurse(
		packet, sessionKey, generation, objectID, timestamp,
	)
	if curseErr != nil {
		return nil, fmt.Errorf("enemyCurse: %w", curseErr)
	}
	if isCurseHandled {
		return cursePackets, nil
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound &&
		peerSession.isCampaignNPCSourceActive(generation, objectID) &&
		peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	target, isTargetFound := peerSession.campaignNPCAttackTarget(
		generation, objectID, enemy.TargetObjectID,
	)
	r.registry.mutex.RUnlock()
	if !isEnemyFound || enemy.IsDefeated || !isTargetFound {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	dragPackets, isDragHandled, dragErr := r.produceNomadDragPhase(
		packet, sessionKey, generation, enemy, target, timestamp,
	)
	if dragErr != nil {
		return nil, fmt.Errorf("enemyPlungeDrag: %w", dragErr)
	}
	if isDragHandled {
		return dragPackets, nil
	}
	profile, isProfileFound := zonenpc.ActionProfileForPlan(enemy.Plan)
	if !isProfileFound || profile.Family != zonenpc.ActionRetainedArea {
		return nil, nil
	}
	if profile.AbilityName == "NomadDrag_Meteor" {
		request.kind = campaignNPCAttackNomadDragMeteor
	}
	attackPlan, err := zonenpc.PlanAttackWithProfile(
		enemy, target.ObjectID, target.Position, profile,
		target.ActorFootprintRadius,
	)
	if err != nil {
		action, actionErr := campaignNPCActionWithProfile(
			enemy.Plan, target.ObjectID, target.Position,
			profile, target.ActorFootprintRadius,
		)
		if actionErr != nil {
			return nil, fmt.Errorf("enemyPlungePursuitAction: %w", actionErr)
		}
		if !action.IsPursuitNeeded {
			return nil, nil
		}
		pursuitPackets, marshalErr := npcraknet.Pursuit(action)
		if marshalErr != nil {
			return nil, fmt.Errorf("enemyPlungePursuitMarshal: %w", marshalErr)
		}
		scheduleErr := r.pursuit.schedule(
			packet, sessionKey, generation, objectID, timestamp,
			action.TargetPosition, action.Profile, request.resume,
		)
		if scheduleErr != nil {
			r.releaseAction(sessionKey, generation, objectID)
			r.logger.Printf(
				"RakNet campaign enemy plunge pursuit not scheduled object=%d: %v",
				objectID, scheduleErr,
			)
		}
		return pursuitPackets, nil
	}
	startPackets, err := r.startNPCAttack(sessionKey, generation, attackPlan, timestamp)
	if err != nil {
		return nil, fmt.Errorf("enemyPlungeStart: %w", err)
	}
	timeline, err := zonenpc.TimelineForAttack(attackPlan)
	if err != nil {
		return nil, fmt.Errorf("enemyPlungeTimeline: %w", err)
	}
	schedule := campaignNPCAttackSchedule{request: request, plan: attackPlan}
	if request.kind == campaignNPCAttackNomadDragMeteor {
		schedule.meteor = &campaignNPCMeteorRun{position: attackPlan.TargetPosition}
	}
	emergeProducer := raknet.ScheduledPacketProducer{
		Delay: attackPlan.Profile.EmergeDelay, Produce: schedule.emerge,
	}
	hitProducer := raknet.ScheduledPacketProducer{
		Delay: timeline.HitDelay, Produce: schedule.hit,
	}
	nextProducer := raknet.ScheduledPacketProducer{
		Delay: timeline.NextDelay, Produce: schedule.next,
	}
	producers := []raknet.ScheduledPacketProducer{
		emergeProducer, hitProducer, nextProducer,
	}
	if schedule.meteor != nil {
		// Meteor's cooldown runs independently of action release.
		producers[2].Delay = attackPlan.Profile.ReleaseDelay
		producers = append([]raknet.ScheduledPacketProducer{{
			Delay: nomadDragMeteorTargetDelay, Produce: schedule.sampleNomadDragMeteor,
		}}, producers...)
	}
	_, scheduleErr := scheduleNPCProducers(r.registry, packet, producers)
	if scheduleErr != nil {
		r.releaseAction(sessionKey, generation, objectID)
		r.logger.Printf(
			"RakNet campaign enemy plunge continuation not scheduled object=%d: %v",
			objectID, scheduleErr,
		)
	} else if schedule.meteor != nil && len(startPackets) != 0 {
		peerSession.zone.NPCs().PayNomadDragCooldown(objectID, attackPlan.ActionGeneration,
			attackPlan.Profile.AbilityName, r.now().Add(attackPlan.Profile.Cooldown))
	}
	return startPackets, nil
}

func (r campaignNPCActionRuntime) scheduleFirstActions(
	packet raknet.Packet, sessionKey string, generation uint64,
	plans []zonenpc.SpawnPlan, timestamp uint64,
) ([][]byte, error) {
	return r.scheduleFirstActionsWithIntroductions(
		packet, sessionKey, generation, plans, timestamp, nil,
	)
}

// reportSkippedNPC logs an enemy that could not start. The other enemies of the
// same batch must still act; aborting here froze all of them on every poll.
func (r campaignNPCActionRuntime) reportSkippedNPC(step string, plan zonenpc.SpawnPlan, err error) {
	if r.logger != nil {
		r.logger.Printf("NPC %s skipped object=%d noun=%s: %v", step, plan.ObjectID, plan.NounName, err)
	}
}

func (r campaignNPCActionRuntime) scheduleFirstActionsWithIntroductions(
	packet raknet.Packet, sessionKey string, generation uint64,
	plans []zonenpc.SpawnPlan, timestamp uint64,
	introductionObjectIDs map[uint32]struct{},
	initialPublications ...npcInitialPublication,
) ([][]byte, error) {
	if len(plans) == 0 {
		return nil, nil
	}
	// NPC actions belong to the zone, not to the player command which happened
	// to discover or aggro them. A later movement admission may cancel the
	// player's prior command, but must not cancel autonomous NPC combat.
	packet = packet.Autonomous()
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.transportGeneration == packet.TransportGeneration && peerSession.zone != nil &&
		!peerSession.isZoneTerminal() &&
		peerSession.zone.NPCs() != nil &&
		(peerSession.zone.Boss() == nil ||
			!peerSession.zone.Boss().IsBeamOutCommitted())
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	userID := peerSession.binding.UserID
	npcSession := peerSession.zone.NPCs()
	zone := peerSession.zone
	identity := gameplayProducerIdentityFromSession(sessionKey, peerSession, isCurrent)
	r.registry.mutex.RUnlock()
	plans = scenarioAutonomousNPCPlans(npcSession, plans)
	if len(plans) == 0 {
		return nil, nil
	}
	plans, err := r.alertAllies(zone, plans, timestamp)
	if err != nil {
		return nil, fmt.Errorf("firstActionAllies: %w", err)
	}
	err = r.startCorruptorControllers(
		packet, sessionKey, generation, plans, timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("firstActionCorruptor: %w", err)
	}
	err = r.startArcturusControllers(packet, sessionKey, generation, plans, timestamp)
	if err != nil {
		return nil, fmt.Errorf("firstActionArcturus: %w", err)
	}
	err = r.startMerakControllers(packet, sessionKey, generation, plans, timestamp)
	if err != nil {
		return nil, fmt.Errorf("firstActionMerak: %w", err)
	}
	err = r.startInvincitronDroneFollows(packet, sessionKey, generation, plans)
	if err != nil {
		return nil, fmt.Errorf("firstActionDroneFollow: %w", err)
	}
	copterPackets, copterErr := r.startCopterControllers(packet, sessionKey, generation, plans, timestamp)
	if copterErr != nil {
		return nil, fmt.Errorf("firstActionCopter: %w", copterErr)
	}
	immediatePackets := append(make([][]byte, 0, len(plans)*4), copterPackets...)
	supportPackets, supportErr := r.startAgentSupport(packet, sessionKey, generation, plans, timestamp)
	if supportErr != nil {
		return nil, fmt.Errorf("firstActionAgent: %w", supportErr)
	}
	immediatePackets = append(immediatePackets, supportPackets...)
	producers := make([]raknet.ScheduledPacketProducer, 0, len(plans)*2)
	aggroEvents := make([]zonenpc.ActionEvent, 0, len(plans))
	isInitialPresentationOwned := len(initialPublications) != 0
	initialIntroductions := make([]*campaignNPCInitialIntroduction, 0, len(plans))
	owner := zonenpc.ActionOwner{UserID: userID, PeerGeneration: generation}
	startedActions := make(map[uint32]uint64, len(plans))
	spawnPresentationObjectIDs := make(map[uint32]struct{}, len(plans))
	spawnPresentationRuns := make(map[uint32]*spawnraknet.Run, len(plans))
	spawnPresentationGuard := campaignNPCSpawnPresentationGuard{
		registry: r.registry, sessionKey: sessionKey, generation: generation,
		runs: spawnPresentationRuns, npc: npcSession,
	}
	defer spawnPresentationGuard.releaseUnlessCommitted()
	for index, plan := range plans {
		if zonenpc.IsCorruptorNoun(plan.NounName) {
			npc, isNPCFound := npcSession.NPC(plan.ObjectID)
			if isNPCFound && npc.IsFirstActionStarted {
				continue
			}
		}
		if plan.IsFixture || plan.Introduction != zonenpc.SpawnIntroductionFloorWarp {
			continue
		}
		npc, isNPCFound := npcSession.NPC(plan.ObjectID)
		if !isNPCFound || npc.IsDefeated || npc.IsFirstActionStarted {
			continue
		}
		if npc.IsMutationAgent() {
			if !npcSession.ReserveMutationEntrance(plan.ObjectID, npc.Mutation.Generation) {
				continue
			}
			if spawnPresentationGuard.mutationGenerations == nil {
				spawnPresentationGuard.mutationGenerations = make(map[uint32]uint64)
			}
			spawnPresentationGuard.mutationGenerations[plan.ObjectID] = npc.Mutation.Generation
		}
		spawnRun, spawnPackets, spawnErr := spawnraknet.New(
			r.program.SpawnModifier,
			spawnraknet.Definition{
				ObjectID: plan.ObjectID,
				Position: sim.Position{
					X: plan.Position.X, Y: plan.Position.Y, Z: plan.Position.Z,
				},
			},
			timestamp,
		)
		if spawnErr != nil {
			return nil, fmt.Errorf("enemySpawnPresentation[%d]: %w", index, spawnErr)
		}
		immediatePackets = append(immediatePackets, spawnPackets...)
		spawnPresentationObjectIDs[plan.ObjectID] = struct{}{}
		spawnPresentationRuns[plan.ObjectID] = spawnRun
		step := campaignNPCSpawnPresentationStep{
			registry: r.registry, sessionKey: sessionKey, generation: generation,
			objectID: plan.ObjectID, run: spawnRun,
		}
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: zonespawn.Duration, Produce: step.produce,
		})
	}
	if len(spawnPresentationRuns) != 0 {
		r.registry.mutex.Lock()
		current, isCurrentFound := r.registry.sessions[sessionKey]
		isCurrentSession := isCurrentFound && current.generation == generation &&
			!current.isZoneTerminal()
		if isCurrentSession {
			if current.spawnModifiers == nil {
				current.spawnModifiers = make(map[uint32]*spawnraknet.Run)
			}
			for objectID, spawnRun := range spawnPresentationRuns {
				if previous := current.spawnModifiers[objectID]; previous != nil {
					previous.Stop()
				}
				current.spawnModifiers[objectID] = spawnRun
			}
			r.registry.sessions[sessionKey] = current
		}
		r.registry.mutex.Unlock()
		if !isCurrentSession {
			return nil, nil
		}
	}
	for index, plan := range plans {
		if zonenpc.IsAgentHealingChild(plan) || zonenpc.IsArcturusTurret(plan) {
			continue
		}
		npc, isNPCFound := npcSession.NPC(plan.ObjectID)
		if !isNPCFound || npc.IsDefeated || npc.IsBirthPending || npc.IsSecondAggroPending() {
			continue
		}
		target, isTargetFound := peerSession.campaignNPCAttackTarget(
			generation, npc.Plan.ObjectID, npc.TargetObjectID,
		)
		if !isTargetFound {
			continue
		}
		action, isActionFound, err := campaignNPCFirstAction(
			plan, target.ObjectID, target.Position, target.ActorFootprintRadius,
		)
		if err != nil {
			r.reportSkippedNPC("first action", plan, err)
			continue
		}
		if !isActionFound {
			continue
		}
		if action.IsPursuitNeeded && action.Profile.MovementSpeed <= 0 {
			released, isReleased := npcSession.ReleaseHerbipodTarget(action)
			if isReleased {
				updates, err := npcraknet.TargetUpdates([]zonenpc.Snapshot{released})
				if err != nil {
					releaseCampaignNPCFirstActions(npcSession, owner, startedActions)
					return nil, fmt.Errorf("herbipodTarget[%d]: %w", index, err)
				}
				zone.PublishNPCTargets([]zonenpc.Snapshot{released}, userID, generation)
				immediatePackets = append(immediatePackets, updates...)
			}
			continue
		}
		if !isCampaignNPCFirstActionSupported(action.Profile.Family) {
			continue
		}
		npc, isStarted, isFirstAction, startErr := npcSession.StartAction(
			plan.ObjectID, owner, target.ObjectID,
		)
		if startErr != nil {
			r.reportSkippedNPC("first action start", plan, startErr)
			continue
		}
		if !isStarted {
			continue
		}
		startedActions[plan.ObjectID] = npc.ActionGeneration
		action, isActionFound, err = campaignNPCFirstAction(
			npc.Plan, target.ObjectID, target.Position, target.ActorFootprintRadius,
		)
		if err != nil {
			npcSession.ReleaseAction(plan.ObjectID, owner)
			delete(startedActions, plan.ObjectID)
			r.reportSkippedNPC("first action refresh", plan, err)
			continue
		}
		if !isActionFound {
			npcSession.ReleaseAction(plan.ObjectID, owner)
			continue
		}
		action.ActionGeneration = npc.ActionGeneration
		if action.Profile.AbilityName == "NomadWithDronePunch" {
			// The passive creates the drone before pursuit. TargetedSpawn needs a combat owner.
			dronePackets, droneErr := r.ensureInvincitronDrone(
				packet, sessionKey, generation, plan.ObjectID, timestamp,
			)
			if droneErr != nil {
				releaseCampaignNPCFirstActions(npcSession, owner, startedActions)
				return nil, fmt.Errorf("firstActionDrone[%d]: %w", index, droneErr)
			}
			immediatePackets = append(immediatePackets, dronePackets...)
		}
		if isFirstAction && action.Profile.FirstAggroAbilityName == "FirstAggro_Lowblow" {
			// The interrupted Wander deactivation stops its current goal.
			// Lowblow waits for that stop before playing the entrance.
			r.registry.mutex.RLock()
			npcSession.RetireCombatIdle(plan.ObjectID, owner, npc.ActionGeneration)
			stopped, isStillLive := npcSession.LiveNPC(plan.ObjectID)
			r.registry.mutex.RUnlock()
			if !isStillLive || stopped.ActionOwner != owner || stopped.ActionGeneration != npc.ActionGeneration {
				continue
			}
			action.SourcePosition = stopped.Plan.Position
			action.SourceFacing = stopped.Facing
		}
		isFloorWarpIntroduction :=
			npc.Plan.Introduction == zonenpc.SpawnIntroductionFloorWarp && !npc.Plan.IsSubsequentAggroPending
		firstAggroDelay := time.Duration(0)
		introTiming := zonenpc.IntroductionTiming{}
		isRetainedIntroduction := false
		if isFirstAction && !isFloorWarpIntroduction &&
			(npc.IsIntroductionPending() || zonenpc.CanRetainIntroduction(npc.Plan, action.Profile)) {
			introTiming, isRetainedIntroduction = npcSession.StartIntroduction(
				plan.ObjectID, owner, npc.ActionGeneration, action.Profile, r.now(), timestamp,
			)
		}
		if isFirstAction && !isFloorWarpIntroduction &&
			action.Profile.IsFirstAggroDurationKnown {
			firstAggroDelay = action.Profile.FirstAggroDelay
		}
		if isRetainedIntroduction {
			action.Profile = zonenpc.WithRetainedIntroduction(action.Profile, introTiming)
			firstAggroDelay = introTiming.Delay
		}
		if _, isSpawnPresentation := spawnPresentationObjectIDs[plan.ObjectID]; isSpawnPresentation {
			firstAggroDelay += zonespawn.Duration
		}
		if isFirstAction && !isFloorWarpIntroduction &&
			action.Profile.IsFirstAggroDurationKnown && (!isRetainedIntroduction || introTiming.IsNew) {
			if action.Profile.AbilityName == "BurstShot" && npcSession.RootRemaining(plan.ObjectID, r.now()) > 0 {
				action.Profile.IsFirstAggroFacingSuppressed = true
			}
			aggroPackets, err := npcraknet.FirstAggro(action, timestamp)
			if err != nil {
				// Undo the stored entrance as well, or it would never be shown.
				npcSession.RejectIntroduction(plan.ObjectID, npc.ActionGeneration)
				npcSession.ReleaseAction(plan.ObjectID, owner)
				delete(startedActions, plan.ObjectID)
				r.reportSkippedNPC("first aggro", plan, err)
				continue
			}
			if !npcSession.CommitFacing(action.FirstAggroFacingPlan()) {
				continue
			}
			if action.Profile.FirstAggroRevealDelay <= 0 &&
				!npcSession.RevealIntroduction(plan.ObjectID, owner, npc.ActionGeneration) {
				continue
			}
			if isRetainedIntroduction {
				initialIntroductions = append(initialIntroductions, &campaignNPCInitialIntroduction{
					runtime: r, zone: zone, identity: identity, plan: action, timestamp: timestamp,
				})
			} else {
				immediatePackets = append(immediatePackets, aggroPackets...)
				if !isInitialPresentationOwned {
					aggroEvents = append(aggroEvents, zonenpc.ActionEvent{
						Kind: zonenpc.ActionEventAggro, Plan: action,
						Timestamp: timestamp,
					})
				}
			}
		}
		if isFirstAction && !isFloorWarpIntroduction &&
			action.Profile.FirstAggroRevealDelay > 0 && (!isRetainedIntroduction || introTiming.IsRevealPending) {
			revealDelay := action.Profile.FirstAggroRevealDelay
			revealTimestamp := timestamp + uint64(revealDelay/time.Millisecond)
			if isRetainedIntroduction {
				revealDelay = introTiming.RevealDelay
				revealTimestamp = timestamp + uint64(revealDelay/time.Millisecond)
			}
			revealStep := campaignNPCFirstAggroRevealStep{
				runtime: r, sessionKey: sessionKey, generation: generation,
				actionGeneration:      npc.ActionGeneration,
				objectID:              plan.ObjectID,
				timestamp:             revealTimestamp,
				isPublicationDeferred: isRetainedIntroduction,
			}
			revealProducer := raknet.ScheduledPacketProducer{
				Delay:   revealDelay,
				Produce: revealStep.produce,
			}
			if isRetainedIntroduction {
				publication := &campaignBossIntroPublication{runtime: r, zone: zone, owner: owner, plan: action,
					timelineGeneration: introTiming.Generation, stage: zonenpc.IntroductionReveal, producePacket: revealStep.produce}
				revealProducer.Produce = publication.produce
				revealProducer.AfterCommit = publication.commit
			}
			producers = append(producers, revealProducer)
		}
		if isRetainedIntroduction && introTiming.IsAnimationPending {
			animationStep := campaignNPCIntroductionAnimationStep{
				runtime: r, zone: zone, sessionKey: sessionKey, generation: generation,
				plan: action, readyAt: r.now().Add(introTiming.AnimationDelay),
				timestamp: timestamp + uint64(introTiming.AnimationDelay/time.Millisecond),
			}
			publication := &campaignBossIntroPublication{
				runtime: r, zone: zone, owner: owner, plan: action,
				timelineGeneration: introTiming.Generation, stage: zonenpc.IntroductionAnimationStart,
				producePacket: animationStep.produce,
			}
			producers = append(producers, raknet.ScheduledPacketProducer{
				Delay: introTiming.AnimationDelay, Produce: publication.produce, AfterCommit: publication.commit,
			})
		}
		if isFirstAction && !isFloorWarpIntroduction &&
			action.Profile.FirstAggroEffectName != "" &&
			action.Profile.FirstAggroEffectDelay > 0 && (!isRetainedIntroduction || introTiming.IsEffectPending) {
			effectDelay := action.Profile.FirstAggroEffectDelay
			if isRetainedIntroduction {
				effectDelay = introTiming.EffectDelay
			}
			effectStep := campaignNPCFirstAggroEffectStep{
				runtime: r, sessionKey: sessionKey, generation: generation,
				actionGeneration: npc.ActionGeneration, objectID: plan.ObjectID,
			}
			effectProducer := raknet.ScheduledPacketProducer{
				Delay: effectDelay, Produce: effectStep.produce,
			}
			if isRetainedIntroduction {
				publication := &campaignBossIntroPublication{runtime: r, zone: zone, owner: owner, plan: action,
					timelineGeneration: introTiming.Generation, stage: zonenpc.IntroductionEffect, producePacket: effectStep.produce}
				effectProducer.Produce = publication.produce
				effectProducer.AfterCommit = publication.commit
			}
			producers = append(producers, effectProducer)
		}
		objectID := plan.ObjectID
		actionTimestamp := timestamp + uint64(firstAggroDelay/time.Millisecond)
		step := campaignNPCFirstActionStep{
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, actionGeneration: npc.ActionGeneration,
			objectID: objectID, timestamp: actionTimestamp,
			isDelayedReveal: isFirstAction && !isFloorWarpIntroduction &&
				(action.Profile.FirstAggroRevealDelay > 0 || action.Profile.FirstAggroCinematicDuration > 0),
		}
		producer := raknet.ScheduledPacketProducer{
			Delay: firstAggroDelay, Produce: step.produce,
		}
		if isRetainedIntroduction {
			completionStep := campaignNPCIntroductionCompleteStep{
				runtime: r, zone: zone, sessionKey: sessionKey, generation: generation,
				plan: action, readyAt: r.now().Add(firstAggroDelay),
			}
			publication := &campaignBossIntroPublication{runtime: r, zone: zone, owner: owner, plan: action,
				timelineGeneration: introTiming.Generation, stage: zonenpc.IntroductionComplete, producePacket: completionStep.produce}
			producers = append(producers, raknet.ScheduledPacketProducer{
				Delay: firstAggroDelay, Produce: publication.produce, AfterCommit: publication.commit,
			})
		}
		if isFirstAction && isCampaignBossIntroDelayed(plan) && (!isRetainedIntroduction || introTiming.IsActivePending) {
			bossIntroDelay := action.Profile.BossActiveDelay(firstAggroDelay)
			if isRetainedIntroduction {
				bossIntroDelay = introTiming.ActiveDelay
			}
			bossStep := campaignBossIntroStep{runtime: r, zone: zone, sessionKey: sessionKey,
				generation: generation, plan: action, readyAt: r.now().Add(bossIntroDelay), isPublicationDeferred: isRetainedIntroduction}
			bossProducer := raknet.ScheduledPacketProducer{
				Delay: bossIntroDelay, Produce: bossStep.produce,
			}
			if isRetainedIntroduction {
				publication := &campaignBossIntroPublication{runtime: r, zone: zone, owner: owner, plan: action,
					timelineGeneration: introTiming.Generation, stage: zonenpc.IntroductionBossActive, producePacket: bossStep.produce}
				bossProducer.Produce = publication.produce
				bossProducer.AfterCommit = publication.commit
			}
			producers = append(producers, bossProducer)
		}
		producers = append(producers, producer)
		if isFirstAction && plan.OwnerObjectID == 0 && zoneboss.IsFinalBossNoun(plan.NounName) {
			delay := max(firstAggroDelay, bossEngagementInterval)
			bossCombat := campaignBossCombatStep{
				runtime: r, packet: packet, zone: zone, sessionKey: sessionKey,
				generation: generation, objectID: objectID,
				timestamp: timestamp + uint64(delay/time.Millisecond),
			}
			producers = append(producers, raknet.ScheduledPacketProducer{Delay: delay, Produce: bossCombat.produce})
		}
		startedActions[objectID] = npc.ActionGeneration
	}
	if isInitialPresentationOwned {
		// Keep the authored deadline origin, even if the birth write consumed
		// time. Initial bytes precede any overdue/zero-delay action in the same
		// ordered producer group instead of being queued behind that action.
		startedAt := initialPublications[0].startedAt
		if !startedAt.IsZero() {
			for index := range producers {
				producers[index].Delay = max(time.Duration(0), startedAt.Add(producers[index].Delay).Sub(r.now()))
			}
		}
		if len(immediatePackets) != 0 {
			initial := npcInitialPacketStep{packets: immediatePackets}
			producers = append([]raknet.ScheduledPacketProducer{{Produce: initial.produce}}, producers...)
			immediatePackets = nil
		}
	}
	if len(producers) == 0 {
		err = r.publishInitialIntroductions(initialIntroductions)
		if err != nil {
			releaseCampaignNPCFirstActions(npcSession, owner, startedActions)
			return nil, fmt.Errorf("firstActionInitial: %w", err)
		}
		r.publishFirstAggro(zone, userID, generation, aggroEvents)
		spawnPresentationGuard.isCommitted = true
		return immediatePackets, nil
	}
	sortScheduledPacketProducersByDelay(producers)
	producers = r.registry.producerGuard.scheduledProducersForIdentity(identity, producers)
	// Production schedulers run producers asynchronously. Hold zero-delay work
	// until admission succeeds and observers have received the entrance.
	admission := &campaignNPCFirstActionAdmission{ready: make(chan struct{})}
	defer close(admission.ready)
	for index, producer := range producers {
		step := campaignNPCAdmittedProducer{admission: admission, producePacket: producer.Produce}
		producers[index].Produce = step.produce
	}
	var cancel raknet.CancelSchedule
	var scheduleErr error
	if packet.ScheduleGroupResult != nil {
		failure := campaignNPCFirstActionFailure{
			npc: npcSession, owner: owner, actions: startedActions,
			spawnRegistry: r.registry, spawnSessionKey: sessionKey,
			spawnGeneration: generation, spawnRuns: spawnPresentationRuns,
			logger: r.logger,
		}
		cancel, scheduleErr = packet.ScheduleGroupResult(producers, failure.handle)
	} else if packet.ScheduleGroup != nil {
		cancel, scheduleErr = packet.ScheduleGroup(producers)
	} else {
		scheduleErr = errors.New("scheduler unavailable")
	}
	if scheduleErr == nil && cancel == nil {
		scheduleErr = errors.New("first action cancellation unavailable")
	}
	if scheduleErr == nil {
		scheduleErr = r.publishInitialIntroductions(initialIntroductions)
	}
	if scheduleErr == nil {
		for objectID, actionGeneration := range startedActions {
			npcSession.CommitIntroduction(objectID, actionGeneration)
		}
		r.publishFirstAggro(zone, userID, generation, aggroEvents)
		admission.isAdmitted = true
		spawnPresentationGuard.isCommitted = true
		return immediatePackets, nil
	}
	if cancel != nil {
		cancel()
	}
	// Delayed reveals, cinematic completion and attacks cannot be executed
	// immediately without violating their authored order and deadlines.
	releaseCampaignNPCFirstActions(npcSession, owner, startedActions)
	return nil, fmt.Errorf("firstActionSchedule: %w", scheduleErr)
}

func isCampaignNPCFirstActionSupported(family zonenpc.ActionFamily) bool {
	switch family {
	case zonenpc.ActionNomadDrone,
		zonenpc.ActionNomadSnipe,
		zonenpc.ActionZelemHaster,
		zonenpc.ActionZelemRanged,
		zonenpc.ActionProjectile,
		zonenpc.ActionRetainedArea,
		zonenpc.ActionPushPull,
		zonenpc.ActionChannelDrain,
		zonenpc.ActionResurrect,
		zonenpc.ActionCharge,
		zonenpc.ActionCone,
		zonenpc.ActionLeap,
		zonenpc.ActionMelee,
		zonenpc.ActionDetonate:
		return true
	default:
		return false
	}
}

func releaseCampaignNPCFirstActions(
	npc *zonenpc.Session,
	owner zonenpc.ActionOwner,
	actions map[uint32]uint64,
) {
	for objectID, actionGeneration := range actions {
		npc.RejectIntroduction(objectID, actionGeneration)
		isReleased := npc.ReleaseActionGeneration(objectID, owner, actionGeneration)
		if !isReleased {
			// A completed or superseding action no longer belongs to this group.
			continue
		}
	}
}

type campaignNPCFirstActionFailure struct {
	npc             *zonenpc.Session
	owner           zonenpc.ActionOwner
	actions         map[uint32]uint64
	spawnRegistry   *gameplaySessionRegistry
	spawnSessionKey string
	spawnGeneration uint64
	spawnRuns       map[uint32]*spawnraknet.Run
	logger          *log.Logger
}

type campaignNPCSpawnPresentationStep struct {
	registry   *gameplaySessionRegistry
	sessionKey string
	generation uint64
	objectID   uint32
	run        *spawnraknet.Run
}

func (e campaignNPCSpawnPresentationStep) produce() ([][]byte, error) {
	if e.registry == nil || e.run == nil {
		return nil, errors.New("spawn presentation unavailable")
	}
	e.registry.mutex.Lock()
	peerSession, isFound := e.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.spawnModifiers[e.objectID] == e.run
	if isCurrent {
		delete(peerSession.spawnModifiers, e.objectID)
		e.registry.sessions[e.sessionKey] = peerSession
	}
	e.registry.mutex.Unlock()
	if !isCurrent {
		e.run.Stop()
		return nil, nil
	}
	packets, err := e.run.Advance(context.Background(), zonespawn.Duration)
	if err != nil {
		e.run.Stop()
		return nil, fmt.Errorf("spawnPresentationAdvance: %w", err)
	}
	return packets, nil
}

func (e campaignNPCFirstActionFailure) handle(scheduleErr error) {
	releaseCampaignNPCFirstActions(e.npc, e.owner, e.actions)
	releaseCampaignNPCSpawnPresentations(
		e.spawnRegistry, e.spawnSessionKey, e.spawnGeneration, e.spawnRuns,
	)
	if e.logger != nil {
		e.logger.Printf("RakNet campaign first action schedule failed: %v", scheduleErr)
	}
}

type campaignNPCSpawnPresentationGuard struct {
	npc                 *zonenpc.Session
	mutationGenerations map[uint32]uint64
	registry            *gameplaySessionRegistry
	sessionKey          string
	generation          uint64
	runs                map[uint32]*spawnraknet.Run
	isCommitted         bool
}

func (e *campaignNPCSpawnPresentationGuard) releaseUnlessCommitted() {
	if e == nil || e.isCommitted {
		return
	}
	releaseCampaignNPCSpawnPresentations(
		e.registry, e.sessionKey, e.generation, e.runs,
	)
	for objectID, generation := range e.mutationGenerations {
		e.npc.ReleaseMutationEntrance(objectID, generation)
	}
}

func releaseCampaignNPCSpawnPresentations(
	registry *gameplaySessionRegistry, sessionKey string, generation uint64,
	runs map[uint32]*spawnraknet.Run,
) {
	if registry != nil {
		registry.mutex.Lock()
		peerSession, isFound := registry.sessions[sessionKey]
		if isFound && peerSession.generation == generation {
			for objectID, run := range runs {
				if peerSession.spawnModifiers[objectID] == run {
					delete(peerSession.spawnModifiers, objectID)
				}
			}
			registry.sessions[sessionKey] = peerSession
		}
		registry.mutex.Unlock()
	}
	for _, run := range runs {
		run.Stop()
	}
}

func (campaignNPCActionRuntime) publishFirstAggro(
	zone *zone.Zone, userID uint64, generation uint64,
	events []zonenpc.ActionEvent,
) {
	if zone == nil {
		return
	}
	for _, current := range events {
		zone.PublishNPCAction(current, userID, generation)
	}
}

type campaignNPCModifierRun struct {
	turtle             *campaignNomadSpecialThreeTurtleRun
	stealther          *campaignStealtherSchedule
	binaryDisplacement *binaryBossDisplacement
	teleportControl    *teleportControlState
	transferredControl *transferredControl
	companionSilence   *companionSilenceControl
	fixtureBurn        *campaignFixtureBurnState
	operativeCage      *operativeCageState
	frogCage           *nomadFrogCage
	cageStartedAt      time.Time
	cageStartTimestamp uint64
	attachedEffects    *channelEffects
	drifterAura        *drifterAuraMembership
	exhaustionNPC      *zonenpc.Session
	mu                 sync.Mutex
	instanceID         uint32
	record             zoneeffect.Modifier
	cancel             raknet.CancelSchedule
	fearTargetObjectID uint32
	fearExpiresAt      time.Time
	hasteExpiresAt     time.Time
	isCreated          bool
	isReleased         bool
}

func newCampaignNPCModifierRun(pool *modifierPool) (*campaignNPCModifierRun, error) {
	instanceID, err := pool.Allocate()
	if err != nil {
		return nil, fmt.Errorf("enemyModifierAllocate: %w", err)
	}
	return &campaignNPCModifierRun{instanceID: instanceID}, nil
}

func (r *campaignNPCModifierRun) create() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.isCreated || r.isReleased {
		return false
	}
	r.isCreated = true
	return true
}

func (r *campaignNPCModifierRun) isActive() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.isCreated && !r.isReleased
}

// isOwned includes a pending allocation registered before packet publication.
func (e *campaignNPCModifierRun) isOwned() bool {
	if e == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.isReleased
}

func (r *campaignNPCModifierRun) release(pool *modifierPool) (bool, error) {
	if r == nil {
		return false, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.isReleased {
		return false, nil
	}
	r.teleportControl.clear()
	r.binaryDisplacement.clear()
	r.transferredControl.clear()
	r.companionSilence.clear()
	if r.exhaustionNPC != nil {
		r.exhaustionNPC.ClearExhaustionModifier(r.record.TargetObjectID, r.instanceID)
	}
	err := pool.Release(r.instanceID)
	if err != nil {
		return false, fmt.Errorf("enemyModifierRelease: %w", err)
	}
	r.retireFixtureInfection()
	if r.frogCage != nil {
		r.frogCage.effects.Retire()
	}
	r.attachedEffects.Retire()
	if r.drifterAura != nil && r.drifterAura.effects != nil {
		r.drifterAura.effects.Retire()
	}
	r.isReleased = true
	return r.isCreated, nil
}

func (s *gameplayPeerSession) trackCampaignNPCModifier(
	run *campaignNPCModifierRun,
) error {
	if s == nil || run == nil || run.instanceID == 0 {
		return errors.New("enemy modifier track invalid")
	}
	if s.campaignNPCModifiers == nil {
		s.campaignNPCModifiers = make(map[uint32]*campaignNPCModifierRun)
	}
	if _, isFound := s.campaignNPCModifiers[run.instanceID]; isFound {
		return errors.New("enemy modifier already tracked")
	}
	s.campaignNPCModifiers[run.instanceID] = run
	return nil
}

func (s *gameplayPeerSession) untrackCampaignNPCModifier(
	run *campaignNPCModifierRun,
) {
	if s == nil || run == nil || s.campaignNPCModifiers[run.instanceID] != run {
		return
	}
	s.clearHeroControl(run.instanceID, run.record.TargetObjectID)
	s.forgetHeroHealingReduction(run)
	s.forgetHeroTimeRavagerSlow(run)
	delete(s.campaignNPCModifiers, run.instanceID)
}

func (s *gameplayPeerSession) enemyMovementSpeedBuff() float32 {
	if s == nil || s.deployedObjectID == 0 {
		return 0
	}
	movementSpeedBuff := s.deployedGraviticSlow().movement + s.arenaSphereMovementBuff()
	if s.binding.Mode == game.ModeArena {
		movementSpeedBuff += arenaGraspedMovementBuff(s.passiveAuraRecipients[passiveAuraRecipient{
			objectID: s.deployedObjectID, aura: graspingDeadRecipient,
		}])
	}
	statusMovement, statusAttack := s.arenaHitSlowBuffs(time.Now())
	_ = statusAttack // Movement and attack share one status projection.
	movementSpeedBuff += statusMovement
	for _, run := range s.campaignNPCModifiers {
		if run == nil || run.record.TargetObjectID != s.deployedObjectID ||
			!run.isActive() {
			continue
		}
		movementSpeedBuff += run.record.MovementSpeedBuff
	}
	if s.deployedObjectID == s.enemyFearTargetObjectID && time.Now().Before(s.enemyFearSpeedExpiresAt) {
		movementSpeedBuff += authoredFearSpeedBonus
		return max(float32(-0.9), movementSpeedBuff) + s.arenaBasicHasteIncrease(time.Now())
	}
	return max(float32(-0.9), min(float32(0), movementSpeedBuff)) + s.arenaBasicHasteIncrease(time.Now())
}

func (s *gameplayPeerSession) enemyAttackSpeed() float32 {
	if s == nil || s.deployedObjectID == 0 {
		return 0
	}
	attackSpeed := s.deployedGraviticSlow().attack + s.arenaSphereAttackSpeed()
	statusMovement, statusAttack := s.arenaHitSlowBuffs(time.Now())
	_ = statusMovement // Movement is applied by enemyMovementSpeedBuff.
	attackSpeed += statusAttack
	for _, run := range s.campaignNPCModifiers {
		if run == nil || run.record.TargetObjectID != s.deployedObjectID ||
			!run.isActive() {
			continue
		}
		attackSpeed += run.record.AttackSpeed
	}
	return max(float32(-0.9), min(float32(0), attackSpeed)) + s.arenaBasicHasteIncrease(time.Now())
}

func marshalCampaignNPCSlowAttributes(
	objectID uint32, attackSpeed float32, movementSpeedBuff float32,
) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: objectID,
		Value: map[uint8]float32{
			23: attackSpeed,
			48: movementSpeedBuff,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("enemySlowAttributes: %w", err)
	}
	return packet, nil
}

func (s *gameplayPeerSession) stopCampaignNPCModifiers(pool *modifierPool) {
	s.stopOrcusConsumeRuns()
	s.stopMerakControllers()
	if s == nil {
		return
	}
	s.stopCampaignMerakStorms(0)
	passiveErr := s.retireAgentPassiveEffectsLocked(0)
	if passiveErr != nil {
		log.Printf("NPC passive teardown failed: %v", passiveErr)
	}
	clear(s.agentSupports)
	clear(s.droneFollows)
	s.clearNPCSupportIdles(0)
	blinkErr := s.retireSpacetimeBlinkLocked(0, 0)
	if blinkErr != nil {
		log.Printf("NPC blink teardown failed: %v", blinkErr)
	}
	moveErr := s.retireAdditionalKitMovesLocked(0, 0)
	if moveErr != nil {
		log.Printf("NPC additional movement teardown failed: %v", moveErr)
	}
	for key, run := range s.campaignNPCPoisons {
		if run.cancel != nil {
			run.cancel()
		}
		delete(s.campaignNPCPoisons, key)
	}
	for targetObjectID, run := range s.heroPassivePoisons {
		if run.cancel != nil {
			run.cancel()
		}
		delete(s.heroPassivePoisons, targetObjectID)
	}
	for key, run := range s.heroHitPoisons {
		if run.cancel != nil {
			run.cancel()
		}
		s.untrackCampaignNPCModifier(run.modifier)
		_, _ = run.modifier.release(pool)
		delete(s.heroHitPoisons, key)
	}
	for targetObjectID, run := range s.heroTimeRavagerSlows {
		if run.cancel != nil {
			run.cancel()
		}
		if s.zone != nil && s.zone.NPCs() != nil {
			s.zone.NPCs().ClearSlowModifier(targetObjectID, run.modifier.instanceID)
		}
		if s.zone != nil && s.zone.Effect() != nil {
			s.zone.Effect().Remove(run.modifier.instanceID)
		}
		s.untrackCampaignNPCModifier(run.modifier)
		_, _ = run.modifier.release(pool)
		delete(s.heroTimeRavagerSlows, targetObjectID)
	}
	for targetObjectID, run := range s.heroEnergyVulnerabilities {
		if run.cancel != nil {
			run.cancel()
		}
		if s.zone != nil && s.zone.NPCs() != nil {
			s.zone.NPCs().ClearEnergyDamageVulnerability(
				targetObjectID, run.sourceObjectID, run.expiresAt,
			)
		}
		if s.zone != nil && s.zone.Effect() != nil {
			s.zone.Effect().Remove(run.modifier.instanceID)
		}
		s.untrackCampaignNPCModifier(run.modifier)
		_, _ = run.modifier.release(pool)
		delete(s.heroEnergyVulnerabilities, targetObjectID)
	}
	for key, run := range s.heroHealingReductions {
		if run.cancel != nil {
			run.cancel()
		}
		if s.zone != nil && s.zone.NPCs() != nil {
			s.zone.NPCs().ClearHealingReduction(key.targetObjectID, run.expiresAt)
		}
		if s.zone != nil && s.zone.Effect() != nil {
			s.zone.Effect().Remove(run.modifier.instanceID)
		}
		s.untrackCampaignNPCModifier(run.modifier)
		_, _ = run.modifier.release(pool)
		delete(s.heroHealingReductions, key)
	}
	for targetObjectID, run := range s.heroTaunts {
		if run.cancel != nil {
			run.cancel()
		}
		run.retireThreat(s, 0)
		if s.zone != nil && s.zone.NPCs() != nil {
			s.zone.NPCs().ClearTaunt(
				targetObjectID, run.sourceObjectID, run.expiresAt,
			)
		}
		if s.zone != nil && s.zone.Effect() != nil {
			s.zone.Effect().Remove(run.modifier.instanceID)
		}
		s.untrackCampaignNPCModifier(run.modifier)
		_, _ = run.modifier.release(pool)
		delete(s.heroTaunts, targetObjectID)
	}
	for targetObjectID, run := range s.campaignNPCSilences {
		if run.cancel != nil {
			run.cancel()
		}
		delete(s.campaignNPCSilences, targetObjectID)
	}
	for targetObjectID, run := range s.campaignNPCEnergyBuffs {
		if run.cancel != nil {
			run.cancel()
		}
		if s.zone != nil && s.zone.NPCs() != nil {
			s.zone.NPCs().ClearEnergyBuff(targetObjectID, run.expiresAt)
		}
		delete(s.campaignNPCEnergyBuffs, targetObjectID)
	}
	for objectID, run := range s.campaignNPCIntangibles {
		if run.cancel != nil {
			run.cancel()
		}
		stopPacket := run.releaseEffect()
		if stopPacket != nil {
			s.queuePackets([][]byte{stopPacket})
		}
		if len(run.revealPacket) > 0 {
			s.queuePackets([][]byte{run.revealPacket})
		}
		if s.zone != nil && s.zone.NPCs() != nil {
			s.zone.NPCs().ClearIntangible(objectID, run.expiresAt)
		}
		delete(s.campaignNPCIntangibles, objectID)
	}
	for objectID, run := range s.campaignNPCMunches {
		if s.zone != nil && s.zone.NPCs() != nil {
			s.zone.NPCs().ClearMunch(objectID, run.expiresAt)
		}
		delete(s.campaignNPCMunches, objectID)
	}
	for targetObjectID, run := range s.campaignNPCPhysicalVulnerabilities {
		if run.cancel != nil {
			run.cancel()
		}
		_, _ = run.modifier.release(pool)
		delete(s.campaignNPCPhysicalVulnerabilities, targetObjectID)
	}
	for targetObjectID, run := range s.campaignNPCEnergyVulnerabilities {
		_, _ = run.modifier.release(pool)
		delete(s.campaignNPCEnergyVulnerabilities, targetObjectID)
	}
	for targetObjectID, run := range s.campaignNPCFears {
		if run.cancel != nil {
			run.cancel()
		}
		_, _ = run.modifier.release(pool)
		delete(s.campaignNPCFears, targetObjectID)
	}
	s.heroControls = nil
	s.enemySilenceExpiresAt = time.Time{}
	s.enemySleepExpiresAt = time.Time{}
	s.enemyStunExpiresAt = time.Time{}
	s.enemyStunTargetObjectID = 0
	s.enemyRootExpiresAt = time.Time{}
	s.enemyRootTargetObjectID = 0
	s.enemyFearExpiresAt = time.Time{}
	s.enemyFearTargetObjectID = 0
	for instanceID, run := range s.campaignNPCModifiers {
		if run.cancel != nil {
			run.cancel()
		}
		if run.fearTargetObjectID != 0 && s.zone != nil && s.zone.NPCs() != nil {
			s.zone.NPCs().ClearFear(run.fearTargetObjectID, run.fearExpiresAt)
		}
		if s.zone != nil && s.zone.Effect() != nil {
			s.zone.Effect().Remove(instanceID)
		}
		_, _ = run.release(pool)
		delete(s.campaignNPCModifiers, instanceID)
	}
}

func (r campaignNPCActionRuntime) produceSnipeMelee(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	request := campaignNPCAttackRequest{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		kind: campaignNPCAttackSnipeMelee,
	}
	isDeferred, err := r.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp,
		request.resume,
	)
	if err != nil {
		return nil, fmt.Errorf("enemySnipeMeleeStun: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound &&
		peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	target, isTargetFound := peerSession.campaignNPCAttackTarget(
		generation, objectID, enemy.TargetObjectID,
	)
	if isTargetFound {
		target, err = r.registry.sampleNPCTargetLocked(peerSession.zone, target, r.now())
		if err != nil {
			r.registry.mutex.RUnlock()
			return nil, fmt.Errorf("snipeMeleeTarget: %w", err)
		}
	}
	r.registry.mutex.RUnlock()
	if !isEnemyFound || enemy.IsDefeated || !isTargetFound {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	profile := zonenpc.ApplyAffixTiming(
		zonenpc.NomadSnipeMeleeProfile(enemy.Plan.NounName), enemy.Plan,
	)
	attackPlan, err := zonenpc.PlanAttackWithProfile(
		enemy, target.ObjectID, target.Position, profile, target.ActorFootprintRadius,
	)
	if err != nil {
		action, actionErr := campaignNPCActionWithProfile(
			enemy.Plan, target.ObjectID, target.Position, profile, target.ActorFootprintRadius,
		)
		if actionErr != nil {
			return nil, fmt.Errorf("enemySnipePursuitAction: %w", actionErr)
		}
		if !action.IsPursuitNeeded {
			return nil, nil
		}
		pursuitPackets, marshalErr := npcraknet.Pursuit(action)
		if marshalErr != nil {
			return nil, fmt.Errorf("enemySnipePursuitMarshal: %w", marshalErr)
		}
		scheduleErr := r.pursuit.schedule(
			packet, sessionKey, generation, objectID, timestamp,
			action.TargetPosition, profile, request.resume,
		)
		if scheduleErr != nil {
			r.releaseAction(sessionKey, generation, objectID)
			r.logger.Printf("RakNet campaign Snipe pursuit not scheduled object=%d: %v", objectID, scheduleErr)
		}
		return pursuitPackets, nil
	}
	startPackets, err := r.startNPCAttack(sessionKey, generation, attackPlan, timestamp)

	if err != nil {
		return nil, fmt.Errorf("enemySnipeStart: %w", err)
	}
	timeline, err := zonenpc.TimelineForAttack(attackPlan)
	if err != nil {
		return nil, fmt.Errorf("enemySnipeTimeline: %w", err)
	}
	schedule := campaignNPCAttackSchedule{request: request, plan: attackPlan}
	hitProducer := raknet.ScheduledPacketProducer{
		Delay: timeline.HitDelay, Produce: schedule.hit,
	}
	nextProducer := raknet.ScheduledPacketProducer{
		Delay: timeline.NextDelay, Produce: schedule.next,
	}
	_, scheduleErr := scheduleNPCProducers(r.registry, packet,
		[]raknet.ScheduledPacketProducer{hitProducer, nextProducer},
	)
	if scheduleErr != nil {
		r.releaseAction(sessionKey, generation, objectID)
		r.logger.Printf("RakNet campaign Snipe melee continuation not scheduled object=%d: %v", objectID, scheduleErr)
	}
	return startPackets, nil
}

type campaignSnipeSlowSchedule struct {
	runtime      campaignNPCActionRuntime
	packet       raknet.Packet
	sessionKey   string
	generation   uint64
	objectID     uint32
	timestamp    uint64
	hitTimestamp uint64
	startedAt    time.Time
	plan         zonenpc.AttackPlan
	run          *campaignNPCModifierRun
}

func (e campaignSnipeSlowSchedule) resume(
	timestamp uint64,
) ([][]byte, error) {
	return e.runtime.produceSnipeSlow(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignSnipeSlowSchedule) hit() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	current, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && current.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.plan.ActionGeneration) &&
		current.isCampaignNPCActionActiveAt(e.generation, e.objectID, e.runtime.now())
	if !isCurrent {
		e.runtime.registry.mutex.RUnlock()
		_, err := e.run.release(e.runtime.modifierPool)
		if err != nil {
			return nil, fmt.Errorf("enemySlowHitRelease: %w", err)
		}
		return nil, nil
	}
	// Build 103's InstantCast template pays after the hit wait, before validating the target.
	current.zone.NPCs().PayNomadSnipeSlowCooldown(e.plan, e.startedAt)
	target, isTargetFound := current.campaignNPCAttackTarget(e.generation, e.objectID, e.plan.TargetObjectID)
	if !isTargetFound || target.HitPoint <= 0 || e.runtime.isNPCTargetIntangibleLocked(&current, target, e.runtime.now()) {
		e.runtime.registry.mutex.RUnlock()
		_, err := e.run.release(e.runtime.modifierPool)
		if err != nil {
			return nil, fmt.Errorf("enemySlowHitRelease: %w", err)
		}
		return nil, nil
	}
	isBlocked, isImmune := e.runtime.equipmentModifierBlockLocked(&current, target, e.plan.Profile.ModifierName)
	e.runtime.registry.mutex.RUnlock()
	if isBlocked {
		_, releaseErr := e.run.release(e.runtime.modifierPool)
		if releaseErr != nil {
			return nil, fmt.Errorf("enemySlowPlanRelease: %w", releaseErr)
		}
		if isImmune && target.HitPoint > 0 {
			packet, marshalErr := npcraknet.Immune(e.objectID, target.ObjectID)
			if marshalErr != nil {
				return nil, fmt.Errorf("enemySlowImmune: %w", marshalErr)
			}
			return [][]byte{packet}, nil
		}
		return nil, nil
	}
	packet, err := npcraknet.ModifierCreate(
		e.plan, e.run.instanceID, e.hitTimestamp,
	)
	if err != nil {
		_, releaseErr := e.run.release(e.runtime.modifierPool)
		return nil, fmt.Errorf(
			"enemySlowCreate: %w", errors.Join(err, releaseErr),
		)
	}
	if !e.run.create() {
		return nil, nil
	}
	err = current.zone.Effect().Put(e.run.record)
	if err != nil {
		e.runtime.registry.mutex.Lock()
		latest, isLatestFound := e.runtime.registry.sessions[e.sessionKey]
		if isLatestFound && latest.generation == e.generation {
			latest.untrackCampaignNPCModifier(e.run)
			e.runtime.registry.sessions[e.sessionKey] = latest
		}
		e.runtime.registry.mutex.Unlock()
		_, releaseErr := e.run.release(e.runtime.modifierPool)
		return nil, fmt.Errorf(
			"enemySlowInventory: %w", errors.Join(err, releaseErr),
		)
	}
	e.runtime.registry.mutex.RLock()
	latest, isLatestFound := e.runtime.registry.sessions[e.sessionKey]
	attackSpeed := float32(0)
	movementSpeedBuff := float32(0)
	if isLatestFound && latest.generation == e.generation {
		attackSpeed = latest.enemyAttackSpeed()
		movementSpeedBuff = latest.enemyMovementSpeedBuff()
	}
	e.runtime.registry.mutex.RUnlock()
	attributePacket, err := latest.marshalHeroSlowAttributes(
		e.plan.TargetObjectID, attackSpeed, movementSpeedBuff,
	)
	if err != nil {
		return nil, fmt.Errorf("enemySlowHitAttributes: %w", err)
	}
	return [][]byte{packet, attributePacket}, nil
}

func (e campaignSnipeSlowSchedule) next() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	current, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && current.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.plan.ActionGeneration,
	)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent || e.runtime.finishScenarioNPCManualAction(e.sessionKey, e.generation, e.objectID, e.plan.ActionGeneration) {
		return nil, nil
	}
	packets, err := e.resume(e.timestamp + uint64(e.plan.Profile.ReleaseDelay/time.Millisecond))
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.plan.ActionGeneration)
		return packets, fmt.Errorf("enemySnipeNext: %w", err)
	}
	return packets, nil
}

func (e campaignSnipeSlowSchedule) remove() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	current, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && current.generation == e.generation
	attackSpeed := float32(0)
	movementSpeedBuff := float32(0)
	if isCurrent {
		if current.zone != nil && current.zone.Effect() != nil {
			current.zone.Effect().Remove(e.run.instanceID)
		}
		current.untrackCampaignNPCModifier(e.run)
		attackSpeed = current.enemyAttackSpeed()
		movementSpeedBuff = current.enemyMovementSpeedBuff()
		e.runtime.registry.sessions[e.sessionKey] = current
	}
	e.runtime.registry.mutex.Unlock()
	isCreated, err := e.run.release(e.runtime.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("enemySlowDeleteRelease: %w", err)
	}
	if !isCurrent || !isCreated {
		return nil, nil
	}
	packet, err := effectraknet.ModifierDelete(
		e.plan.TargetObjectID, e.run.instanceID,
	)
	if err != nil {
		return nil, fmt.Errorf("enemySlowDelete: %w", err)
	}
	attributePacket, err := current.marshalHeroSlowAttributes(
		e.plan.TargetObjectID, attackSpeed, movementSpeedBuff,
	)
	if err != nil {
		return nil, fmt.Errorf("enemySlowDeleteAttributes: %w", err)
	}
	return [][]byte{packet, attributePacket}, nil
}

func (r campaignNPCActionRuntime) produceSnipeSlow(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	resume := campaignSnipeSlowSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
	}
	isDeferred, err := r.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp,
		resume.resume,
	)
	if err != nil {
		return nil, fmt.Errorf("enemySnipeSlowStun: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound &&
		peerSession.isCampaignNPCSourceActive(generation, objectID) &&
		peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	if !isEnemyFound || enemy.IsDefeated {
		r.registry.mutex.RUnlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	startedAt := r.now()
	var slowPlan zonenpc.AttackPlan
	isSlowSelected := false
	if enemy.IsNomadSnipeSlowReady(startedAt) {
		// Build 103 condition 320 searches independently of the current melee target.
		for _, candidate := range peerSession.zone.LiveNPCTargetsForNPC(objectID) {
			target, sampleErr := r.registry.sampleNPCTargetLocked(peerSession.zone, candidate, startedAt)
			if sampleErr != nil {
				r.registry.mutex.RUnlock()
				return nil, fmt.Errorf("enemySlowTargetSample: %w", sampleErr)
			}
			slowPlan, isSlowSelected = r.registry.nomadSnipeSlowPlanLocked(&peerSession, enemy, target, startedAt)
			if isSlowSelected {
				break
			}
		}
	}
	r.registry.mutex.RUnlock()
	if !isSlowSelected {
		packets, meleeErr := r.produceSnipeMelee(packet, sessionKey, generation, objectID, timestamp)
		if meleeErr != nil {
			return packets, fmt.Errorf("snipePhaseMelee: %w", meleeErr)
		}
		return packets, nil
	}
	startPackets, err := r.startNPCAttack(sessionKey, generation, slowPlan, timestamp)
	if err != nil {
		return nil, fmt.Errorf("enemySlowStart: %w", err)
	}
	if len(startPackets) == 0 {
		return nil, nil
	}
	run, err := newCampaignNPCModifierRun(r.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("enemySlowRun: %w", err)
	}
	rank := slowPlan.Profile.AbilityRank
	rankIndex := rank - 1
	run.record = zoneeffect.Modifier{
		InstanceID: run.instanceID, GUID: slowPlan.Profile.ModifierGUID(),
		SourceObjectID: objectID, TargetObjectID: slowPlan.TargetObjectID,
		Rank: uint32(rank), Duration: slowPlan.Profile.ModifierDuration,
		Kind: zoneeffect.ModifierKindDebuff, InitiatorObject: objectID,
		StackCount:        1,
		AttackSpeed:       [...]float32{-0.3, -0.4, -0.5}[rankIndex],
		MovementSpeedBuff: [...]float32{-0.7, -0.8, -0.9}[rankIndex],
	}
	r.registry.mutex.Lock()
	currentSession, isCurrentFound := r.registry.sessions[sessionKey]
	isCurrent = isCurrentFound && currentSession.isCampaignNPCAttackGenerationActiveAt(
		generation, objectID, slowPlan.TargetObjectID, slowPlan.ActionGeneration, r.now(),
	)
	isBlocked := isCurrent && r.registry.isNativeIrreplaceableModifierBlocked(&currentSession, slowPlan.TargetObjectID, slowPlan.Profile.ModifierGUID())
	if isCurrent && !isBlocked {
		err = currentSession.trackCampaignNPCModifier(run)
		if err == nil {
			r.registry.sessions[sessionKey] = currentSession
		}
	}
	r.registry.mutex.Unlock()
	if !isCurrent || isBlocked {
		_, releaseErr := run.release(r.modifierPool)
		if releaseErr != nil {
			return nil, fmt.Errorf("enemySlowRelease: %w", releaseErr)
		}
		if isBlocked {
			packets, meleeErr := r.produceSnipeMelee(packet, sessionKey, generation, objectID, timestamp)
			if meleeErr != nil {
				return packets, fmt.Errorf("snipeBlockedMelee: %w", meleeErr)
			}
			return packets, nil
		}
		return nil, nil
	}
	if err != nil {
		_, releaseErr := run.release(r.modifierPool)
		return nil, fmt.Errorf("enemySlowTrack: %w", errors.Join(err, releaseErr))
	}
	hitTimestamp := timestamp + uint64(slowPlan.Profile.HitDelay/time.Millisecond)
	schedule := campaignSnipeSlowSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		hitTimestamp: hitTimestamp, startedAt: startedAt,
		plan: slowPlan, run: run,
	}
	hitProducer := raknet.ScheduledPacketProducer{
		Delay: slowPlan.Profile.HitDelay, Produce: schedule.hit,
	}
	nextProducer := raknet.ScheduledPacketProducer{
		Delay: slowPlan.Profile.ReleaseDelay, Produce: schedule.next,
	}
	deleteProducer := raknet.ScheduledPacketProducer{
		Delay:   slowPlan.Profile.HitDelay + slowPlan.Profile.ModifierDuration,
		Produce: schedule.remove,
	}
	_, scheduleErr := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{
		hitProducer, nextProducer, deleteProducer,
	})
	if scheduleErr != nil {
		r.registry.mutex.Lock()
		currentSession, isCurrentFound := r.registry.sessions[sessionKey]
		if isCurrentFound && currentSession.generation == generation {
			currentSession.untrackCampaignNPCModifier(run)
			r.registry.sessions[sessionKey] = currentSession
		}
		r.registry.mutex.Unlock()
		_, releaseErr := run.release(r.modifierPool)
		return nil, fmt.Errorf("enemySlowSchedule: %w", errors.Join(scheduleErr, releaseErr))
	}
	return startPackets, nil
}

func planCampaignNPCHasterBuff(
	enemy zonenpc.Snapshot, target zonenpc.Snapshot,
) (zonenpc.AttackPlan, error) {
	profile, isFound := zonenpc.ActionProfileForPlan(enemy.Plan)
	if !isFound || profile.Family != zonenpc.ActionZelemHaster ||
		profile.ModifierName == "" || profile.ModifierDuration <= 0 {
		return zonenpc.AttackPlan{}, errors.New("enemy haste unsupported")
	}
	if enemy.IsDefeated || enemy.HitPoint <= 0 || target.IsDefeated ||
		target.HitPoint <= 0 || target.Faction != enemy.Faction {
		return zonenpc.AttackPlan{}, errors.New("enemy haste source unavailable")
	}
	return zonenpc.AttackPlan{
		SourceObjectID: enemy.Plan.ObjectID, TargetObjectID: target.Plan.ObjectID,
		ActionGeneration: enemy.ActionGeneration,
		SourcePosition:   enemy.Plan.Position, TargetPosition: target.Plan.Position,
		Profile: profile,
	}, nil
}

func planCampaignNPCHasterAttack(
	enemy zonenpc.Snapshot, targetObjectID uint32,
	targetPosition game.Vec3, targetFootprintRadius float32,

) (zonenpc.AttackPlan, error) {
	profile, isFound := zonenpc.ActionProfileForNoun(enemy.Plan.NounName)
	if !isFound || profile.Family != zonenpc.ActionZelemHaster {
		return zonenpc.AttackPlan{}, errors.New("enemy haste attack unsupported")
	}
	attackProfile := zonenpc.ZelemHasterAttackProfile()
	attackProfile.MovementSpeed = profile.MovementSpeed
	attackProfile.NonCombatMovementSpeed = profile.NonCombatMovementSpeed
	attackProfile = zonenpc.ApplyAffixTiming(attackProfile, enemy.Plan)
	return zonenpc.PlanAttackWithProfile(
		enemy, targetObjectID, targetPosition,
		attackProfile, targetFootprintRadius,
	)
}

func campaignNPCHasterProjectileAbility(
	profile zonenpc.ActionProfile,
) (sim.AbilityDefinition, error) {
	return campaignNPCProjectileAbility(profile)
}

type campaignHasterBuffSchedule struct {
	runtime        campaignNPCActionRuntime
	packet         raknet.Packet
	sessionKey     string
	generation     uint64
	objectID       uint32
	timestamp      uint64
	hitTimestamp   uint64
	startedAt      time.Time
	nextDelay      time.Duration
	hasteExpiresAt time.Time
	plan           zonenpc.AttackPlan
	run            *campaignNPCModifierRun
}

func (e campaignHasterBuffSchedule) resume(
	timestamp uint64,
) ([][]byte, error) {
	return e.runtime.produceHasterBuff(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignHasterBuffSchedule) hit() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	current, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || current.zone == nil || current.zone.NPCs() == nil {
		e.runtime.registry.mutex.RUnlock()
		_, err := e.run.release(e.runtime.modifierPool)
		if err != nil {
			return nil, fmt.Errorf("enemyHasterBuffHitRelease: %w", err)
		}
		return nil, nil
	}
	isCurrent := current.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.plan.ActionGeneration) &&
		current.isCampaignNPCActionActiveAt(e.generation, e.objectID, e.runtime.now())
	if isCurrent {
		isCurrent = current.zone.NPCs().PayHasterCooldown(e.plan, e.startedAt)
	}
	npc, isNPCFound := current.zone.NPCs().NPC(e.objectID)
	target, isTargetFound := current.zone.NPCs().NPC(e.plan.TargetObjectID)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent || !isNPCFound || npc.IsDefeated || !isTargetFound ||
		target.IsDefeated || target.Faction != npc.Faction || target.IsZelemHasted(e.runtime.now()) {
		_, err := e.run.release(e.runtime.modifierPool)
		if err != nil {
			return nil, fmt.Errorf("enemyHasterBuffHitRelease: %w", err)
		}
		return nil, nil
	}
	packet, err := npcraknet.ModifierCreate(
		e.plan, e.run.instanceID, e.hitTimestamp,
	)
	if err != nil {
		_, releaseErr := e.run.release(e.runtime.modifierPool)
		return nil, fmt.Errorf(
			"enemyHasterBuffCreate: %w", errors.Join(err, releaseErr),
		)
	}
	if !e.run.create() {
		return nil, nil
	}
	err = current.zone.Effect().Put(e.run.record)
	if err != nil {
		e.runtime.registry.mutex.Lock()
		latest, isLatestFound := e.runtime.registry.sessions[e.sessionKey]
		if isLatestFound && latest.generation == e.generation {
			latest.untrackCampaignNPCModifier(e.run)
			e.runtime.registry.sessions[e.sessionKey] = latest
		}
		e.runtime.registry.mutex.Unlock()
		_, releaseErr := e.run.release(e.runtime.modifierPool)
		return nil, fmt.Errorf(
			"enemyHasterBuffInventory: %w", errors.Join(err, releaseErr),
		)
	}
	err = current.zone.NPCs().ApplyHaste(
		e.plan.TargetObjectID, e.hasteExpiresAt, 0.25, 0.25, 0.50,
	)
	if err != nil {
		current.zone.Effect().Remove(e.run.instanceID)
		e.runtime.registry.mutex.Lock()
		latest, isLatestFound := e.runtime.registry.sessions[e.sessionKey]
		if isLatestFound && latest.generation == e.generation {
			latest.untrackCampaignNPCModifier(e.run)
			e.runtime.registry.sessions[e.sessionKey] = latest
		}
		e.runtime.registry.mutex.Unlock()
		_, releaseErr := e.run.release(e.runtime.modifierPool)
		return nil, fmt.Errorf(
			"enemyHasterBuffApply: %w", errors.Join(err, releaseErr),
		)
	}
	err = e.publishHasteMark(current.zone)
	if err != nil && e.runtime.logger != nil {
		e.runtime.logger.Printf("Zelem Haste mark unavailable target=%d: %v", e.plan.TargetObjectID, err)
	}
	return [][]byte{packet}, nil
}

func (e campaignHasterBuffSchedule) release() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	current, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && current.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.plan.ActionGeneration,
	)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	if e.plan.Profile.AbilityName != "" && e.runtime.finishScenarioNPCManualAction(
		e.sessionKey, e.generation, e.objectID, e.plan.ActionGeneration,
	) {
		return nil, nil
	}
	packets, err := e.resume(e.timestamp + uint64(e.nextDelay/time.Millisecond))
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.plan.ActionGeneration)
		return packets, fmt.Errorf("hasterPhaseResume: %w", err)
	}
	return packets, nil
}

func (e campaignHasterBuffSchedule) remove() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	current, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && current.generation == e.generation
	if isCurrent && current.campaignNPCModifiers[e.run.instanceID] != e.run {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if isCurrent {
		if current.zone != nil && current.zone.Effect() != nil {
			current.zone.Effect().Remove(e.run.instanceID)
		}
		current.zone.NPCs().ClearHaste(e.plan.TargetObjectID, e.hasteExpiresAt)
		current.untrackCampaignNPCModifier(e.run)
		e.runtime.registry.sessions[e.sessionKey] = current
	}
	e.runtime.registry.mutex.Unlock()
	isCreated, err := e.run.release(e.runtime.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("enemyHasterBuffDeleteRelease: %w", err)
	}
	if !isCurrent || !isCreated {
		return nil, nil
	}
	packet, err := effectraknet.ModifierDelete(
		e.plan.TargetObjectID, e.run.instanceID,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyHasterBuffDelete: %w", err)
	}
	return [][]byte{packet}, nil
}

func (r campaignNPCActionRuntime) produceHasterBuff(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	resume := campaignHasterBuffSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
	}
	isDeferred, err := r.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp,
		resume.resume,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyHasterBuffStun: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound &&
		peerSession.isCampaignNPCSourceActive(generation, objectID)
	enemy := zonenpc.Snapshot{}
	isEnemyFound := false
	if isCurrent {
		enemy, isEnemyFound = peerSession.zone.NPCs().NPC(objectID)
	}
	r.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	if !isEnemyFound || enemy.IsDefeated {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	startedAt := r.now()
	target, isAllyFound := hasterBuffTarget(peerSession.zone.NPCs(), enemy, startedAt)
	if !isAllyFound {
		if startedAt.Before(enemy.HasterShotReadyAt()) {
			retryAt := enemy.HasterShotReadyAt()
			if buffReadyAt := enemy.HasterBuffReadyAt(); startedAt.Before(buffReadyAt) && buffReadyAt.Before(retryAt) {
				retryAt = buffReadyAt
			}
			resume.plan.ActionGeneration = enemy.ActionGeneration
			resume.nextDelay = retryAt.Sub(startedAt)
			err = scheduleNPCProducer(r.registry, packet, resume.nextDelay, resume.release)
			if err != nil {
				r.releaseActionGeneration(sessionKey, generation, objectID, enemy.ActionGeneration)
				return nil, fmt.Errorf("hasterPhaseWait: %w", err)
			}
			return nil, nil
		}
		packets, shotErr := r.produceHasterProjectile(packet, sessionKey, generation, objectID, timestamp)
		if shotErr != nil {
			return packets, fmt.Errorf("hasterPhaseShot: %w", shotErr)
		}
		return packets, nil
	}
	plan, err := planCampaignNPCHasterBuff(enemy, target)
	if err != nil {
		return nil, fmt.Errorf("enemyHasterBuffPlan: %w", err)
	}
	startPackets, err := r.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		return nil, fmt.Errorf("enemyHasterBuffStart: %w", err)
	}
	if len(startPackets) == 0 {
		return nil, nil
	}
	run, err := newCampaignNPCModifierRun(r.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("enemyHasterBuffRun: %w", err)
	}
	run.record = zoneeffect.Modifier{
		InstanceID: run.instanceID, GUID: util.HashID(plan.Profile.ModifierName),
		SourceObjectID: objectID, TargetObjectID: plan.TargetObjectID,
		Rank: 1, Duration: plan.Profile.ModifierDuration,
		Kind: zoneeffect.ModifierKindBuff, IsHaste: true,
		InitiatorObject: objectID,
		StackCount:      1, AttackSpeed: 0.25, CooldownReduction: 0.25,
		MovementSpeedBuff: 0.50,
	}
	hasteExpiresAt := r.now().Add(
		plan.Profile.HitDelay + plan.Profile.ModifierDuration,
	)
	run.hasteExpiresAt = hasteExpiresAt
	r.registry.mutex.Lock()
	currentSession, isCurrentFound := r.registry.sessions[sessionKey]
	isCurrent = isCurrentFound &&
		currentSession.isCampaignNPCSourceGenerationActive(generation, objectID, plan.ActionGeneration)
	if isCurrent {
		err = currentSession.trackCampaignNPCModifier(run)
		if err == nil {
			r.registry.sessions[sessionKey] = currentSession

		}
	}
	r.registry.mutex.Unlock()
	if !isCurrent {
		_, releaseErr := run.release(r.modifierPool)
		if releaseErr != nil {
			return nil, fmt.Errorf("enemyHasterBuffRelease: %w", releaseErr)
		}
		return nil, nil
	}
	if err != nil {
		_, releaseErr := run.release(r.modifierPool)
		return nil, fmt.Errorf("enemyHasterBuffTrack: %w", errors.Join(err, releaseErr))
	}
	hitTimestamp := timestamp + uint64(plan.Profile.HitDelay/time.Millisecond)
	schedule := campaignHasterBuffSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		hitTimestamp: hitTimestamp, startedAt: startedAt, nextDelay: plan.Profile.ReleaseDelay,
		hasteExpiresAt: hasteExpiresAt,
		plan:           plan, run: run,
	}
	hitProducer := raknet.ScheduledPacketProducer{
		Delay: plan.Profile.HitDelay, Produce: schedule.hit,
	}
	releaseProducer := raknet.ScheduledPacketProducer{
		Delay: plan.Profile.ReleaseDelay, Produce: schedule.release,
	}
	deleteProducer := raknet.ScheduledPacketProducer{
		Delay:   plan.Profile.HitDelay + plan.Profile.ModifierDuration,
		Produce: schedule.remove,
	}
	cancel, scheduleErr := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{
		hitProducer, releaseProducer, deleteProducer,
	})
	if scheduleErr == nil && cancel == nil {
		scheduleErr = errors.New("nil cancellation")
	}
	if scheduleErr != nil {
		r.registry.mutex.Lock()
		currentSession, isCurrentFound := r.registry.sessions[sessionKey]
		if isCurrentFound && currentSession.generation == generation {
			currentSession.untrackCampaignNPCModifier(run)
			r.registry.sessions[sessionKey] = currentSession
		}
		r.registry.mutex.Unlock()
		_, releaseErr := run.release(r.modifierPool)
		return nil, fmt.Errorf("enemyHasterBuffSchedule: %w", errors.Join(scheduleErr, releaseErr))
	}
	run.cancel = cancel
	return startPackets, nil
}

func isCampaignNPCSecondaryPursuit(abilityName string) bool {
	switch abilityName {
	case "CryosBasicChargeHeadbutt", "GhostlyBolt", "GhostlyBoltFlee", "DrainerMelee", "ZelemBasicHybridMelee",
		"NomadBioSpecialTwoJumpAttack", "CitadelSpecialTwo_Melee", "PistonPunch", "NoctGhostChargerPose",
		"Smash", "StealthAttack", "RezMelee", "FastSwipe",
		"NomadSpecialOneCleave", "NomadSpacetimeAgent_Blink", "PositionFirePet",
		"SupportFlee", "SupportFleeFacing", "OmicronApproach",
		"Burrow", "Flee",
		"VerdanthBasicPickyMelee", "VerdanthBasicPickyChargingAttack":
		return true
	default:
		return false
	}
}

func (r campaignNPCActionRuntime) applyEnemyAreaAttackDamage(
	peerSession *gameplayPeerSession,
	generation uint64,
	plan zonenpc.AttackPlan,
	result zonenpc.AttackResult,
	timestamp uint64,
) ([][]byte, sporenet.PlayerStatDelta, bool, error) {
	return r.applyEnemyDamage(
		peerSession, generation, plan, result, timestamp, false, true, false,
	)
}

func (r campaignNPCActionRuntime) isSilenced(
	sessionKey string, generation uint64, objectID uint32,
) bool {
	if sessionKey == "" || generation == 0 || objectID == 0 || r.now == nil {
		return false
	}
	r.registry.mutex.RLock()
	defer r.registry.mutex.RUnlock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if !isFound || !peerSession.isCampaignNPCSourceActive(generation, objectID) {
		return false
	}
	return peerSession.zone.NPCs().SilenceRemaining(objectID, r.now()) > 0
}

func (r campaignNPCActionRuntime) applyEnemyStatusDamage(
	peerSession *gameplayPeerSession,
	generation uint64,
	plan zonenpc.AttackPlan,
	result zonenpc.AttackResult,
	timestamp uint64,
) ([][]byte, sporenet.PlayerStatDelta, bool, error) {
	return r.applyEnemyDamage(
		peerSession, generation, plan, result, timestamp, true, false, false,
	)
}

func (r campaignNPCActionRuntime) applyEnemyReflectedDamage(
	peerSession *gameplayPeerSession,
	generation uint64,
	plan zonenpc.AttackPlan,
	source zonenpc.Snapshot, amount float32,
	timestamp uint64,
) ([][]byte, sporenet.PlayerStatDelta, bool, error) {
	damage, err := source.ReflectedDamage(plan.Profile, amount, r.now())
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, false, fmt.Errorf("reflectDamage: %w", err)
	}
	plan.Damage = damage
	result, err := zonenpc.CommitAttack(peerSession.zone.NPCRandom(), plan, source.EffectiveCriticalRating(), r.program.Critical)
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, false, fmt.Errorf("reflectCommit: %w", err)
	}
	return r.applyEnemyDamage(
		peerSession, generation, plan, result, timestamp, false, false, true,
	)
}

// heroTargetSession resolves the connection-local owner of a shared-zone hero.
// The caller holds registry.mutex while using the returned map-backed copy.
func (r campaignNPCActionRuntime) heroTargetSession(
	peerSession *gameplayPeerSession, target zone.NPCTarget,
) (*gameplayPeerSession, string) {
	if peerSession == nil || !target.IsHero {
		return nil, ""
	}
	if target.UserID == peerSession.binding.UserID &&
		target.PeerGeneration == peerSession.generation &&
		target.ObjectID == peerSession.deployedObjectID {
		return peerSession, ""
	}
	for sessionKey, candidate := range r.registry.sessions {
		if candidate.zone != peerSession.zone ||
			candidate.binding.UserID != target.UserID ||
			candidate.generation != target.PeerGeneration ||
			candidate.deployedObjectID != target.ObjectID {
			continue
		}
		targetSession := candidate
		return &targetSession, sessionKey
	}
	return nil, ""
}

func (r campaignNPCActionRuntime) commitHeroTargetDamage(
	peerSession *gameplayPeerSession,
	targetSession *gameplayPeerSession,
	targetSessionKey string,
	hitPackets [][]byte,
	damage zone.NPCTargetDamage,
	distribution soulLinkDistribution,
	profile zonenpc.ActionProfile, isCritical bool,
	timestamp uint64,
	receipts ...*enemyDamageReceipt,
) ([][]byte, sporenet.PlayerStatDelta, error) {
	if targetSession == nil {
		return hitPackets, sporenet.PlayerStatDelta{},
			errors.New("enemy target session unavailable")
	}
	if damage.PreviousHitPoint > damage.HitPoint {
		wakeErr := r.wakeHeroSleepLocked(peerSession, targetSession)
		if wakeErr != nil {
			return nil, sporenet.PlayerStatDelta{}, fmt.Errorf("targetSleepWake: %w", wakeErr)
		}
	}
	if damage.IsDefeated {
		cleanupPackets, cleanupErr := r.retireNPCSupportTargetLocked(peerSession, targetSession.deployedObjectID)
		if cleanupErr != nil {
			return nil, sporenet.PlayerStatDelta{}, fmt.Errorf("targetSupportRetire: %w", cleanupErr)
		}
		hitPackets = append(hitPackets, cleanupPackets...)
	}
	// Reserve heroes must take their share before a lethal active hit selects
	// a replacement or decides whether the whole squad has been defeated.
	var receipt *enemyDamageReceipt
	if len(receipts) != 0 {
		receipt = receipts[0]
	}
	sharePackets := [][]byte(nil)
	sharedDamage := float32(0)
	var err error
	if receipt != nil && receipt.IsShareCommitted {
		sharePackets, sharedDamage = receipt.SharePackets, receipt.SharedDamage
	} else {
		sharePackets, sharedDamage, err = distribution.commit(targetSession)
		if err != nil {
			return nil, sporenet.PlayerStatDelta{}, fmt.Errorf("targetSoulLink: %w", err)
		}
		if receipt != nil {
			receipt.IsShareCommitted = true
			receipt.SharePackets, receipt.SharedDamage = sharePackets, sharedDamage
		}
	}
	isLocalTarget := targetSession == peerSession
	var squadPacket []byte
	if !isLocalTarget && damage.IsDefeated {
		// Build 103 0x9c23f0 counts reserves from Labs records. Capture the
		// fallen slot before the transition deploys a replacement.
		actor, isFound := targetSession.zone.Hero().SnapshotByObjectID(targetSession.deployedObjectID)
		if isFound {
			squadPacket, err = raknet.MarshalApplication(raknet.LabsPlayerCharacterResourceMessage{
				PlayerSlot: uint8(targetSession.binding.Slot), CreatureIndex: actor.CreatureIndex,
				Resource: raknet.LabsCharacterResource{
					Health: damage.HitPoint, MaxHealth: actor.MaximumHitPoint,
					Mana: actor.ManaPoint, MaxMana: actor.MaximumManaPoint,
				},
			})
			if err != nil {
				return nil, sporenet.PlayerStatDelta{}, fmt.Errorf("fallenResource: %w", err)
			}
		}
	}
	transitionPackets := hitPackets
	if !isLocalTarget {
		transitionPackets = append([][]byte(nil), hitPackets...)
	}
	transitionPackets = append(transitionPackets, sharePackets...)
	deathState := targetSession.heroCriticalDeathState(r.program.HeroCriticalDeathStates, criticalDeathAttack(profile), isCritical && damage.IsDefeated)
	packets, statDelta, err := targetSession.applyCampaignCommittedDamageHitPackets(
		transitionPackets, damage.PreviousHitPoint, damage.HitPoint,
		deathState, timestamp, r.now(), receipt,
	)
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, fmt.Errorf("targetTransition: %w", err)
	}
	packets = append(packets, r.registry.takePlasmaWreathRestorationLocked(targetSession)...)
	statDelta.PVEDamageTaken += float64(sharedDamage)
	if isLocalTarget {
		if receipt != nil {
			targetSession.queuePackets(mutationPrivateDamagePackets(packets))
			return gameplayPeerPresentationPackets(packets), statDelta, nil
		}
		return packets, statDelta, nil
	}
	// The producer/response broadcasts shared presentation after commit. Queue
	// only the remote hero's private transition here, otherwise that recipient
	// receives every shared combat event twice.
	targetSession.queuePackets(mutationPrivateDamagePackets(packets))
	targetSession.queueStatDelta(statDelta)
	if targetSessionKey != "" {
		r.registry.sessions[targetSessionKey] = *targetSession
	}
	// The NPC action owner is excluded from the normal hero resource projection.
	presentations := gameplayPeerPresentationPackets(packets)
	if len(squadPacket) != 0 {
		presentations = append([][]byte{squadPacket}, presentations...)
	}
	return presentations, sporenet.PlayerStatDelta{}, nil
}

func (r campaignNPCActionRuntime) deliverHeroTargetPackets(
	peerSession *gameplayPeerSession,
	targetSession *gameplayPeerSession,
	targetSessionKey string,
	packets [][]byte,
	statDelta sporenet.PlayerStatDelta,
	receipts ...*enemyDamageReceipt,
) ([][]byte, sporenet.PlayerStatDelta, error) {
	packets = append(packets, r.registry.takePlasmaWreathRestorationLocked(targetSession)...)
	if len(receipts) != 0 && receipts[0] != nil && targetSession != nil {
		targetSession.queuePackets(mutationPrivateDamagePackets(packets))
		if targetSession == peerSession {
			return gameplayPeerPresentationPackets(packets), statDelta, nil
		}
		targetSession.queueStatDelta(statDelta)
		if targetSessionKey != "" {
			r.registry.sessions[targetSessionKey] = *targetSession
		}
		return gameplayPeerPresentationPackets(packets), sporenet.PlayerStatDelta{}, nil
	}
	if targetSession == nil || targetSession == peerSession {
		return packets, statDelta, nil
	}
	targetSession.queuePackets(mutationPrivateDamagePackets(packets))
	targetSession.queueStatDelta(statDelta)
	if targetSessionKey != "" {
		r.registry.sessions[targetSessionKey] = *targetSession
	}
	return gameplayPeerPresentationPackets(packets), sporenet.PlayerStatDelta{}, nil
}

func (r campaignNPCActionRuntime) commitHeroTargetReactions(
	peerSession *gameplayPeerSession,
	targetSession *gameplayPeerSession,
	targetSessionKey string,
	packets [][]byte,
	statDelta sporenet.PlayerStatDelta,
	damage zone.NPCTargetDamage,
	plan zonenpc.AttackPlan,
	timestamp uint64,
	receipts ...*enemyDamageReceipt,
) ([][]byte, sporenet.PlayerStatDelta, error) {
	if targetSession != nil && targetSession.deployedObjectID == plan.TargetObjectID {
		r.reservePlasmaWreathReactionLocked(targetSession, plan.SourceObjectID, timestamp)
	}
	if targetSession == nil || damage.PreviousHitPoint <= damage.HitPoint {
		return packets, statDelta, nil
	}
	// Catalyst retaliation belongs to the hit hero even on a lethal hit that
	// deployed a reserve. Other reactions require that the original hero survive.
	if damage.HitPoint <= 0 || targetSession.deployedObjectID != plan.TargetObjectID {
		r.scheduleCrystalThornsLocked(targetSession, plan, timestamp)
		return packets, statDelta, nil
	}
	plasmaPackets, err := r.triggerPlasmaSentinelActive(targetSession, timestamp)
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, fmt.Errorf("plasmaSentinel: %w", err)
	}
	reactionPackets := plasmaPackets
	err = reserveQuantumStateReactionLocked(
		targetSession, targetSession.deployedObjectID, plan.SourceObjectID, timestamp,
	)
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, fmt.Errorf("quantumState: %w", err)
	}
	if damage.HitPoint > 0 {
		targetSession.applyPassiveDamageTaken(r.now())
		mantlePackets, mantleErr := targetSession.presentHardenedMantle(
			r.registry, r.modifierPool, r.effectPool, timestamp,
		)
		if mantleErr != nil {
			r.logger.Printf("RakNet Hardened Mantle presentation omitted object=%d: %v", targetSession.deployedObjectID, mantleErr)
		}
		reactionPackets = append(reactionPackets, mantlePackets...)
	}
	r.scheduleCrystalThornsLocked(targetSession, plan, timestamp)
	if len(receipts) != 0 && receipts[0] != nil {
		targetSession.queuePackets(mutationPrivateDamagePackets(reactionPackets))
		if targetSessionKey != "" {
			r.registry.sessions[targetSessionKey] = *targetSession
		}
		return append(packets, gameplayPeerPresentationPackets(reactionPackets)...), statDelta, nil
	}
	if targetSession == peerSession {
		return append(packets, reactionPackets...), statDelta, nil
	}
	targetSession.queuePackets(mutationPrivateDamagePackets(reactionPackets))
	if targetSessionKey != "" {
		r.registry.sessions[targetSessionKey] = *targetSession
	}
	return append(packets, gameplayPeerPresentationPackets(reactionPackets)...), statDelta, nil
}

func shieldCombatEvent(
	sourceObjectID uint32, targetObjectID uint32, damage float32,
	absorbedAmount float32, hitPoint float32, isCritical bool,
) ([]byte, error) {
	if sourceObjectID == 0 || targetObjectID == 0 || damage < 0 ||
		absorbedAmount <= 0 || hitPoint < 0 ||
		math.IsNaN(float64(damage)) || math.IsInf(float64(damage), 0) ||
		math.IsNaN(float64(absorbedAmount)) || math.IsInf(float64(absorbedAmount), 0) ||
		math.IsNaN(float64(hitPoint)) || math.IsInf(float64(hitPoint), 0) {
		return nil, errors.New("shield combat event invalid")
	}
	flags := uint16(0)
	if damage > 0 {
		flags |= 0x0001
	}
	if hitPoint == 0 && damage > 0 {
		flags |= 0x0004
	}
	if isCritical {
		flags |= 0x0008
	}
	packet, err := raknet.MarshalApplication(raknet.CombatEventMessage{
		Flags: flags, DeltaHealth: damage, AbsorbedAmount: absorbedAmount,
		TargetID: targetObjectID, SourceID: sourceObjectID,
		IntegerHPChange: -int32(damage),
	})
	if err != nil {
		return nil, fmt.Errorf("shieldEventMarshal: %w", err)
	}
	return packet, nil
}

func replaceShieldCombatEvent(
	packets [][]byte, sourceObjectID uint32, targetObjectID uint32,
	damage float32, absorbedAmount float32, hitPoint float32, isCritical bool,
) ([][]byte, error) {
	eventPacket, err := shieldCombatEvent(
		sourceObjectID, targetObjectID, damage, absorbedAmount, hitPoint, isCritical,
	)
	if err != nil {
		return nil, fmt.Errorf("shieldEvent: %w", err)
	}
	replacedPackets := append([][]byte(nil), packets...)
	isReplaced := false
	for index, packet := range replacedPackets {
		if len(packet) == 0 || packet[0] != byte(raknet.CombatEvent) {
			continue
		}
		replacedPackets[index] = eventPacket
		isReplaced = true
		break
	}
	if !isReplaced {
		return nil, errors.New("shield combat event missing")
	}
	return replacedPackets, nil
}

func (r campaignNPCActionRuntime) applyEnemyDamage(
	peerSession *gameplayPeerSession,
	generation uint64,
	plan zonenpc.AttackPlan,
	result zonenpc.AttackResult,
	timestamp uint64,
	isRetainedStatus bool, isAreaAttack bool, isDefeatedSourceAllowed bool,
	receipts ...*enemyDamageReceipt,
) ([][]byte, sporenet.PlayerStatDelta, bool, error) {
	var receipt *enemyDamageReceipt
	if len(receipts) != 0 {
		receipt = receipts[0]
	}
	if receipt != nil && receipt.IsCommitted {
		return r.finishEnemyDamage(peerSession, generation, timestamp, receipt)
	}
	if plan.Profile.AbilityName == "MutationAgent_AoE" && receipt == nil {
		return nil, sporenet.PlayerStatDelta{}, false, errors.New("mutation damage receipt unavailable")
	}
	if peerSession == nil || peerSession.zone == nil || r.now == nil {
		return nil, sporenet.PlayerStatDelta{}, false,
			errors.New("enemy damage runtime unavailable")
	}
	if !isRetainedStatus && !plan.Profile.IsRetainedVolumeDamage && !isDefeatedSourceAllowed &&
		!peerSession.isCampaignNPCActionActiveAt(
			generation, plan.SourceObjectID, r.now(),
		) {
		return nil, sporenet.PlayerStatDelta{}, false, nil
	}
	target, isTargetFound := peerSession.campaignNPCAttackTarget(
		generation, plan.SourceObjectID, plan.TargetObjectID,
	)
	if plan.Profile.AbilityName == "MutationAgent_AoE" && plan.Profile.IsRetainedVolumeDamage {
		target, isTargetFound = peerSession.zone.MutationTarget(receipt.Faction, plan.TargetObjectID, r.now())
	}
	if plan.Profile.AbilityName == "DrainerDeathDetonate" || plan.Profile.AbilityName == "CryosGeyserPassive" {
		target, isTargetFound = r.drainerDeathTargetLocked(peerSession.zone, plan.TargetObjectID)
	}
	switch plan.Profile.AbilityName {
	case "VentFlameCone", "AcMalfunction", "CitadelPlasmaBurn", "NightmareVineRoots", "MushroomCryosPoison":
		target, isTargetFound = peerSession.zone.NPCContactTarget(plan.TargetObjectID)
		isTargetFound = isTargetFound && peerSession.generation == generation &&
			!r.isNPCTargetIntangibleLocked(peerSession, target, r.now())
	}
	if !isTargetFound || target.ObjectID != plan.TargetObjectID {
		return nil, sporenet.PlayerStatDelta{}, false, nil
	}
	targetSession, targetSessionKey := r.heroTargetSession(peerSession, target)
	if plan.Profile.AbilityName == "MutationAgent_AoE" && plan.Profile.IsRetainedVolumeDamage {
		targetSession, targetSessionKey = r.mutationHeroTargetSession(peerSession, target)
	}
	if receipt != nil {
		defer r.retainMutationTargetSessionLocked(targetSession, targetSessionKey)
	}
	if target.IsHero && targetSession == nil {
		return nil, sporenet.PlayerStatDelta{}, false, nil
	}
	damageEventSourceID := plan.SourceObjectID
	isPlasmaWall := plan.Profile.AbilityName == "PlasmaWall" && plan.Profile.IsRetainedVolumeDamage
	isFrogPoison := plan.Profile.ModifierName == "NomadSpecialFour_Poison" && isRetainedStatus
	if plan.InitiatorObjectID != 0 && (isPlasmaWall || isFrogPoison) {
		// Build 103 reads the attacker's NPC class at 0x4E353F. Neither
		// firewall segments nor poison pools have one.
		damageEventSourceID = plan.InitiatorObjectID
	}
	defenseReq := enemyDefenseRequest(plan.Profile, result.Damage, isAreaAttack, isRetainedStatus)
	defenseReq.IsDirectAttack = plan.SourceObjectID != 0 && plan.Profile.IsDamageProfileKnown &&
		!isDefeatedSourceAllowed && !plan.Profile.IsRetainedVolumeDamage
	plan.Profile.DamageSource = defenseReq.DamageSource
	defenseFlags := uint16(0)
	if target.IsHero {
		var defenseErr error
		if receipt != nil && receipt.IsDefenseRolled {
			defenseFlags = receipt.DefenseFlags
		} else {
			defenseFlags, defenseErr = targetSession.rollDefense(peerSession.zone.NPCRandom(), defenseReq, r.program.Critical)
		}
		if defenseErr != nil {
			return nil, sporenet.PlayerStatDelta{}, false,
				fmt.Errorf("enemyDefense: %w", defenseErr)
		}
		if receipt != nil {
			receipt.IsDefenseRolled, receipt.DefenseFlags = true, defenseFlags
		}
	}
	if defenseFlags != 0 {
		feedbackPacket, feedbackErr := defenseFeedback(damageEventSourceID, target.ObjectID, defenseFlags)
		if feedbackErr != nil {
			return nil, sporenet.PlayerStatDelta{}, false,
				fmt.Errorf("enemyDefenseFeedback: %w", feedbackErr)
		}
		packets, statDelta, err := targetSession.applyCampaignDamageHitPackets(
			nil, target.HitPoint, timestamp, r.now(),
		)
		if err != nil {
			return nil, sporenet.PlayerStatDelta{}, false,
				fmt.Errorf("enemyDamageDodge: %w", err)
		}
		packets = append(packets, feedbackPacket)
		if defenseFlags == 0x20 && !defenseReq.IsProjectileContact {
			r.scheduleGhostFormDrainLocked(targetSession, plan, timestamp)
		}
		packets, statDelta, err = r.deliverHeroTargetPackets(
			peerSession, targetSession, targetSessionKey, packets, statDelta, receipt,
		)
		return packets, statDelta, false, err
	}
	if target.IsHero && targetSession.isHeroDamageImmune(r.now()) {
		var immunePacket []byte
		var immunityErr error
		if plan.Profile.AbilityName == "CryosGeyserPassive" && plan.SourceObjectID == 0 {
			immunePacket, immunityErr = geyserImmunePacket(target.ObjectID)
		} else {
			immunePacket, immunityErr = npcraknet.Immune(damageEventSourceID, target.ObjectID)
		}
		if immunityErr != nil {
			return nil, sporenet.PlayerStatDelta{}, false,
				fmt.Errorf("enemyDamageImmuneMarshal: %w", immunityErr)
		}
		packets, statDelta, immunityErr := targetSession.applyCampaignDamageHitPackets(
			[][]byte{immunePacket}, target.HitPoint, timestamp, r.now(),
		)
		if immunityErr != nil {
			return nil, sporenet.PlayerStatDelta{}, false,
				fmt.Errorf("enemyDamageImmunity: %w", immunityErr)
		}
		packets, statDelta, immunityErr = r.deliverHeroTargetPackets(
			peerSession, targetSession, targetSessionKey, packets, statDelta, receipt,
		)
		return packets, statDelta, true, immunityErr
	}
	if target.IsHero {
		result.Damage = targetSession.applySameGenetypeDamage(
			result.Damage, plan.Profile.DamageType,
			plan.Profile.IsDamageProfileKnown,
		)
	}
	var vulnerabilityRun *campaignNPCPhysicalVulnerabilityRun
	result.Damage, vulnerabilityRun = peerSession.preparePhysicalVulnerability(
		plan.TargetObjectID, result.Damage, plan.Profile.DamageSource,
	)
	energyOwner := energyVulnerabilityOwner(peerSession, targetSession)
	result.Damage = energyOwner.applyCampaignNPCEnergyVulnerability(
		plan.TargetObjectID, result.Damage, plan.Profile.DamageSource,
	)
	distribution := soulLinkDistribution{activeDamage: result.Damage}
	shieldPackets := [][]byte(nil)
	absorbedAmount := float32(0)
	manaShield := equipmentManaShield{}
	defer manaShield.rollbackUnaccepted(targetSession, r.logger, target.ObjectID)
	defenseReq.Damage = result.Damage
	if target.IsHero {
		result.Damage = targetSession.applyPassiveDamageReduction(
			result.Damage, plan.Profile.DamageSource, plan.SourceObjectID, r.now(),
		)
	}
	result.Damage = r.applyCrushingDreadReduction(
		*peerSession, plan.SourceObjectID, result.Damage,
		plan.Profile.DamageSource,
	)
	result.Damage = r.reduceCompanionDamage(*peerSession, target, result.Damage, defenseReq)
	if target.IsHero {
		result.Damage = combat.ReduceIncomingDamage(result.Damage, targetSession.equipmentDefense(), defenseReq)
		if result.Damage <= 0 {
			feedbackPacket, feedbackErr := defenseFeedback(damageEventSourceID, target.ObjectID, 0x40)
			if feedbackErr != nil {
				return nil, sporenet.PlayerStatDelta{}, false, fmt.Errorf("blockedFeedback: %w", feedbackErr)
			}
			blockedPackets := [][]byte{feedbackPacket}

			packets, statDelta, deliveryErr := r.deliverHeroTargetPackets(
				peerSession, targetSession, targetSessionKey, blockedPackets, sporenet.PlayerStatDelta{}, receipt,
			)
			if deliveryErr != nil {
				return nil, sporenet.PlayerStatDelta{}, false, fmt.Errorf("blockedDeliver: %w", deliveryErr)
			}
			return packets, statDelta, false, nil
		}
		var shield tcShieldAbsorption
		var shieldErr error
		if receipt != nil {
			if targetSession != peerSession {
				r.registry.storeMutationDamageMemberLocked(peerSession)
			}
			shield, shieldErr = targetSession.absorbMutationShield(result.Damage, r.now(), r.effectPool, &receipt.Shield, r.registry)
			if targetSession != peerSession {
				r.registry.refreshMutationDamageMemberLocked(peerSession)
			}
			if targetSessionKey != "" {
				r.registry.sessions[targetSessionKey] = *targetSession
			}
		} else {
			shield, shieldErr = targetSession.absorbTCShield(result.Damage, r.now(), r.effectPool)
		}
		if shieldErr != nil {
			return nil, sporenet.PlayerStatDelta{}, false,
				fmt.Errorf("enemyDamageShield: %w", shieldErr)
		}
		if receipt == nil {
			manaShield = targetSession.prepareEquipmentManaShield(shield.Damage, peerSession.zone.NPCRandom())
		} else {
			manaShield = receipt.planManaShield(*targetSession, shield.Damage, peerSession.zone.NPCRandom())
		}
		manaPacket, manaErr := manaShield.commit(targetSession)
		if manaErr != nil {
			return nil, sporenet.PlayerStatDelta{}, false, fmt.Errorf("enemyManaShield: %w", manaErr)
		}
		shield.Damage, shield.Absorbed = manaShield.damage, shield.Absorbed+manaShield.absorbed
		if manaPacket != nil {
			shieldPackets = append(shieldPackets, manaPacket)
		}
		result.Damage = shield.Damage
		absorbedAmount = shield.Absorbed
		shieldPackets = append(shieldPackets, shield.Packets...)
		if result.Damage <= 0 {
			absorbPacket, absorbErr := shieldCombatEvent(
				damageEventSourceID, target.ObjectID, 0, shield.Absorbed,
				target.HitPoint, result.IsCritical,
			)
			if absorbErr != nil {
				return nil, sporenet.PlayerStatDelta{}, false,
					fmt.Errorf("enemyDamageAbsorbMarshal: %w", absorbErr)
			}
			shieldPackets = append(shieldPackets, absorbPacket)
			packets, statDelta, hitErr := targetSession.applyCampaignDamageHitPackets(
				shieldPackets, target.HitPoint, timestamp, r.now(),
			)
			if hitErr != nil {
				return nil, sporenet.PlayerStatDelta{}, false,
					fmt.Errorf("enemyDamageShieldHit: %w", hitErr)
			}
			packets, statDelta, hitErr = r.deliverHeroTargetPackets(
				peerSession, targetSession, targetSessionKey, packets, statDelta, receipt,
			)
			manaShield.isAccepted = hitErr == nil
			return packets, statDelta, true, hitErr
		}
		preparedDistribution, distributionErr :=
			targetSession.prepareSoulLinkDamage(result.Damage)
		if distributionErr != nil {
			return nil, sporenet.PlayerStatDelta{}, false,
				fmt.Errorf("enemyDamageSoulLink: %w", distributionErr)
		}
		distribution = preparedDistribution
		result.Damage = distribution.activeDamage
	}
	owner := zonenpc.ActionOwner{
		UserID:         peerSession.binding.UserID,
		PeerGeneration: generation,
	}
	damage := zone.NPCTargetDamage{}
	isApplied := false
	var err error
	if plan.Profile.AbilityName == "CryosGeyserPassive" && plan.SourceObjectID == 0 {
		damage, isApplied, err = peerSession.zone.ApplyCryosGeyserDamage(owner, plan.InitiatorObjectID, plan.TargetObjectID, result.Damage, r.now())
	} else if plan.Profile.AbilityName == "DrainerDeathDetonate" {
		damage, isApplied, err = peerSession.zone.ApplyDrainerDeathDamage(
			owner, plan.SourceObjectID, plan.TargetObjectID, result.Damage,
		)
	} else if isDefeatedSourceAllowed {
		damage, isApplied, err = peerSession.zone.ApplyNPCReflectedTargetDamage(
			owner, plan.SourceObjectID, plan.TargetObjectID, result.Damage,
		)
	} else if plan.Profile.IsRetainedVolumeDamage &&
		(plan.Profile.AbilityName == "CitadelPlasmaBurn" || plan.Profile.AbilityName == "VentFlameCone") {
		damage, isApplied, err = peerSession.zone.ApplySceneryHazardDamage(
			owner, plan.SourceObjectID, plan.TargetObjectID, plan.Profile.AbilityName, result.Damage,
		)
	} else if plan.Profile.IsRetainedVolumeDamage && plan.Profile.AbilityName == "MutationAgent_AoE" {
		damage, isApplied, err = peerSession.zone.ApplyMutationAuraDamage(owner, receipt.EventID, plan.TargetObjectID, result.Damage, receipt.Faction, r.now())
	} else if isRetainedStatus || plan.Profile.IsRetainedVolumeDamage {
		damage, isApplied, err = peerSession.zone.ApplyNPCTargetStatusDamage(
			owner, plan.SourceObjectID, plan.TargetObjectID, result.Damage, plan.InitiatorObjectID,
		)
	} else if isAreaAttack {
		damage, isApplied, err = peerSession.zone.ApplyNPCAreaTargetDamage(
			owner, plan.SourceObjectID, plan.TargetObjectID, result.Damage,
			r.now(),
		)
	} else {
		damage, isApplied, err = peerSession.zone.ApplyNPCTargetDamage(
			owner, plan.SourceObjectID, plan.TargetObjectID, result.Damage,
			r.now(),
		)
	}
	manaShield.isAccepted = isApplied
	if receipt != nil && isApplied {
		receipt.IsCommitted = true
		receipt.Target, receipt.Plan, receipt.Result, receipt.Damage = target, plan, result, damage
		receipt.Distribution, receipt.Vulnerability = distribution, vulnerabilityRun
		receipt.ShieldPackets, receipt.Absorbed = shieldPackets, absorbedAmount
	}
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, isApplied,
			fmt.Errorf("enemyDamageCommit: %w", err)
	}
	if !isApplied {
		return nil, sporenet.PlayerStatDelta{}, false, nil
	}
	if receipt != nil {
		// The continuation resolves the recipient again. Give it the current
		// mana and retain any changes it makes to the remote recipient.
		r.retainMutationTargetSessionLocked(targetSession, targetSessionKey)
		packets, statDelta, isFinished, finishErr := r.finishEnemyDamage(peerSession, generation, timestamp, receipt)
		retainedTarget, isRetained := r.registry.sessions[targetSessionKey]
		if targetSession != nil && isRetained {
			*targetSession = retainedTarget
		}
		return packets, statDelta, isFinished, finishErr
	}
	vulnerabilityPackets, err := peerSession.commitPhysicalVulnerability(
		plan.TargetObjectID, vulnerabilityRun, r.modifierPool,
	)
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, false,
			fmt.Errorf("enemyDamageVulnerability: %w", err)
	}
	if damage.IsDefeated {
		peerSession.retirePhysicalVulnerability(
			plan.TargetObjectID, r.modifierPool,
		)
	}
	energyVulnerabilityPackets := [][]byte(nil)
	if damage.IsDefeated {
		energyVulnerabilityPackets, err =
			energyOwner.retireCampaignNPCEnergyVulnerability(
				plan.TargetObjectID, r.modifierPool,
			)
		if err != nil {
			return nil, sporenet.PlayerStatDelta{}, false,
				fmt.Errorf("enemyDamageEnergyVulnerability: %w", err)
		}
		supportPackets, supportErr := r.retireNPCSupportTargetLocked(peerSession, plan.TargetObjectID)
		if supportErr != nil {
			return nil, sporenet.PlayerStatDelta{}, false, fmt.Errorf("enemySupportRetire: %w", supportErr)
		}
		energyVulnerabilityPackets = append(energyVulnerabilityPackets, supportPackets...)
	}
	damageEventPlan := plan
	damageEventPlan.SourceObjectID = damageEventSourceID
	hitPackets, err := npcraknet.AttackHit(
		damageEventPlan, result, damage.HitPoint,
	)
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, false,
			fmt.Errorf("enemyDamageMarshal: %w", err)
	}
	if absorbedAmount > 0 {
		hitPackets, err = replaceShieldCombatEvent(
			hitPackets, damageEventSourceID, target.ObjectID,
			result.Damage, absorbedAmount, damage.HitPoint, result.IsCritical,
		)
		if err != nil {
			return nil, sporenet.PlayerStatDelta{}, false,
				fmt.Errorf("enemyDamageAbsorbReplace: %w", err)
		}
	}
	hitPackets = append(shieldPackets, hitPackets...)
	hitPackets = append(hitPackets, vulnerabilityPackets...)
	hitPackets = append(hitPackets, energyVulnerabilityPackets...)
	if !damage.IsHero {
		if damage.IsDefeated {
			trapPackets, isTrapHandled, trapErr :=
				peerSession.breakHeroTrap(plan.TargetObjectID)
			if trapErr != nil {
				return nil, sporenet.PlayerStatDelta{}, false,
					fmt.Errorf("enemyDamageTrap: %w", trapErr)
			}
			if isTrapHandled {
				return append(hitPackets, trapPackets...),
					sporenet.PlayerStatDelta{}, true, nil
			}
			deathPackets, deathErr := r.companionDefeat(
				peerSession, plan.TargetObjectID, timestamp,
			)
			if deathErr != nil {
				return nil, sporenet.PlayerStatDelta{}, false, fmt.Errorf("companionDeath: %w", deathErr)
			}
			hitPackets = append(hitPackets, deathPackets...)
		}
		return hitPackets, sporenet.PlayerStatDelta{}, true, nil
	}
	packets, statDelta, err := r.commitHeroTargetDamage(
		peerSession, targetSession, targetSessionKey, hitPackets, damage, distribution, plan.Profile, result.IsCritical, timestamp,
	)
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, false,
			fmt.Errorf("enemyDamageTransition: %w", err)
	}
	packets, statDelta, err = r.commitHeroTargetReactions(
		peerSession, targetSession, targetSessionKey, packets, statDelta,
		damage, plan, timestamp,
	)
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, false,
			fmt.Errorf("enemyDamageReaction: %w", err)
	}
	return packets, statDelta, true, nil
}

func (r campaignNPCActionRuntime) applyEnemyProjectileTeleport(
	peerSession *gameplayPeerSession,
	plan zonenpc.AttackPlan,
	target zone.NPCTarget,
	targetHitPoint float32,
	timestamp uint64,
) ([][]byte, error) {
	profile := plan.Profile
	if profile.TeleportEffectName == "" || targetHitPoint <= 0 {
		return nil, nil
	}
	if peerSession == nil || peerSession.zone == nil ||
		target.ObjectID != plan.TargetObjectID ||
		peerSession.zone.NPCRandom() == nil {
		return nil, nil
	}
	var targetSession *gameplayPeerSession
	targetSessionKey := ""
	if target.IsHero && target.UserID == peerSession.binding.UserID &&
		target.PeerGeneration == peerSession.generation &&
		peerSession.deployedObjectID == target.ObjectID {
		targetSession = peerSession
	} else if target.IsHero {
		for sessionKey, candidate := range r.registry.sessions {
			if candidate.zone != peerSession.zone ||
				candidate.binding.UserID != target.UserID ||
				candidate.generation != target.PeerGeneration ||
				candidate.deployedObjectID != target.ObjectID {
				continue
			}
			targetSessionCopy := candidate
			targetSession = &targetSessionCopy
			targetSessionKey = sessionKey
			break
		}
	}
	if target.IsHero && targetSession == nil {
		return nil, nil
	}
	var orientation raknet.Quaternion
	if target.IsHero {
		orientation = targetSession.deployedOrientation()
	} else {
		companion, isCompanionFound := peerSession.zone.Companion().Snapshot(target.ObjectID)
		if !isCompanionFound || companion.HitPoint <= 0 {
			return nil, nil
		}
		orientation = npcraknet.FacingOrientation(companion.Facing)
	}
	sourcePosition := target.Position
	footprintRadius := max(target.ActorFootprintRadius, float32(0.25))
	if target.IsHero {
		if targetSession.isOperativeCaged(r.now()) {
			return nil, nil
		}
		sourcePosition = game.Vec3(targetSession.playerPosition)
		footprintRadius = max(targetSession.deployedCampaignNavigationRadius(), float32(0.25))
	}
	destination, isFound, err := zonenavigation.ConnectedTeleportDestination(
		peerSession.zone.Navigation(), peerSession.zone.NPCRandom(),
		zonenavigation.ConnectedTeleportRequest{
			SourcePosition:  sourcePosition,
			FootprintRadius: footprintRadius,
			Radius:          profile.TeleportNormalDistance,
			MinimumDistance: profile.TeleportMinimumDistance,
			AttemptCount:    20,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("destinationSelect: %w", err)
	}
	if !isFound {
		return nil, nil
	}
	packets, err := npcraknet.RandomTeleport(plan, destination, timestamp, orientation)
	if err != nil {
		return nil, fmt.Errorf("targetProject: %w", err)
	}
	if !target.IsHero {
		err = peerSession.zone.Companion().SetPosition(target.ObjectID, destination)
		if err != nil {
			return nil, fmt.Errorf("targetCompanionMove: %w", err)
		}
		return packets, nil
	}
	previousPosition := targetSession.playerPosition
	motionSnapshot := targetSession.playerMotionSnapshot()
	err = targetSession.teleportPlayer(
		r.now(),
		raknet.Vector3{X: destination.X, Y: destination.Y, Z: destination.Z},
	)
	if err != nil {
		return nil, fmt.Errorf("targetMove: %w", err)
	}
	err = targetSession.syncZoneHeroPose()
	if err != nil {
		if targetSession.playerMotion == nil {
			targetSession.playerPosition = previousPosition
			targetSession.resetPickupContacts()
		} else {
			targetSession.restorePlayerMotion(
				motionSnapshot, targetSession.playerMotionRevision(),
			)
		}
		return nil, fmt.Errorf("targetSync: %w", err)
	}
	// RandomTeleport's authored Tick resets react_teleported after 200ms.
	// Own that continuation independently of the projectile and its shooter.
	now := r.now()
	targetSession.campaignPlayerPursuitSession().Cancel()
	targetSession.resetAbilityRelease()
	reservation, isReserved := targetSession.abilityReleaseSession().Reserve(
		now, profile.ModifierDuration,
	)
	if !isReserved {
		return nil, fmt.Errorf("teleportReserve: release unavailable")
	}
	targetSession.randomTeleport = randomTeleport{
		objectID: target.ObjectID, destination: destination, isMoved: true,
		resetAt: now.Add(profile.ModifierDuration), reservation: reservation,
	}
	if targetSession != peerSession {
		r.registry.sessions[targetSessionKey] = *targetSession
	}
	return packets, nil
}

type campaignNPCPushPullSchedule struct {
	runtime    campaignNPCActionRuntime
	packet     raknet.Packet
	sessionKey string
	generation uint64
	objectID   uint32
	timestamp  uint64
	plan       zonenpc.AttackPlan
}

const campaignNPCPullEffectDuration = 400 * time.Millisecond

type campaignNPCPullEffectSchedule struct {
	runtime        campaignNPCActionRuntime
	sessionKey     string
	generation     uint64
	sourceObjectID uint32
	run            *campaignNPCPullEffectRun
}

type campaignNPCPushPullResumeSchedule struct {
	schedule  campaignNPCPushPullSchedule
	timestamp uint64
}

func (e campaignNPCPushPullResumeSchedule) produce() ([][]byte, error) {
	return e.schedule.resumeAfterCooldown(e.timestamp)
}

func (e campaignNPCPullEffectSchedule) remove() ([][]byte, error) {
	if e.run == nil {
		return nil, nil
	}
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.campaignNPCPullEffects[e.sourceObjectID] == e.run
	if isCurrent {
		delete(peerSession.campaignNPCPullEffects, e.sourceObjectID)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	attachments, isReleased := e.run.release()
	if !isReleased {
		return nil, nil
	}
	packets, err := campaignNPCPullRemovalPackets(attachments)
	if err != nil {
		return nil, fmt.Errorf("enemyPullEffectRemove: %w", err)
	}
	return packets, nil
}

func (e campaignNPCPushPullSchedule) resume(
	timestamp uint64,
) ([][]byte, error) {
	if e.plan.ActionGeneration != 0 {
		e.runtime.registry.mutex.RLock()
		peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
		isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
			e.generation, e.objectID, e.plan.ActionGeneration,
		)
		e.runtime.registry.mutex.RUnlock()
		if !isCurrent {
			return nil, nil
		}
	}
	return e.runtime.producePushPull(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func (e campaignNPCPushPullSchedule) next() ([][]byte, error) {
	timestamp := e.timestamp + uint64(e.plan.Profile.ReleaseDelay/time.Millisecond)
	return e.runtime.produceBoundedStrafeOrIdle(
		e.packet, e.sessionKey, e.generation, e.objectID,
		e.plan.ActionGeneration, timestamp, e.plan.Profile,
		campaignNPCStrafeModeRetreat,
		e.resumeAfterCooldown,
	)
}

func (e campaignNPCPushPullSchedule) resumeAfterCooldown(
	timestamp uint64,
) ([][]byte, error) {
	if e.runtime.finishScenarioNPCManualAction(e.sessionKey, e.generation,
		e.objectID, e.plan.ActionGeneration) {
		return nil, nil
	}
	delay, isCurrent, err := e.selectedCooldownDelay(timestamp)
	if err != nil {
		return nil, fmt.Errorf("enemyPushPullCooldown: %w", err)
	}
	if !isCurrent {
		return nil, nil
	}
	if delay <= 0 {
		return e.resume(timestamp)
	}
	step := campaignNPCPushPullResumeSchedule{
		schedule: e, timestamp: timestamp + uint64(delay/time.Millisecond),
	}
	cancel, err := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{{
		Delay: delay, Produce: step.produce,
	}})
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		return nil, fmt.Errorf("enemyPushPullCooldownSchedule: %w", err)
	}
	return nil, nil
}

func (e campaignNPCPushPullSchedule) hit() ([][]byte, error) {
	runtime := e.runtime
	runtime.registry.mutex.Lock()
	current, isFound := runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && current.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.plan.ActionGeneration,
	)
	if isCurrent {
		isCurrent = current.zone.NPCs().StunRemaining(e.objectID, runtime.now()) == 0 &&
			current.zone.NPCs().SleepRemaining(e.objectID, runtime.now()) == 0 &&
			current.zone.NPCs().FearRemaining(e.objectID, runtime.now()) == 0
	}
	if !isCurrent {
		runtime.registry.mutex.Unlock()
		return nil, nil
	}
	enemy, isEnemyFound := current.zone.NPCs().NPC(e.objectID)
	if !isEnemyFound {
		runtime.registry.mutex.Unlock()
		return nil, nil
	}
	var packets [][]byte
	statDelta := sporenet.PlayerStatDelta{}
	if !e.plan.Profile.IsPull {
		if current.zone.NPCRandom() == nil {
			runtime.registry.mutex.Unlock()
			return nil, errors.New("enemy push random unavailable")
		}
		hitTimestamp := e.timestamp +
			uint64(e.plan.Profile.HitDelay/time.Millisecond)
		for _, target := range campaignLobAreaTargets(
			current.zone, current.zone.LiveNPCTargets(), enemy.Plan.Position,
			e.plan.Profile.Radius,
		) {
			currentPlan, planErr := zonenpc.PlanAreaAttackWithProfile(
				enemy, target.ObjectID, target.Position, e.plan.Profile,
			)
			if planErr != nil {
				continue
			}
			result, commitErr := zonenpc.CommitAttack(
				current.zone.NPCRandom(), currentPlan,
				enemy.EffectiveCriticalRating(), runtime.program.Critical,
			)
			if commitErr != nil {
				runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemyPushCommit: %w", commitErr)
			}
			hitPackets, targetStatDelta, isApplied, damageErr :=
				runtime.applyEnemyAreaAttackDamage(
					&current, e.generation, currentPlan, result, hitTimestamp,
				)
			if damageErr != nil {
				runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemyPushDamage: %w", damageErr)
			}
			packets = append(packets, hitPackets...)
			statDelta.PVEDamageTaken += targetStatDelta.PVEDamageTaken
			if !isApplied {
				continue
			}
			forcedPackets, forcedErr := runtime.applyEnemyForcedMovement(
				&current, currentPlan, target, hitTimestamp,
			)
			if forcedErr != nil {
				runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemyPushMovement: %w", forcedErr)
			}
			packets = append(packets, forcedPackets...)
		}
		binding := current.binding
		runtime.registry.sessions[e.sessionKey] = current
		runtime.registry.mutex.Unlock()
		err := runtime.stats.Record(context.Background(), binding, statDelta)
		if err != nil {
			return nil, fmt.Errorf("enemyPushStats: %w", err)
		}
		return packets, nil
	}
	target, isTargetFound := current.campaignNPCAttackTarget(
		e.generation, e.plan.SourceObjectID, e.plan.TargetObjectID,
	)
	if !isTargetFound || target.HitPoint <= 0 {
		runtime.registry.mutex.Unlock()
		return nil, nil
	}
	movementPlan := e.plan
	if e.plan.Profile.AbilityName == "ZelemSpecialTwo_Pull" {
		if runtime.isNPCTargetIntangibleLocked(&current, target, runtime.now()) {
			runtime.registry.mutex.Unlock()
			return nil, nil
		}
		movementPlan.SourcePosition = enemy.Plan.Position
		movementPlan.TargetPosition = target.Position
	} else {
		var planErr error
		movementPlan, planErr = zonenpc.PlanControlWithProfile(
			enemy, target.ObjectID, target.Position, e.plan.Profile, target.ActorFootprintRadius,
		)
		if planErr != nil {
			runtime.registry.mutex.Unlock()
			return nil, nil
		}
	}
	movementPlan.Profile.ForcedMovementEffectName = ""
	forcedPackets, err := runtime.applyEnemyForcedMovement(
		&current, movementPlan, target,
		e.timestamp+uint64(e.plan.Profile.HitDelay/time.Millisecond),
	)
	if err != nil {
		runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyForcedMovement: %w", err)
	}
	packets = append(packets, forcedPackets...)
	if len(forcedPackets) != 0 && runtime.effectPool != nil &&
		e.plan.Profile.ForcedMovementEffectName != "" {
		effectPackets, effectErr := runtime.startGrapplingPulsarPullEffect(
			e.packet, &current, e.sessionKey, e.generation,
			e.objectID, target.ObjectID,
			e.plan.Profile.ForcedMovementEffectName,
			campaignNPCPullEffectDuration,
		)
		if effectErr != nil {
			runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyPullEffectStart: %w", effectErr)
		}
		packets = append(packets, effectPackets...)
	}
	runtime.registry.sessions[e.sessionKey] = current
	runtime.registry.mutex.Unlock()
	return packets, nil
}

func (r campaignNPCActionRuntime) applyEnemyForcedMovement(
	peerSession *gameplayPeerSession,
	plan zonenpc.AttackPlan,
	target zone.NPCTarget,
	timestamp uint64,
) ([][]byte, error) {
	if peerSession == nil || peerSession.zone == nil || target.ObjectID == 0 ||
		target.HitPoint <= 0 {
		return nil, nil
	}
	targetSession := peerSession
	targetSessionKey := ""
	if target.IsHero && (target.UserID != peerSession.binding.UserID ||
		target.PeerGeneration != peerSession.generation ||
		peerSession.deployedObjectID != target.ObjectID) {
		targetSession = nil
		for sessionKey, candidate := range r.registry.sessions {
			if candidate.zone != peerSession.zone ||
				candidate.binding.UserID != target.UserID ||
				candidate.generation != target.PeerGeneration ||
				candidate.deployedObjectID != target.ObjectID {
				continue
			}
			targetSessionCopy := candidate
			targetSession = &targetSessionCopy
			targetSessionKey = sessionKey
			break
		}
	}
	if target.IsHero && targetSession == nil {
		return nil, nil
	}
	if !target.IsHero {
		companion, isCompanionFound :=
			peerSession.zone.Companion().Snapshot(target.ObjectID)
		if !isCompanionFound || companion.HitPoint <= 0 {
			return nil, nil
		}
	}
	now := r.now()
	if target.IsHero && (targetSession.isEnemyRootActive(now) || targetSession.isOperativeCaged(now)) {
		return nil, nil
	}
	if target.IsHero && targetSession.isForcedMovementBlocked(plan.Profile, now) {
		r.registry.queueControlImmunityLocked(peerSession, plan.SourceObjectID, target.ObjectID)
		return nil, nil
	}
	if plan.Profile.AbilityName == "Puller" && plan.Profile.ModifierName == "PullModifier" {
		packets, err := r.startPulsarTravelLocked(peerSession, targetSession, targetSessionKey, plan, target, now)
		if err != nil {
			return nil, fmt.Errorf("pulsarTravel: %w", err)
		}
		return packets, nil
	}
	jump, isNativeJump := plan.Profile.NativeForcedJump()
	if isNativeJump && target.IsHero {
		sample, sampleErr := targetSession.sampleNPCTarget(target, now)
		if sampleErr != nil {
			return nil, fmt.Errorf("jumpOrigin: %w", sampleErr)
		}
		target = sample
	}
	deltaX := target.Position.X - plan.SourcePosition.X
	deltaY := target.Position.Y - plan.SourcePosition.Y
	length := float32(math.Sqrt(float64(deltaX*deltaX + deltaY*deltaY)))
	if length == 0 {
		deltaX = 1
		length = 1
	}
	directionX := deltaX / length
	directionY := deltaY / length
	desired := target.Position
	if plan.Profile.IsPull && isNativeJump {
		source, isSourceFound := peerSession.zone.NPCs().NPC(plan.SourceObjectID)
		if !isSourceFound {
			return nil, nil
		}
		stopDistance := source.Plan.ActorFootprintRadius() + target.ActorFootprintRadius
		if length <= stopDistance {
			return nil, nil
		}
		desired.X = plan.SourcePosition.X + directionX*stopDistance
		desired.Y = plan.SourcePosition.Y + directionY*stopDistance
	} else if plan.Profile.IsPull && plan.Profile.ForcedMovementDuration > 0 {
		travelDistance := min(
			length,
			plan.Profile.ForcedMovementSpeed*
				float32(plan.Profile.ForcedMovementDuration)/float32(time.Second),
		)
		desired.X -= directionX * travelDistance
		desired.Y -= directionY * travelDistance
	} else if plan.Profile.IsPull {
		desired.X = plan.SourcePosition.X + directionX*plan.Profile.ForcedMovementStopDistance
		desired.Y = plan.SourcePosition.Y + directionY*plan.Profile.ForcedMovementStopDistance
	} else {
		desired.X += directionX * plan.Profile.ForcedMovementDistance
		desired.Y += directionY * plan.Profile.ForcedMovementDistance
	}
	destination, isFound, err := navigationClippedMovementDestination(
		peerSession.zone.Navigation(), target.Position, desired,
		max(target.ActorFootprintRadius, float32(0.25)),
	)
	if err != nil {
		return nil, fmt.Errorf("destinationSelect: %w", err)
	}
	if !isFound {
		return nil, nil
	}
	plan.TargetPosition = target.Position
	packets, err := npcraknet.ForcedMovement(plan, destination, timestamp)
	if err != nil {
		return nil, fmt.Errorf("movementProject: %w", err)
	}
	if !target.IsHero {
		if isNativeJump {
			err = r.beginCompanionForcedJump(peerSession.zone, plan, destination, timestamp, now, jump)
		} else {
			err = peerSession.zone.Companion().SetPosition(target.ObjectID, destination)
		}
		if err != nil {
			return nil, fmt.Errorf("targetCompanionMove: %w", err)
		}
		peerSession.zone.PublishNPCForcedMovement(
			zonenpc.ForcedMovementEvent{
				Plan: plan, Destination: destination, Timestamp: timestamp,
			},
			peerSession.binding.UserID, peerSession.generation,
		)
		return packets, nil
	}
	previousPosition := targetSession.playerPosition
	motionSnapshot := targetSession.playerMotionSnapshot()
	err = targetSession.teleportPlayer(
		now, raknet.Vector3(destination),
	)
	if err == nil && isNativeJump && targetSession.playerMotion != nil {
		targetSession.playerMotion.RetainForcedTravel(game.ForcedTravel{
			Origin: target.Position, Destination: destination, StartedAt: now,
			Duration: basicKnockbackTravel(plan, destination),
		})
		targetSession.playerPosition = raknet.Vector3(target.Position)
	}
	if err == nil {
		err = targetSession.syncZoneHeroPose()
	}
	if err != nil {
		if targetSession.playerMotion == nil {
			targetSession.playerPosition = previousPosition
			targetSession.resetPickupContacts()
		} else {
			targetSession.restorePlayerMotion(
				motionSnapshot, targetSession.playerMotionRevision(),
			)
		}
		return nil, fmt.Errorf("targetHeroMove: %w", err)
	}
	if targetSession != peerSession {
		r.registry.sessions[targetSessionKey] = *targetSession
	}
	peerSession.zone.PublishNPCForcedMovement(
		zonenpc.ForcedMovementEvent{
			Plan: plan, Destination: destination, Timestamp: timestamp,
		},
		peerSession.binding.UserID, peerSession.generation,
	)
	targetSession.playerMovementGoal = raknet.Vector3(destination)
	interruptedBasic := targetSession.interruptBasicForMovement()
	if interruptedBasic != nil {
		interruptedBasic.Stop()
	}
	resourcePackets, resourceErr := targetSession.forcedMovementResources()
	if resourceErr != nil {
		return nil, fmt.Errorf("forcedResources: %w", resourceErr)
	}
	packets = append(packets, resourcePackets...)
	targetSession.retainKnockbackLanding(plan, target.Position, destination, now)
	if targetSession != peerSession {
		r.registry.sessions[targetSessionKey] = *targetSession
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) producePushPull(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	resume := campaignNPCPushPullSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
	}
	isDeferred, err := r.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp, resume.resume,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyPushPullStun: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	if !isEnemyFound || enemy.IsDefeated {
		r.registry.mutex.Unlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	peerSession, err = r.pursuit.advanceTargetPoseLocked(
		peerSession, enemy.TargetObjectID,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyPushPullTargetPose: %w", err)
	}
	target, isTargetFound := peerSession.campaignNPCAttackTarget(
		generation, objectID, enemy.TargetObjectID,
	)
	if !isTargetFound {
		r.registry.mutex.Unlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	distance := campaignNPCSurfaceDistance(enemy.Plan, target.Position, target.ActorFootprintRadius)
	profile, err := zonenpc.ZelemSpecialTwoActionProfileForPlan(enemy.Plan, distance)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyPushPullProfile: %w", err)
	}
	plan, planErr := zonenpc.PlanControlWithProfile(
		enemy, target.ObjectID, target.Position, profile, target.ActorFootprintRadius,
	)
	if planErr != nil {
		decisionProfile, isProfileFound := zonenpc.ActionProfileForPlan(enemy.Plan)
		if !isProfileFound {
			r.registry.mutex.Unlock()
			return nil, nil
		}
		action, actionErr := campaignNPCActionWithProfile(
			enemy.Plan, target.ObjectID, target.Position,
			decisionProfile, target.ActorFootprintRadius,
		)
		if actionErr != nil || !action.IsPursuitNeeded {
			r.registry.mutex.Unlock()
			return nil, nil
		}
		pursuitPackets, marshalErr := npcraknet.Pursuit(action)
		if marshalErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyPushPullPursuitMarshal: %w", marshalErr)
		}
		r.registry.mutex.Unlock()
		scheduleErr := r.pursuit.schedule(
			packet, sessionKey, generation, objectID, timestamp,
			action.TargetPosition, action.Profile, resume.resume,
		)
		if scheduleErr != nil {
			r.releaseAction(sessionKey, generation, objectID)
			r.logger.Printf(
				"RakNet campaign push/pull pursuit not scheduled object=%d: %v",
				objectID, scheduleErr,
			)
		}
		return pursuitPackets, nil
	}
	if !profile.IsPull {
		damagePlan, damagePlanErr := zonenpc.PlanAttackWithProfile(
			enemy, target.ObjectID, target.Position, profile,
			target.ActorFootprintRadius,
		)
		if damagePlanErr != nil {
			r.registry.mutex.Unlock()
			return nil, nil
		}
		plan = damagePlan
	}
	startPackets, err := marshalNPCAttack(peerSession.zone.NPCs(), plan, timestamp)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyPushPullStart: %w", err)
	}
	r.registry.mutex.Unlock()
	schedule := campaignNPCPushPullSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		plan: plan,
	}
	hitProducer := raknet.ScheduledPacketProducer{
		Delay: profile.HitDelay, Produce: schedule.hit,
	}
	nextProducer := raknet.ScheduledPacketProducer{
		Delay: profile.ReleaseDelay, Produce: schedule.next,
	}
	_, scheduleErr := scheduleNPCProducers(r.registry, packet,
		[]raknet.ScheduledPacketProducer{hitProducer, nextProducer},
	)
	if scheduleErr != nil {
		return nil, fmt.Errorf("enemyPushPullSchedule: %w", scheduleErr)
	}
	return startPackets, nil
}
