package gameplay

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/sporenet"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	geometryraknet "github.com/darkspinnet/darkspin/server/zone/geometry/raknet103"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const (
	missileTempestScatterRadius = float32(6)
	missileTempestDescentHeight = float32(15)
	// MissileTempestActive's TrackProjectile normalizes (0.01, 0, -1).
	// Preserve its nonvertical descent instead of a singular world-up facing.
	missileTempestDescentSlope = float32(0.01)
)

type heroBurstSchedule struct {
	scenarioCast               *scenarioRideCast
	channel                    *rocketBarrageChannel
	runtime                    campaignAbilityCommandRuntime
	packet                     raknet.Packet
	sessionKey                 string
	generation                 uint64
	sourceObjectID             uint32
	targetObjectID             uint32
	targetPosition             raknet.Vector3
	sourcePosition             game.Vec3
	arcFacing                  raknet.Vector3
	firstProjectileObjectID    uint32
	previousProjectileObjectID uint32
	creatureIndex              uint32
	previousManaPoint          float32
	passiveKillStack           uint32
	soulSource                 borrowedSoulGrant
	creature                   game.GameplayCreature
	definition                 sim.AbilityDefinition
	authoredTravelDistance     float32
	admissionRange             float32
	plan                       zoneability.BasicPlan
	binding                    game.GameplayBinding
	run                        *abilityraknet.BurstRun
	cooldownReservation        zoneability.CooldownReservation
	payment                    *heroBurstPayment
	releaseReservation         zoneaction.ReleaseReservation
	releaseResponse            []byte
	hitCounts                  map[uint32]uint32
	shotTargetObjectIDs        map[int]uint32
	shotSourcePositions        map[int]game.Vec3
	shotTargetPositions        map[int]raknet.Vector3
	shotTravelDistances        map[int]float32
	shotGeometries             map[int]zonenpc.ProjectileGeometry
	homingFlights              map[int]*sim.ProjectileFlight
	ghostContacts              []ghostFormProjectileContacts
	startedAt                  time.Time
}

type heroBurstStep struct {
	schedule heroBurstSchedule
	index    int
	deadline time.Duration
	isLaunch bool
}

func (e heroBurstSchedule) applyLifeSteal(
	peerSession *gameplayPeerSession, damage float32,
) ([][]byte, float32, error) {
	if e.definition.LifeSteal <= 0 || damage <= 0 || peerSession.deployedObjectID != e.sourceObjectID ||
		peerSession.deployedCreatureIndex != e.creatureIndex || peerSession.deployedHitPoint() <= 0 {
		return nil, 0, nil
	}
	healing, err := game.ApplyTargetHealingReduction(
		damage*e.definition.LifeSteal, peerSession.healingTargetProfile(peerSession.deployedCreatureIndex),
	)
	if err != nil {
		return nil, 0, fmt.Errorf("lifeStealReduction: %w", err)
	}
	maximumHitPoint, _, err := peerSession.deployedResourceMaximum()
	if err != nil {
		return nil, 0, fmt.Errorf("lifeStealMaximum: %w", err)
	}
	previousHitPoint := peerSession.deployedHitPoint()
	hitPoint := min(maximumHitPoint, previousHitPoint+healing)
	healedAmount := hitPoint - previousHitPoint
	overflowPackets, err := peerSession.commitHeroHealing(peerSession.deployedCreatureIndex, previousHitPoint, hitPoint, healing)
	if err != nil {
		return nil, 0, fmt.Errorf("lifeStealCommit: %w", err)
	}
	if healedAmount <= 0 {
		return overflowPackets, 0, nil
	}
	packets, err := abilityraknet.ChannelDrainHealing(
		e.sourceObjectID, hitPoint, healedAmount,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("lifeStealMarshal: %w", err)
	}
	resourcePacket, err := peerSession.marshalCampaignCharacterResource(
		peerSession.deployedCreatureIndex,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("lifeStealResource: %w", err)
	}
	packets = append(packets, resourcePacket)
	return append(packets, overflowPackets...), healedAmount, nil
}

func (e heroBurstSchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.heroBurstAttacks[e.firstProjectileObjectID] == e.run
}

func (e heroBurstSchedule) producer(
	index int, deadline time.Duration, isLaunch bool,
) raknet.ScheduledPacketProducer {
	step := heroBurstStep{
		schedule: e, index: index, deadline: deadline,
		isLaunch: isLaunch,
	}
	return raknet.ScheduledPacketProducer{
		Delay: deadline, Produce: step.produce,
	}
}

func (e heroBurstStep) produce() ([][]byte, error) {
	if e.isLaunch {
		return e.produceLaunch()
	}
	return e.produceImpact()
}

func (e heroBurstStep) produceLaunch() ([][]byte, error) {
	schedule := e.schedule
	schedule.runtime.registry.mutex.Lock()
	peerSession, isFound := schedule.runtime.registry.sessions[schedule.sessionKey]
	if !schedule.isCurrent(peerSession, isFound) ||
		schedule.channel != nil && schedule.channel.isInterrupted ||
		schedule.payment != nil && !schedule.payment.isPaid {
		schedule.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if schedule.payment != nil && e.index == 0 {
		now := schedule.runtime.now()
		if !schedule.canPayBurst(&peerSession, now) {
			packets, err := schedule.interruptManualBurstLocked(&peerSession, now)
			schedule.runtime.registry.mutex.Unlock()
			if err != nil {
				return packets, fmt.Errorf("burstLaunchInterrupted: %w", err)
			}
			return packets, nil
		}
	}
	var presentationPackets [][]byte
	// The projectile template plays loopAnim for intermediate launches and
	// lastLoopAnim for the final launch, including Twinblaze's two shots.
	if schedule.definition.Name == "SoulRavagerSupport" ||
		schedule.definition.Name == "FireRavagerSupport" {
		animationName := schedule.definition.SecondaryAnimationName
		if e.index == len(schedule.definition.HitDelays)-1 {
			animationName = schedule.definition.OutAnimationName
		}
		animationPacket, animationErr := abilityraknet.Animation(
			schedule.sourceObjectID, animationName,
			schedule.packet.SourceTime+uint64(e.deadline/time.Millisecond),
		)
		if animationErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroBurstLoopAnimation: %w", animationErr)
		}
		presentationPackets = append(presentationPackets, animationPacket)
	}
	targetObjectID := schedule.targetObjectID
	targetPosition := schedule.targetPosition
	actorPosition := raknet.Vector3(schedule.sourcePosition)
	if schedule.definition.BurstTargeting == sim.ProjectileBurstTargetingArc {
		targetObjectID, targetPosition = schedule.planArcTarget(peerSession, e.index)
		schedule.shotTargetObjectIDs[e.index] = targetObjectID
	} else if schedule.definition.BurstTargeting == sim.ProjectileBurstTargetingRadial {
		if schedule.definition.Name == "SoulRavagerActive" {
			actorPosition = peerSession.playerPosition
		}
		if peerSession.binding.Mode == game.ModeArena {
			targetObjectID = 0
		}
		targetPosition = schedule.planTargetPosition(peerSession, e.index)
	} else if schedule.definition.BurstTargeting == sim.ProjectileBurstTargetingCursorArea {
		targetObjectID = 0
		targetPosition = schedule.planTargetPosition(peerSession, e.index)
		if schedule.definition.Name == "MissileTempestActive" {
			targetPosition = missileGroundPosition(schedule.runtime.registry.abilityNavigationLocked(peerSession), targetPosition)
			actorPosition = targetPosition
			targetPosition.X += missileTempestDescentHeight * missileTempestDescentSlope
			actorPosition.Z += missileTempestDescentHeight
		}
	}
	if schedule.definition.Name == "LightningTempest_Active" {
		selectedTargetObjectID, selectedPosition, targetErr := schedule.selectRetargetShot(peerSession)
		if targetErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("burstRetarget: %w", targetErr)
		}
		targetObjectID = selectedTargetObjectID
		schedule.shotTargetObjectIDs[e.index] = targetObjectID
		targetPosition = selectedPosition
		actorPosition = raknet.Vector3(selectedPosition)
		actorPosition.Z += 10
	}
	geometry := zonenpc.ProjectileGeometry{}
	if targetObjectID != 0 {
		enemies := schedule.runtime.registry.abilityTargetsLocked(schedule.runtime, peerSession, schedule.definition, schedule.packet.SourceTime)
		target, isTargetFound := enemies.NPC(targetObjectID)
		if isTargetFound && !target.IsDefeated && target.HitPoint > 0 {
			var geometryErr error
			geometry, _, geometryErr = abilityTargetProjectileGeometryLocked(
				schedule.runtime, peerSession, target,
			)
			if geometryErr != nil {
				schedule.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("heroBurstGeometry[%d]: %w", e.index, geometryErr)
			}
			if schedule.definition.Name == "LightningTempest_Active" {
				targetPosition = raknet.Vector3(campaignProjectileAimPosition(
					target.Plan.Position, target.Plan.NPCProfile.FootprintRadius,
					geometry,
				))
				actorPosition = targetPosition
				actorPosition.Z += 10
			}
		}
	}
	isWebbed := schedule.definition.Name == "PlasmaRandom_WebbedLightning"
	if schedule.definition.Name == fireRavagerSupportName && targetObjectID == 0 {
		targetPosition.Z = actorPosition.Z
	}
	if isWebbed {
		if targetObjectID == 0 {
			targetPosition.Z = actorPosition.Z
		} else {
			targetPosition.Z += (geometry.TargetMinimum.Z + geometry.TargetMaximum.Z) * 0.5
		}
	}
	facing := zoneability.ProjectileDirection(actorPosition, targetPosition)
	launchPosition := campaignProjectileLaunchPosition(
		game.Vec3(actorPosition), game.Vec3(targetPosition),
		peerSession.deployedCampaignActorFootprintRadius(),
	)
	if schedule.channel != nil {
		launchPosition = game.Vec3(actorPosition)
	}
	isSwept := isWebbed || schedule.definition.Name == fireRavagerSupportName
	if isSwept {
		targetObjectID = 0
	}
	if isSwept || schedule.definition.Name == "SoulRavagerActive" || (schedule.definition.Name == "SoulRavagerSupport" && targetObjectID == 0) {
		// The cursor supplies direction. Flight continues to the authored range.
		targetPosition = raknet.Vector3(game.Vec3(launchPosition).Add(
			game.Vec3(facing).Scale(schedule.definition.Distance),
		))
	}
	schedule.shotSourcePositions[e.index] = game.Vec3(actorPosition)
	if isSwept || schedule.definition.Name == "SoulRavagerActive" {
		schedule.shotSourcePositions[e.index] = launchPosition
	}
	schedule.shotTargetPositions[e.index] = targetPosition
	travelDistance := zoneability.Distance(launchPosition, game.Vec3(targetPosition))
	if isRangeScaledHeroBurst(schedule.definition.Name) {
		travelDistance = min(travelDistance, schedule.definition.Distance)
		if schedule.definition.Name == "MissileTempestActive" || schedule.definition.Name == "LightningTempest_Active" {
			// Their descent uses a fixed aim. A shorter mRange expires
			// along that same ray before reaching its original endpoint.
			delta := game.Vec3(targetPosition).Sub(launchPosition)
			distance := delta.Length()
			if travelDistance < distance {
				schedule.shotTargetPositions[e.index] = raknet.Vector3(launchPosition.Add(delta.Scale(travelDistance / distance)))
			}
		}
	}
	schedule.shotTravelDistances[e.index] = travelDistance
	schedule.shotGeometries[e.index] = geometry
	isTargetValid := targetObjectID != 0 &&
		schedule.definition.BurstTargeting != sim.ProjectileBurstTargetingRadial &&
		schedule.definition.BurstTargeting != sim.ProjectileBurstTargetingCursorArea
	err := schedule.run.PrepareLaunch(
		e.index, sim.Position(actorPosition), sim.Position(targetPosition),
		sim.Position(facing), targetObjectID, isTargetValid,
	)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstPrepare[%d]: %w", e.index, err)
	}
	if e.index+1 < len(schedule.definition.HitDelays) &&
		schedule.definition.HitDelays[e.index+1] == e.deadline {
		schedule.runtime.registry.mutex.Unlock()
		return presentationPackets, nil
	}
	packets, err := schedule.run.Advance(context.Background(), e.deadline)
	if err == nil {
		peerSession.launchScenarioBurst(schedule.scenarioCast, e.index, schedule.runtime.now())
	}
	schedule.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("heroBurstLaunch[%d]: %w", e.index, err)
	}
	schedule.runtime.logger.Printf(
		"RakNet projectile trajectory launched kind=hero-burst projectile=%d source=%d target=%d ability=%q shot=%d origin=(%.3f,%.3f,%.3f) launch=(%.3f,%.3f,%.3f) aim=(%.3f,%.3f,%.3f) travel=%.3f",
		schedule.firstProjectileObjectID+uint32(e.index),
		schedule.sourceObjectID, targetObjectID, schedule.definition.Name,
		e.index, actorPosition.X, actorPosition.Y, actorPosition.Z,
		launchPosition.X, launchPosition.Y, launchPosition.Z,
		targetPosition.X, targetPosition.Y, targetPosition.Z,
		schedule.shotTravelDistances[e.index],
	)
	return append(presentationPackets, packets...), nil
}

func (e heroBurstStep) produceImpact() ([][]byte, error) {
	schedule := e.schedule
	schedule.runtime.registry.mutex.Lock()
	peerSession, isFound := schedule.runtime.registry.sessions[schedule.sessionKey]
	if !schedule.isCurrent(peerSession, isFound) ||
		schedule.channel != nil && schedule.channel.isInterrupted && !schedule.run.IsShotLaunched(e.index) {
		schedule.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if schedule.definition.IsHoming || schedule.definition.Name == fireRavagerSupportName {
		return e.produceSweptImpactLocked(peerSession)
	}
	if schedule.definition.Name == "PlasmaRandom_WebbedLightning" {
		return e.sweepWebbedLocked(peerSession)
	}
	remaining := schedule.run.RemainingFlightDelay(e.index, schedule.runtime.now(), e.deadline)
	if remaining > abilityraknet.ProjectileCollisionTick {
		schedule.runtime.registry.mutex.Unlock()
		err := scheduleNPCProducer(schedule.runtime.registry, schedule.packet,
			min(remaining, campaignProjectileMotionPollInterval), e.produceImpact)
		if err != nil {
			return nil, fmt.Errorf("burstSlowResume: %w", err)
		}
		return nil, nil
	}
	e.deadline = max(e.deadline, schedule.run.Now())
	if schedule.definition.Name == "MissileTempestActive" || schedule.definition.Name == "SoulRavagerActive" {
		return e.produceBurstAreaImpact(peerSession)
	}
	if schedule.definition.BurstTargeting == sim.ProjectileBurstTargetingRadial ||
		schedule.definition.BurstTargeting == sim.ProjectileBurstTargetingArc ||
		schedule.definition.BurstTargeting == sim.ProjectileBurstTargetingCursorArea {
		if peerSession.binding.Mode == game.ModeArena {
			return e.produceArenaBurstImpact(peerSession)
		}
		return e.produceRadialImpact(peerSession)
	}
	if schedule.definition.Name == "LightningTempest_Active" {
		return e.produceRetargetImpact(peerSession)
	}
	enemies := schedule.runtime.registry.abilityTargetsLocked(schedule.runtime, peerSession, schedule.definition,
		schedule.packet.SourceTime+uint64(e.deadline/time.Millisecond))
	random, randomErr := schedule.runtime.registry.abilityRandomLocked(peerSession)
	if randomErr != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("burstRandom: %w", randomErr)
	}
	livePlan, planErr := zoneability.PlanBasic(zoneability.BasicCommand{
		NPCs: enemies, SourceObjectID: schedule.sourceObjectID,
		TargetObjectID: schedule.targetObjectID,
		AbilityID:      schedule.plan.AbilityID,
		SourcePosition: game.Vec3(peerSession.playerPosition),
		MaximumRange:   schedule.admissionRange,
		Definition:     schedule.definition,
		Damage:         schedule.plan.Damage,
	})
	liveNPC, isTargetFound := enemies.NPC(schedule.targetObjectID)
	isHitChanceAccepted := schedule.definition.ShotHitChance <= 0 ||
		random.Float64() <=
			float64(schedule.definition.ShotHitChance)
	if planErr != nil || !isTargetFound || !isHitChanceAccepted || liveNPC.IsIntangibleAt(schedule.runtime.now()) {
		impactPosition := schedule.planTargetPosition(peerSession, e.index)
		if schedule.definition.Name == "SoulRavagerSupport" {
			impactPosition = schedule.shotTargetPositions[e.index]
		}
		packets, err := schedule.run.ResolveCollision(
			context.Background(), e.index, e.deadline, false, false,
			0, schedule.plan.Damage.Maximum, false,
			sim.Position(impactPosition), sim.Position{X: 1},
		)
		schedule.runtime.registry.mutex.Unlock()
		if err != nil {
			return nil, fmt.Errorf("heroBurstMiss[%d]: %w", e.index, err)
		}
		return packets, nil
	}
	shotSourcePosition := schedule.shotSourcePositions[e.index]
	shotTargetPosition := schedule.shotTargetPositions[e.index]
	shotGeometry := schedule.shotGeometries[e.index]
	shotGeometry.ProjectileVolume = schedule.runtime.program.ProjectileDefinition(schedule.definition.ProjectileNoun, 0).CreatureVolumeFor(false)
	launchPosition := campaignProjectileLaunchPosition(
		shotSourcePosition, game.Vec3(shotTargetPosition),
		peerSession.deployedCampaignActorFootprintRadius(),
	)
	collision, err := zonenpc.ResolveProjectileCollision(
		launchPosition, game.Vec3(shotTargetPosition), liveNPC.Plan.Position,
		schedule.shotTravelDistances[e.index], shotGeometry,
	)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstCollision[%d]: %w", e.index, err)
	}
	contact, isBlocked, err := e.burstWorldContact(peerSession, collision.Position)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("burstWorld: %w", err)
	}
	if isBlocked {
		collision.IsDirectHit = false
		collision.Position = contact
	}
	if !collision.IsDirectHit {
		packets, resolveErr := schedule.run.ResolveCollision(
			context.Background(), e.index, e.deadline, false, false,
			0, schedule.plan.Damage.Maximum, false, collision.Position,
			sim.Position(zoneability.ProjectileDirection(
				raknet.Vector3(shotSourcePosition), shotTargetPosition,
			)),
		)
		schedule.runtime.registry.mutex.Unlock()
		if resolveErr != nil {
			return nil, fmt.Errorf("heroBurstDodge[%d]: %w", e.index, resolveErr)
		}
		schedule.runtime.logger.Printf(
			"RakNet projectile trajectory resolved kind=hero-burst projectile=%d source=%d target=%d ability=%q shot=%d outcome=miss aim=(%.3f,%.3f,%.3f) target_now=(%.3f,%.3f,%.3f) endpoint=(%.3f,%.3f,%.3f)",
			schedule.firstProjectileObjectID+uint32(e.index),
			schedule.sourceObjectID, schedule.targetObjectID,
			schedule.definition.Name, e.index, shotTargetPosition.X,
			shotTargetPosition.Y, shotTargetPosition.Z, liveNPC.Plan.Position.X,
			liveNPC.Plan.Position.Y, liveNPC.Plan.Position.Z,
			collision.Position.X, collision.Position.Y, collision.Position.Z,
		)
		return packets, nil
	}
	return e.finishTargetedImpactLocked(peerSession, enemies, livePlan, liveNPC,
		random, collision, shotSourcePosition, shotTargetPosition)
}

// The registry is held; both sampled homing flight and fixed-ray bursts commit
// through the same damage, life-steal, statistics and retirement path.
func (e heroBurstStep) finishTargetedImpactLocked(
	peerSession gameplayPeerSession, enemies zoneability.DamageTargets,
	livePlan zoneability.BasicPlan, liveNPC zonenpc.Snapshot,
	random *sim.SimulatorRandom, collision sim.ProjectileBoxCollision,
	shotSourcePosition game.Vec3, shotTargetPosition raknet.Vector3,
) ([][]byte, error) {
	schedule := e.schedule
	result, err := zoneability.CommitBasic(
		random, enemies,
		livePlan, schedule.creature, peerSession.binding.Difficulty,
		schedule.runtime.program.Critical,
	)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstCommit[%d]: %w", e.index, err)
	}
	if targets, isArena := enemies.(*arenaAbilityTargets); isArena {
		return e.finishArenaTargetedBurstLocked(peerSession, targets, liveNPC, result,
			collision.Position, sim.Position(zoneability.ProjectileDirection(raknet.Vector3(shotSourcePosition), shotTargetPosition)))
	}
	transition, err := peerSession.applyCampaignDamageTransition(result.Damage)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstTransition[%d]: %w", e.index, err)
	}
	healingPackets, healedAmount, err := schedule.applyLifeSteal(
		&peerSession, result.Damage.Damage,
	)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstLifeSteal[%d]: %w", e.index, err)
	}
	impactPosition := raknet.Vector3(collision.Position)
	facing := zoneability.ProjectileDirection(
		raknet.Vector3(shotSourcePosition), impactPosition,
	)
	packets, err := schedule.run.ResolveCollision(
		context.Background(), e.index, e.deadline, true, true,
		result.Damage.PreviousHealth, result.Damage.Damage,
		result.IsCritical, sim.Position(impactPosition), sim.Position(facing),
	)
	schedule.runtime.registry.sessions[schedule.sessionKey] = peerSession
	schedule.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("heroBurstHit[%d]: %w", e.index, err)
	}
	schedule.runtime.logger.Printf(
		"RakNet projectile trajectory resolved kind=hero-burst projectile=%d source=%d target=%d ability=%q shot=%d outcome=hit aim=(%.3f,%.3f,%.3f) target_now=(%.3f,%.3f,%.3f) contact=(%.3f,%.3f,%.3f)",
		schedule.firstProjectileObjectID+uint32(e.index),
		schedule.sourceObjectID, livePlan.TargetObjectID,
		schedule.definition.Name, e.index, shotTargetPosition.X,
		shotTargetPosition.Y, shotTargetPosition.Z, liveNPC.Plan.Position.X,
		liveNPC.Plan.Position.Y, liveNPC.Plan.Position.Z,
		impactPosition.X, impactPosition.Y, impactPosition.Z,
	)
	packets = filterProjectileCombatPackets(packets)
	timestamp := schedule.packet.SourceTime + uint64(e.deadline/time.Millisecond)
	resultPackets, err := schedule.runtime.damage.publishAreaResults(
		schedule.packet, schedule.sessionKey, schedule.generation,
		schedule.sourceObjectID, timestamp, schedule.binding,
		[]zoneability.AreaResult{{
			Snapshot: liveNPC, Damage: result.Damage,
			IsCritical: result.IsCritical, Definition: schedule.definition,
		}}, []campaignDamageTransition{transition}, nil, false,
	)
	if err != nil {
		return nil, fmt.Errorf("heroBurstPublish[%d]: %w", e.index, err)
	}
	packets = append(packets, resultPackets...)
	packets = append(packets, healingPackets...)
	if healedAmount > 0 {
		err = schedule.runtime.stats.Record(
			context.Background(), schedule.binding,
			sporenet.PlayerStatDelta{
				PVEHealing:         float64(healedAmount),
				PVEHealingReceived: float64(healedAmount),
			},
		)
		if err != nil {
			return nil, fmt.Errorf("heroBurstHealingStats[%d]: %w", e.index, err)
		}
	}
	return packets, nil
}

func (e heroBurstSchedule) selectRetargetShot(
	peerSession gameplayPeerSession,
) (uint32, raknet.Vector3, error) {
	random, err := e.runtime.registry.abilityRandomLocked(peerSession)
	if err != nil {
		return 0, raknet.Vector3{}, fmt.Errorf("retargetRandom: %w", err)
	}
	enemies := e.runtime.registry.abilityTargetsLocked(e.runtime, peerSession, e.definition, e.packet.SourceTime)
	isHit := e.definition.ShotHitChance <= 0 ||
		random.Float64() <= float64(e.definition.ShotHitChance)
	if isHit {
		targetRadius := e.authoredTravelDistance
		if targetRadius <= 0 {
			targetRadius = e.definition.Distance
		}
		candidates := make([]zonenpc.Snapshot, 0)
		for _, npc := range enemies.LiveSnapshots() {
			if npc.Faction != zonenpc.FactionNonPlayerAligned || npc.Plan.IsFixture ||
				npc.Plan.Position.Sub(e.sourcePosition).Length() >= targetRadius+npc.Plan.SpatialRadius() {
				continue
			}
			isUsed := false
			for _, objectID := range e.shotTargetObjectIDs {
				if objectID == npc.Plan.ObjectID {
					isUsed = true
					break
				}
			}
			if !isUsed {
				candidates = append(candidates, npc)
			}
		}
		if len(candidates) > 0 {
			index := 0
			// Build 103's retarget loop draws a candidate index only when
			// more than one unvisited enemy remains.
			if len(candidates) > 1 {
				index = min(len(candidates)-1, int(random.Float64()*float64(len(candidates))))
			}
			return candidates[index].Plan.ObjectID,
				raknet.Vector3(candidates[index].Plan.Position), nil
		}
	}
	angle := random.Float64() * 2 * math.Pi
	distance := 3 + random.Float64()*15
	position := game.Vec3{
		X: e.sourcePosition.X + float32(math.Cos(angle)*distance),
		Y: e.sourcePosition.Y + float32(math.Sin(angle)*distance),
		Z: e.sourcePosition.Z,
	}
	ground, isFound, err := zonenavigation.ProjectPosition(
		e.runtime.registry.abilityNavigationLocked(peerSession), position, 0)
	if err != nil {
		return 0, raknet.Vector3{}, fmt.Errorf("retargetGround: %w", err)
	}
	if isFound {
		position = ground
	}
	return 0, raknet.Vector3(position), nil
}

func (e heroBurstStep) produceRetargetImpact(member gameplayPeerSession) ([][]byte, error) {
	schedule := e.schedule
	targetObjectID := schedule.shotTargetObjectIDs[e.index]
	position := sim.Position(schedule.shotTargetPositions[e.index])
	timestamp := schedule.packet.SourceTime + uint64(e.deadline/time.Millisecond)
	enemies := schedule.runtime.registry.abilityTargetsLocked(schedule.runtime, member, schedule.definition, timestamp)
	var passthroughPacket []byte
	if targetObjectID != 0 {
		var err error
		position, passthroughPacket, err = e.retargetBurstContact(member, enemies, targetObjectID, position)
		if err != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("retargetContact: %w", err)
		}
	}

	contact, isBlocked, err := e.burstWorldContact(member, position)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("retargetWorld: %w", err)
	}
	var ghostSpeedPackets [][]byte
	if isBlocked {
		position = contact
		passthroughPacket = nil
	} else if arena, isArena := enemies.(*arenaAbilityTargets); isArena && len(passthroughPacket) != 0 {
		ghostSpeedPackets = arena.ghostSpeedPacketsLocked(targetObjectID)
	}
	// The tracking callback queries the blast even at an endpoint with no
	// creature contact. The aimed creature only helps determine the origin.
	packets, err := e.finishBurstAreaImpactLocked(member, enemies, position, sim.Position{Z: -1}, timestamp)
	if err != nil {
		return nil, fmt.Errorf("retargetBlast: %w", err)
	}
	if len(passthroughPacket) != 0 {
		packets = append(packets, passthroughPacket)
		packets = append(packets, ghostSpeedPackets...)
	}
	return packets, nil
}

func (e heroBurstStep) retargetBurstContact(member gameplayPeerSession, enemies zoneability.DamageTargets,
	targetObjectID uint32, endpoint sim.Position,
) (sim.Position, []byte, error) {
	schedule := e.schedule
	at := schedule.runtime.now()
	target, isFound := enemies.NPC(targetObjectID)
	arenaTargets, isArena := enemies.(*arenaAbilityTargets)
	if !isFound || !zoneability.IsHostileTarget(target) || target.IsIntangibleAt(at) ||
		(isArena && arenaTargets.isIntangible(targetObjectID, at)) {
		return endpoint, nil, nil
	}
	shotGeometry := schedule.shotGeometries[e.index]
	shotGeometry.ProjectileVolume = schedule.runtime.program.ProjectileDefinition(
		schedule.definition.ProjectileNoun, 0).CreatureVolumeFor(false)
	launchPosition := campaignProjectileLaunchPosition(
		schedule.shotSourcePositions[e.index], game.Vec3(endpoint), member.deployedCampaignActorFootprintRadius(),
	)
	collision, err := zonenpc.ResolveProjectileCollision(
		launchPosition, game.Vec3(endpoint), target.Plan.Position, schedule.shotTravelDistances[e.index], shotGeometry,
	)
	if err != nil {
		return sim.Position{}, nil, fmt.Errorf("retargetCollision: %w", err)
	}
	if isArena && collision.IsDirectHit && arenaTargets.isGhostFormTarget(targetObjectID) {
		packet, err := ghostFormPassthroughPacket(targetObjectID)
		if err != nil {
			return sim.Position{}, nil, fmt.Errorf("retargetGhost: %w", err)
		}
		return endpoint, packet, nil
	}
	return collision.Position, nil, nil
}

// Build 103 chunk 287 samples terrain after scatter. Keep the cursor height
// over gaps where the navigation mesh has no surface under the rocket.
func missileGroundPosition(mesh *navigation.Mesh, point raknet.Vector3) raknet.Vector3 {
	if mesh == nil {
		return point
	}
	layer, isFound := mesh.SelectDropLayer()
	if !isFound {
		return point
	}
	surface, err := mesh.Project(navigation.Vec3(point), navigation.ProjectionOptions{
		PlanLayer: layer, IsPlanar: true, MaxDistance: 0.05,
	})
	if err != nil {
		return point
	}
	point.Z = surface.Position.Z
	return point
}

func (e heroBurstSchedule) planTargetPosition(
	peerSession gameplayPeerSession, index int,
) raknet.Vector3 {
	if e.definition.BurstTargeting == sim.ProjectileBurstTargetingArc {
		_, position := e.planArcTarget(peerSession, index)
		return position
	}
	if e.definition.BurstTargeting == sim.ProjectileBurstTargetingRadial {
		angle := 2 * math.Pi * float64(index) / float64(len(e.definition.HitDelays))
		return raknet.Vector3{
			X: peerSession.playerPosition.X + float32(math.Cos(angle))*e.definition.Distance,
			Y: peerSession.playerPosition.Y + float32(math.Sin(angle))*e.definition.Distance,
			Z: peerSession.playerPosition.Z,
		}
	}
	if e.definition.BurstTargeting == sim.ProjectileBurstTargetingCursorArea {
		random, randomErr := e.runtime.registry.abilityRandomLocked(peerSession)
		if randomErr != nil {
			if e.runtime.logger != nil {
				e.runtime.logger.Printf("Projectile burst scatter unavailable: %v", randomErr)
			}
			return e.targetPosition
		}
		angle := random.Float64() * 2 * math.Pi
		scatterRadius := e.definition.Radius
		if e.definition.Name == "MissileTempestActive" {
			scatterRadius = missileTempestScatterRadius
		}
		distance := float32(random.Float64()) * scatterRadius
		return raknet.Vector3{
			X: e.targetPosition.X + float32(math.Cos(angle))*distance,
			Y: e.targetPosition.Y + float32(math.Sin(angle))*distance,
			Z: e.targetPosition.Z,
		}
	}
	enemies := e.runtime.registry.abilityTargetsLocked(e.runtime, peerSession, e.definition, e.packet.SourceTime)
	npc, isFound := enemies.NPC(e.targetObjectID)
	if isFound && !npc.IsDefeated && npc.HitPoint > 0 {
		return raknet.Vector3(npc.Plan.Position)
	}
	return e.targetPosition
}

func (e heroBurstSchedule) planArcTarget(
	peerSession gameplayPeerSession, index int,
) (uint32, raknet.Vector3) {
	shotCount := len(e.definition.HitDelays)
	centerAngle := 2 * math.Pi * float64(index) / float64(shotCount)
	halfArc := math.Pi / float64(shotCount)
	if e.definition.Name == "PlasmaRandom_WebbedLightning" {
		// Build 103 chunk 840 offsets the first arc by half a sector.
		centerAngle = math.Mod(centerAngle+halfArc+math.Atan2(float64(e.arcFacing.Y), float64(e.arcFacing.X))+2*math.Pi, 2*math.Pi)
		halfArc *= 0.9
	}
	selectedObjectID := uint32(0)
	selected := game.Vec3{}
	selectedDistance := e.definition.Distance
	isSelected := false
	enemies := e.runtime.registry.abilityTargetsLocked(e.runtime, peerSession, e.definition, e.packet.SourceTime)
	for _, npc := range enemies.LiveSnapshots() {
		if npc.Faction != zonenpc.FactionNonPlayerAligned || npc.Plan.IsFixture {
			continue
		}
		delta := npc.Plan.Position.Sub(game.Vec3(peerSession.playerPosition))
		distance := delta.Length()
		if distance > selectedDistance {
			continue
		}
		angle := math.Atan2(float64(delta.Y), float64(delta.X))
		if angle < 0 {
			angle += 2 * math.Pi
		}
		difference := math.Abs(angle - centerAngle)
		difference = min(difference, 2*math.Pi-difference)
		if difference > halfArc {
			continue
		}
		selected = npc.Plan.Position
		selectedObjectID = npc.Plan.ObjectID
		selectedDistance = distance
		isSelected = true
	}
	if isSelected {
		return selectedObjectID, raknet.Vector3(selected)
	}
	return 0, raknet.Vector3{
		X: peerSession.playerPosition.X +
			float32(math.Cos(centerAngle))*e.definition.Distance,
		Y: peerSession.playerPosition.Y +
			float32(math.Sin(centerAngle))*e.definition.Distance,
		Z: peerSession.playerPosition.Z,
	}
}

func (e heroBurstSchedule) hasSpentWebbedHit(targetObjectID uint32) bool {
	// Build 103 chunk 840 shares a one-hit budget across the entire cast.
	return e.definition.Name == "PlasmaRandom_WebbedLightning" && e.hitCounts[targetObjectID] != 0
}

// Build-103 StandardDamage (chunk 38) requests the modifier during each
// successful Webbed Lightning contact (chunk 840).
func (e heroBurstStep) webbedStatusPackets(damage zonenpc.DamageResult) [][]byte {
	schedule := e.schedule
	if schedule.definition.Name != "PlasmaRandom_WebbedLightning" ||
		schedule.definition.RootModifierID == 0 || schedule.definition.StatusDuration <= 0 ||
		damage.IsDamageImmune || damage.IsDefeated || damage.Damage <= 0 {
		return nil
	}
	timestamp := schedule.packet.SourceTime + uint64(e.deadline/time.Millisecond)
	var packets [][]byte
	var err error
	initiatorDurationIncrease := schedule.creature.PartAttribute[equipmentDebuffDurationIncrease]
	if schedule.binding.Mode == game.ModeArena {
		plan := zoneability.AreaPlan{
			SourceObjectID:                  schedule.sourceObjectID,
			AbilityID:                       schedule.plan.AbilityID,
			Definition:                      schedule.definition,
			InitiatorDebuffDurationIncrease: &initiatorDurationIncrease,
		}
		packets, err = schedule.runtime.applyArenaTargetStatus(
			schedule.sessionKey, schedule.generation, schedule.sourceObjectID,
			timestamp, plan, []uint32{damage.ObjectID},
		)
	} else {
		duration, durationErr := projectRecipientModifierDuration(schedule.definition.StatusDuration, 1<<5,
			game.GameplayCreature{}, initiatorDurationIncrease)
		if durationErr != nil {
			if schedule.runtime.logger != nil {
				schedule.runtime.logger.Printf("Webbed Lightning shock duration failed source=%d target=%d: %v",
					schedule.sourceObjectID, damage.ObjectID, durationErr)
			}
			return nil
		}
		var packet []byte
		packet, err = schedule.runtime.damage.admitNPCStun(
			schedule.packet, schedule.sessionKey, schedule.generation, schedule.sourceObjectID,
			timestamp, damage.ObjectID, schedule.definition.RootModifierID, duration,
		)
		if len(packet) != 0 {
			packets = append(packets, packet)
		}
	}
	if err != nil && schedule.runtime.logger != nil {
		schedule.runtime.logger.Printf("Webbed Lightning shock failed source=%d target=%d: %v",
			schedule.sourceObjectID, damage.ObjectID, err)
	}
	return packets
}

func (e heroBurstStep) produceRadialImpact(
	peerSession gameplayPeerSession,
) ([][]byte, error) {
	schedule := e.schedule
	impactPosition := schedule.shotTargetPositions[e.index]
	targetObjectID := schedule.shotTargetObjectIDs[e.index]
	contact, isBlocked, sweepErr := e.burstWorldContact(peerSession, sim.Position(impactPosition))
	if sweepErr != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("radialWorld: %w", sweepErr)
	}
	if isBlocked {
		impactPosition = raknet.Vector3(contact)
		targetObjectID = 0
	}
	if schedule.definition.BurstTargeting == sim.ProjectileBurstTargetingRadial {
		targetObjectID = 0
		minimumTravelDistance := schedule.definition.Distance +
			schedule.definition.Radius
		shotSourcePosition := schedule.shotSourcePositions[e.index]
		if isBlocked {
			minimumTravelDistance = game.Vec3(impactPosition).Sub(shotSourcePosition).Length()
		}
		for _, npc := range peerSession.zone.NPCs().LiveSnapshots() {
			if npc.Faction != zonenpc.FactionNonPlayerAligned ||
				npc.Plan.IsFixture || !npc.IsPublished || npc.IsDefeated ||
				npc.HitPoint <= 0 || schedule.hitCounts[npc.Plan.ObjectID] >= 4 ||
				chargeSegmentDistance(
					shotSourcePosition, game.Vec3(impactPosition), npc.Plan.Position,
				) > schedule.definition.Radius+npc.Plan.NPCProfile.FootprintRadius {
				continue
			}
			travelDistance := npc.Plan.Position.Sub(shotSourcePosition).Length()
			if travelDistance >= minimumTravelDistance {
				continue
			}
			minimumTravelDistance = travelDistance
			targetObjectID = npc.Plan.ObjectID
		}
	} else if schedule.definition.BurstTargeting != sim.ProjectileBurstTargetingArc {
		targetObjectID = 0
		minimumDistance := schedule.definition.Radius
		for _, npc := range peerSession.zone.NPCs().LiveSnapshots() {
			if npc.Faction != zonenpc.FactionNonPlayerAligned ||
				schedule.hitCounts[npc.Plan.ObjectID] >= 4 {
				continue
			}
			distance := geometryraknet.Distance(
				impactPosition, raknet.Vector3(npc.Plan.Position),
			)
			if distance > minimumDistance {
				continue
			}
			minimumDistance = distance
			targetObjectID = npc.Plan.ObjectID
		}
	}
	liveNPC, isLiveFound := peerSession.zone.NPCs().NPC(targetObjectID)
	if targetObjectID == 0 || !isLiveFound || liveNPC.IsDefeated || !liveNPC.IsPublished ||
		liveNPC.HitPoint <= 0 || schedule.hasSpentWebbedHit(targetObjectID) {
		isGroundImpact := schedule.definition.BurstTargeting ==
			sim.ProjectileBurstTargetingCursorArea ||
			schedule.definition.BurstTargeting == sim.ProjectileBurstTargetingRadial
		impactFacing := sim.Position{X: 1}
		packets, err := schedule.run.ResolveCollision(
			context.Background(), e.index, e.deadline, isGroundImpact, false, 0,
			schedule.plan.Damage.Maximum, false, sim.Position(impactPosition),
			impactFacing,
		)
		schedule.runtime.registry.mutex.Unlock()
		if err != nil {
			return nil, fmt.Errorf("heroBurstRadialMiss[%d]: %w", e.index, err)
		}
		return packets, nil
	}
	maximumRange := schedule.admissionRange
	if schedule.definition.BurstTargeting == sim.ProjectileBurstTargetingArc {
		maximumRange = schedule.definition.Distance
	} else if schedule.definition.BurstTargeting == sim.ProjectileBurstTargetingCursorArea {
		maximumRange += schedule.definition.Radius
	}
	livePlan, err := zoneability.PlanBasic(zoneability.BasicCommand{
		NPCs: peerSession.zone.NPCs(), SourceObjectID: schedule.sourceObjectID,
		TargetObjectID: targetObjectID, AbilityID: schedule.plan.AbilityID,
		SourcePosition: game.Vec3(peerSession.playerPosition),
		MaximumRange:   maximumRange, Definition: schedule.definition,
		Damage: schedule.plan.Damage,
	})
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstRadialPlan[%d]: %w", e.index, err)
	}
	result, err := zoneability.CommitBasic(
		peerSession.zone.Population().Random(), peerSession.zone.NPCs(), livePlan,
		schedule.creature, peerSession.binding.Difficulty,
		schedule.runtime.program.Critical,
	)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstRadialCommit[%d]: %w", e.index, err)
	}
	schedule.hitCounts[targetObjectID]++
	transition, err := peerSession.applyCampaignDamageTransition(result.Damage)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstRadialTransition[%d]: %w", e.index, err)
	}
	impactPosition = raknet.Vector3(liveNPC.Plan.Position)
	facing := zoneability.ProjectileDirection(peerSession.playerPosition, impactPosition)
	packets, err := schedule.run.ResolveCollision(
		context.Background(), e.index, e.deadline, true, true,
		result.Damage.PreviousHealth, result.Damage.Damage, result.IsCritical,
		sim.Position(impactPosition), sim.Position(facing),
	)
	schedule.runtime.registry.sessions[schedule.sessionKey] = peerSession
	schedule.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("heroBurstRadialHit[%d]: %w", e.index, err)
	}
	packets = filterProjectileCombatPackets(packets)
	timestamp := schedule.packet.SourceTime + uint64(e.deadline/time.Millisecond)
	resultPackets, err := schedule.runtime.damage.publishAreaResults(
		schedule.packet, schedule.sessionKey, schedule.generation,
		schedule.sourceObjectID, timestamp, schedule.binding,
		[]zoneability.AreaResult{{
			Snapshot: liveNPC, Damage: result.Damage, IsCritical: result.IsCritical,
			Definition: schedule.definition,
		}}, []campaignDamageTransition{transition}, nil, false,
	)
	if err != nil {
		return nil, fmt.Errorf("heroBurstRadialPublish[%d]: %w", e.index, err)
	}
	packets = append(packets, resultPackets...)
	return append(packets, e.webbedStatusPackets(result.Damage)...), nil
}

const webbedLightningCastDelay = 800 * time.Millisecond

func (e heroBurstSchedule) produceRelease() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if !isCurrent || e.channel != nil && e.channel.isInterrupted {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	packets, err := e.run.Advance(context.Background(), e.definition.ReleaseDelay)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstReleaseAdvance: %w", err)
	}
	if e.channel != nil && peerSession.rocketBarrage == e.channel {
		timestamp := e.packet.SourceTime + uint64(e.definition.ReleaseDelay/time.Millisecond)
		packets = append(packets, e.channel.releasePresentation(&peerSession, timestamp)...)
		peerSession.rocketBarrage = nil
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if e.definition.Name == "LightningTempest_Active" ||
		e.definition.Name == "SoulRavagerSupport" {
		resetPackets, resetErr := e.run.ResetActorAnimation(context.Background())
		if resetErr != nil {
			return nil, fmt.Errorf("heroBurstReleaseReset: %w", resetErr)
		}
		packets = append(packets, resetPackets...)
	}
	e.runtime.releaseScenarioBurst(e.sessionKey, e.scenarioCast, e.runtime.now())
	return append(packets, e.releaseResponse), nil
}

func (e heroBurstSchedule) produceFinish() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isCurrent && len(e.run.Snapshots(e.runtime.now())) > 0 {
		e.runtime.registry.mutex.Unlock()
		err := scheduleNPCProducer(e.runtime.registry, e.packet,
			campaignProjectileMotionPollInterval, e.produceFinish)
		if err != nil {
			return nil, fmt.Errorf("burstSlowFinish: %w", err)
		}
		return nil, nil
	}
	if isCurrent {
		peerSession.completeScenarioBurst(e.scenarioCast, e.runtime.now())
		delete(peerSession.heroBurstAttacks, e.firstProjectileObjectID)
		e.run.SetCancel(nil)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	e.run.Stop()
	return nil, nil
}

func (e heroBurstSchedule) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isCurrent {
		if e.channel != nil && peerSession.rocketBarrage == e.channel {
			peerSession.interruptRocketBarrage(e.runtime.now())
		}
		peerSession.failScenarioRide(e.scenarioCast, e.runtime.now(), scheduleErr.Error())
		delete(peerSession.heroBurstAttacks, e.firstProjectileObjectID)
		// Once a shot has launched, damage and object IDs may already be
		// published. A later failure cannot refund or reuse that activation.
		if !e.run.IsShotLaunched(0) {
			peerSession.restoreCampaignProjectileID(e.previousProjectileObjectID)
			if e.payment == nil {
				peerSession.abilityCooldownSession().Rollback(e.cooldownReservation)
				manaErr := peerSession.setCampaignCharacterManaPoints(e.creatureIndex, e.previousManaPoint)
				if manaErr != nil && e.runtime.logger != nil {
					e.runtime.logger.Printf("Burst rollback power source=%d: %v", e.sourceObjectID, manaErr)
				}
			}
			peerSession.abilityReleaseSession().Rollback(e.releaseReservation)
			if e.passiveKillStack != 0 && (e.payment == nil || !e.payment.isPaid) {
				peerSession.restorePassiveKill(e.creatureIndex, e.passiveKillStack, e.soulSource)
				soulPackets, soulErr := peerSession.syncSoulRavagerPresentation(e.runtime.registry)
				if soulErr == nil {
					publishErr := peerSession.publishPackets(soulPackets)
					if publishErr != nil && e.runtime.logger != nil {
						e.runtime.logger.Printf("Burst rollback presentation source=%d: %v", e.sourceObjectID, publishErr)
					}
				} else if e.runtime.logger != nil {
					e.runtime.logger.Printf("Burst rollback soul source=%d: %v", e.sourceObjectID, soulErr)
				}
			}
		}
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if isCurrent {
		e.run.Stop()
		e.runtime.logger.Printf(
			"RakNet hero projectile burst stopped after schedule failure for %s: %v",
			e.sessionKey, scheduleErr,
		)
	}
}

func (r campaignAbilityCommandRuntime) handleHeroProjectileBurst(
	request campaignCharacterAbilityRequest, peerSession gameplayPeerSession,
	creature game.GameplayCreature, definition sim.AbilityDefinition,
	activeAbilityID uint32, targetObjectID uint32, sessionKey string,
	abilityStartTime time.Time,
) ([][]byte, error) {
	if activeAbilityID == 0 {
		r.registry.mutex.Unlock()
		return request.rejectScenarioAbility("projectile burst definition unavailable")
	}
	command := request.command
	packet := request.packet
	enemies := r.registry.abilityTargetsLocked(r, peerSession, definition, packet.SourceTime)
	targetPosition := command.Ability.TargetPosition
	if !isReportedZonePosition(targetPosition) {
		targetPosition = command.Ability.CursorPosition
	}
	if definition.BurstTargeting == sim.ProjectileBurstTargetingCursorArea ||
		definition.Name == "LightningTempest_Active" ||
		(definition.BurstTargeting == sim.ProjectileBurstTargetingRadial && peerSession.binding.Mode == game.ModeArena) {
		targetObjectID = 0
	}
	if targetObjectID == 0 &&
		definition.Name != "LightningTempest_Active" &&
		definition.Name != fireRavagerSupportName &&
		definition.BurstTargeting != sim.ProjectileBurstTargetingRadial &&
		definition.BurstTargeting != sim.ProjectileBurstTargetingCursorArea {
		targetObjectID = zoneability.CursorTarget(
			enemies, command.Common.ObjectID,
			game.Vec3(command.Ability.CursorPosition),
			game.Vec3(targetPosition), definition.Radius,
		)
	}
	if definition.BurstTargeting == sim.ProjectileBurstTargetingRadial ||
		definition.BurstTargeting == sim.ProjectileBurstTargetingArc {
		targetPosition = raknet.Vector3(peerSession.playerPosition)
	}
	if targetObjectID == 0 &&
		definition.BurstTargeting != sim.ProjectileBurstTargetingRadial &&
		definition.BurstTargeting != sim.ProjectileBurstTargetingArc &&
		(!isReportedZonePosition(targetPosition) ||
			!isFiniteZonePosition(targetPosition)) {
		r.registry.mutex.Unlock()
		return request.rejectScenarioAbility("projectile burst cursor unavailable")
	}
	actorPosition := game.Vec3(peerSession.playerPosition)
	creature, definition, passiveKillStack :=
		peerSession.projectSoulRavagerBurst(creature, definition)
	authoredTravelDistance := definition.Distance
	projected, err := zoneability.ProjectTiming(creature, definition)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstTiming: %w", err)
	}
	if isRangeScaledHeroBurst(projected.Name) {
		projected.Distance *= 1 + creature.RangeIncrease
	}
	if projected.Name == "PlasmaRandom_WebbedLightning" {
		castDelay, channelErr := game.ResolveChannelDuration(definition.ReleaseDelay, creature.TimingProfile)
		if channelErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("webbedChannelTiming: %w", channelErr)
		}
		projected.ReleaseDelay = max(webbedLightningCastDelay, castDelay)
		for index := range projected.HitDelays {
			projected.HitDelays[index] = projected.ReleaseDelay
		}
	}
	if projected.Name == "MissileTempestActive" {
		// Chunk 287 uses a zero-based while loop and waits before every shot.
		projected.ShotCount, err = game.ResolveTargetedAreaTickCount(projected.ShotCount, creature.AreaDurationIncrease)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("barrageCount: %w", err)
		}
		interval, channelErr := game.ResolveChannelDuration(definition.FiringRate, creature.TimingProfile)
		if channelErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("barrageTiming: %w", channelErr)
		}
		projected.FiringRate = max(50*time.Millisecond, interval)
		projected.HitDelays = make([]time.Duration, projected.ShotCount)
		for index := range projected.HitDelays {
			projected.HitDelays[index] = time.Duration(index+1) * projected.FiringRate
		}
		projected.ReleaseDelay = time.Duration(projected.ShotCount) * projected.FiringRate
	} else if projected.IsAreaDurationScaled {
		projected.ShotCount, err = game.ResolveAreaDurationCount(
			projected.ShotCount, creature.AreaDurationIncrease,
		)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroBurstAreaDuration: %w", err)
		}
		if projected.Name != "LightningTempest_Active" {
			projected.HitDelays = make([]time.Duration, projected.ShotCount)
			for shotIndex := range projected.HitDelays {
				projected.HitDelays[shotIndex] =
					time.Duration(shotIndex) * projected.FiringRate
			}
		}
	}
	if projected.Name == "LightningTempest_Active" {
		random, randomErr := r.registry.abilityRandomLocked(peerSession)
		if randomErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("cadenceRandom: %w", randomErr)
		}
		projected.HitDelays, err = projectRetargetBurstCadence(
			random, creature, projected,
		)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroBurstCadence: %w", err)
		}
		projected.ReleaseDelay, err = zoneability.ProjectDuration(
			creature, definition, 2*time.Second,
		)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroBurstReleaseTiming: %w", err)
		}
	}
	if len(projected.HitDelays) == 0 {
		r.registry.mutex.Unlock()
		return request.rejectScenarioAbility("projectile burst definition unavailable")
	}
	damage, err := zoneability.ProjectDamage(
		creature, projected, projected.MinimumDamage, projected.MaximumDamage,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstDamage: %w", err)
	}
	plan := zoneability.BasicPlan{
		SourceObjectID: command.Common.ObjectID, TargetObjectID: targetObjectID,
		AbilityID: activeAbilityID, Definition: projected, Damage: damage,
	}
	admissionRange := heroAbilityAdmissionRange(creature, projected)
	maximumRange := admissionRange
	isPursuitRetry := peerSession.campaignPlayerPursuitSession().IsRetry(
		command.Common.ObjectID, targetObjectID, command.Ability.Index,
		command.Common.Unknown[0],
	)
	if targetObjectID != 0 {
		targetEnemy, isTargetFound := enemies.NPC(targetObjectID)
		if isTargetFound {
			// Native 103 sub_9DE710 applies both actor footprints to targeted
			// ability admission, including projectile bursts.
			maximumRange += peerSession.deployedCampaignActorFootprintRadius() +
				targetEnemy.Plan.ActorFootprintRadius()
		}
		plan, err = zoneability.PlanBasic(zoneability.BasicCommand{
			NPCs: enemies, SourceObjectID: command.Common.ObjectID,
			TargetObjectID: targetObjectID, AbilityID: activeAbilityID,
			SourcePosition: actorPosition, MaximumRange: maximumRange,
			Definition: projected, Damage: damage,
		})
		if err != nil {
			var rangeErr zoneability.TargetRangeError
			if errors.As(err, &rangeErr) && projected.IsShouldPursue && isTargetFound {
				// FireRavagerSupport authors shouldPursue; the native range
				// failure returns pursuit (3) in sub_9E0660.
				request.startTime = abilityStartTime
				pursuitPackets, isPursuitStarted, pursuitErr := r.transferPlayerAbilityPursuit(
					request, peerSession, targetEnemy, admissionRange, isPursuitRetry,
				)
				if pursuitErr != nil {
					return nil, fmt.Errorf("burstPursuit: %w", pursuitErr)
				}
				if isPursuitStarted {
					r.logger.Printf("RakNet campaign projectile burst pursuit started source=%d target=%d ability=%s", command.Common.ObjectID, targetObjectID, projected.Name)
				}
				return pursuitPackets, nil
			}
			r.registry.mutex.Unlock()
			return request.rejectScenarioAbility("projectile burst target unavailable or out of range")
		}
	} else if definition.BurstTargeting != sim.ProjectileBurstTargetingRadial &&
		definition.BurstTargeting != sim.ProjectileBurstTargetingArc &&
		zoneability.Distance(actorPosition, game.Vec3(targetPosition)) > admissionRange {
		r.registry.mutex.Unlock()
		return request.rejectScenarioAbility("projectile burst cursor out of range")
	}
	definition = projected
	definition.MinimumDamage = damage.Minimum
	definition.MaximumDamage = damage.Maximum
	manaCost, err := game.ResolveAbilityManaCost(
		definition.ManaCost, creature.DamageProfile.PrimaryAttribute,
		definition.ManaCoefficient, peerSession.isOverdriveActiveAt(abilityStartTime),
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstManaProjection: %w", err)
	}
	if peerSession.deployedManaPoint() < manaCost {
		r.registry.mutex.Unlock()
		return request.rejectScenarioAbility("power unavailable")
	}
	cooldownKey := zoneability.HeroAbilityCooldown(activeAbilityID)
	payment := newHeroBurstPayment(definition, activeAbilityID, cooldownKey, manaCost, abilityStartTime, packet.SourceTime)
	if payment != nil && !peerSession.abilityCooldownSession().IsReady(cooldownKey, abilityStartTime) {
		r.registry.mutex.Unlock()
		return request.rejectScenarioAbility("cooldown unavailable")
	}
	definition.Speed, err = zoneability.ProjectProjectileSpeed(creature, definition)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstSpeed: %w", err)
	}
	previousProjectileObjectID := peerSession.nextProjectileObjectID
	objectCount := uint32(len(definition.HitDelays))
	var ascentDelay time.Duration
	var ascentOrigins []sim.Position
	if definition.Name == "MissileTempestActive" {
		objectCount = 3*objectCount + 1
		ascentDelay = time.Duration(float64(time.Second) * rocketAscentDistance / float64(definition.Speed))
		ascentOrigins = rocketAscentOrigins(peerSession.playerPosition, command.Common.Orientation, len(definition.HitDelays))
	}
	firstProjectileObjectID, err := r.registry.reserveAbilityObjectIDsLocked(&peerSession,
		objectCount, 1000,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstObjectID: %w", err)
	}
	projectileObjectID := make([]uint32, len(definition.HitDelays))
	for index := range projectileObjectID {
		projectileObjectID[index] = firstProjectileObjectID + uint32(index)
	}
	var reticlePackets [][]byte
	var reticleDeletePacket []byte
	if definition.Name == "MissileTempestActive" {
		reticlePackets, reticleDeletePacket, err = rocketBarrageReticle(
			firstProjectileObjectID+uint32(len(projectileObjectID)), targetPosition,
		)
		if err != nil {
			peerSession.restoreCampaignProjectileID(previousProjectileObjectID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroBurstReticle: %w", err)
		}
	}
	targetNPC, isTargetFound := enemies.NPC(targetObjectID)
	targetHitPoint := float32(0)
	runTargetObjectID := command.Common.ObjectID
	projectileGeometry := zonenpc.ProjectileGeometry{}
	if isTargetFound {
		if peerSession.zone != nil && targetNPC.TargetObjectID == 0 && !targetNPC.Plan.IsFixture {
			acquired, isAcquired, acquireErr := peerSession.zone.NPCs().AcquireTarget(
				targetObjectID, command.Common.ObjectID,
			)
			if acquireErr != nil {
				peerSession.restoreCampaignProjectileID(previousProjectileObjectID)
				r.registry.mutex.Unlock()
				return request.rejectScenarioAbility(acquireErr.Error())
			}
			if isAcquired {
				targetNPC = acquired
			}
		}
		projectileGeometry, _, err = abilityTargetProjectileGeometryLocked(r, peerSession, targetNPC)
		if err != nil {
			peerSession.restoreCampaignProjectileID(previousProjectileObjectID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroBurstGeometry: %w", err)
		}
		targetPosition = raknet.Vector3(campaignProjectileAimPosition(
			targetNPC.Plan.Position, targetNPC.Plan.NPCProfile.FootprintRadius,
			projectileGeometry,
		))
		targetHitPoint = targetNPC.HitPoint
		runTargetObjectID = targetObjectID
	}
	actorFootprint := peerSession.deployedCampaignActorFootprintRadius()
	actorPosition.Z += r.heroProjectileHeight(creature.Noun, actorFootprint)
	launchPosition := campaignProjectileLaunchPosition(
		actorPosition, game.Vec3(targetPosition), actorFootprint,
	)
	travelDistance := zoneability.Distance(launchPosition, game.Vec3(targetPosition))
	if definition.Name == "LightningTempest_Active" {
		travelDistance = max(float32(0.01), 10-actorFootprint)
	} else if definition.Name == "MissileTempestActive" {
		actorFootprint = 0
		travelDistance = missileTempestDescentHeight * float32(math.Sqrt(1+float64(missileTempestDescentSlope*missileTempestDescentSlope)))
	}
	if definition.BurstTargeting == sim.ProjectileBurstTargetingRadial ||
		definition.BurstTargeting == sim.ProjectileBurstTargetingArc {
		travelDistance = definition.Distance
	}
	if definition.Name == "SoulRavagerSupport" && targetObjectID == 0 ||
		definition.Name == fireRavagerSupportName {
		travelDistance = definition.Distance
	}
	if isRangeScaledHeroBurst(definition.Name) {
		travelDistance = min(travelDistance, definition.Distance)
	}
	travelDelay := max(
		abilityraknet.ProjectileCollisionTick,
		time.Duration(float64(travelDistance)/float64(definition.Speed)*float64(time.Second)),
	)
	lastLaunch := definition.HitDelays[len(definition.HitDelays)-1]
	finishDelay := max(definition.ReleaseDelay, lastLaunch+ascentDelay+travelDelay)
	plan.Definition = definition
	facing := zoneability.ProjectileDirection(raknet.Vector3(actorPosition), targetPosition)
	if definition.BurstTargeting == sim.ProjectileBurstTargetingRadial ||
		definition.BurstTargeting == sim.ProjectileBurstTargetingArc {
		facing = raknet.Vector3{X: 1}
	}
	if definition.Name == "PlasmaRandom_WebbedLightning" {
		forward, facingErr := geometryraknet.Forward(command.Common.Orientation)
		if facingErr == nil {
			facing = forward
		}
	}
	simulationDefinition := definition
	if definition.Name == "LightningTempest_Active" {
		simulationDefinition.ReleaseDelay = finishDelay + time.Millisecond
	}
	run, immediatePackets, err := abilityraknet.NewBurstRun(abilityraknet.BurstInput{
		Ability: simulationDefinition, ActorObjectID: command.Common.ObjectID,
		FirstAscentObjectID: firstProjectileObjectID + uint32(len(projectileObjectID)) + 1,
		AscentDelay:         ascentDelay, AscentDistance: rocketAscentDistance, AscentOrigins: ascentOrigins,
		TargetObjectID: runTargetObjectID, ProjectileObjectIDs: projectileObjectID,
		ActorPosition:    sim.Position(peerSession.playerPosition),
		ProjectileHeight: max(float32(0), actorPosition.Z-peerSession.playerPosition.Z),
		TargetPosition:   sim.Position(targetPosition), ActorFacing: sim.Position(facing),
		FootprintRadius: actorFootprint,
		Damage:          definition.MaximumDamage, TargetHitPoint: targetHitPoint,
		ActorTeam: abilityActorTeam(peerSession), SourceTime: packet.SourceTime, StartedAt: abilityStartTime,
		IsHomingTargetDeferred: definition.Name == "SoulRavagerSupport",
		IsSwept:                definition.Name == fireRavagerSupportName || definition.Name == "PlasmaRandom_WebbedLightning",
		IsCooldownSuppressed:   payment != nil,
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstRun: %w", err)
	}
	// Accepted +24 owns native action occupancy through release, including
	// non-channel bursts; projectile impact timing remains independently owned.
	commitTimestamp := packet.SourceTime + uint64(definition.ReleaseDelay/time.Millisecond)
	cooldownTimestamp := packet.SourceTime
	if payment == nil {
		cooldownTimestamp += uint64(definition.Cooldown / time.Millisecond)
	}
	ackPacket, err := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
		SyncStamp: command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
		ObjectID: activeAbilityID, AbilityIndex: command.Ability.Index,
		SourceStartMilliseconds:  packet.SourceTime,
		SourceCommitMilliseconds: commitTimestamp,
		SourceEndMilliseconds:    cooldownTimestamp,
	})
	if err != nil {
		run.Stop()
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstAck: %w", err)
	}
	releaseResponse, err := abilityraknet.ReleaseResponse(
		command.Common.Unknown[0], activeAbilityID, command.Ability.Index,
		packet.SourceTime, 0, definition.ReleaseDelay,
	)
	if err != nil {
		run.Stop()
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstRelease: %w", err)
	}
	previousManaPoint := peerSession.deployedManaPoint()
	remainingManaPoint := previousManaPoint - manaCost
	admissionPackets := [][]byte{ackPacket}
	var cooldownReservation zoneability.CooldownReservation
	if payment == nil {
		manaPacket, manaErr := abilityraknet.Mana(command.Common.ObjectID, remainingManaPoint)
		if manaErr != nil {
			run.Stop()
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroBurstMana: %w", manaErr)
		}
		cooldownPacket, cooldownErr := abilityraknet.Cooldown(abilityraknet.CooldownRequest{
			ObjectID: command.Common.ObjectID, AbilityID: activeAbilityID,
			Duration: definition.Cooldown, StartTime: packet.SourceTime,
		})
		if cooldownErr != nil {
			run.Stop()
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroBurstCooldown: %w", cooldownErr)
		}
		var isCooldownReserved bool
		cooldownReservation, isCooldownReserved = peerSession.abilityCooldownSession().Reserve(cooldownKey, abilityStartTime, definition.Cooldown)
		if !isCooldownReserved {
			run.Stop()
			r.registry.mutex.Unlock()
			return request.rejectScenarioAbility("cooldown unavailable")
		}
		admissionPackets = append(admissionPackets, cooldownPacket, manaPacket)
	}
	releaseReservation, isReleaseReserved :=
		peerSession.abilityReleaseSession().Reserve(
			abilityStartTime, definition.ReleaseDelay,
		)
	if !isReleaseReserved {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		run.Stop()
		r.registry.mutex.Unlock()
		return request.rejectScenarioAbility("release unavailable")
	}
	if isPursuitRetry {
		peerSession.campaignPlayerPursuitSession().Cancel()
	}
	err = peerSession.stopPlayerMovement(abilityStartTime)
	if err == nil && payment == nil {
		err = peerSession.setDeployedManaPoints(remainingManaPoint)
	}
	if err != nil {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		run.Stop()
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstCommit: %w", err)
	}
	if peerSession.heroBurstAttacks == nil {
		peerSession.heroBurstAttacks = make(map[uint32]*abilityraknet.BurstRun)
	}
	peerSession.heroBurstAttacks[firstProjectileObjectID] = run
	generation := peerSession.generation
	creatureIndex := peerSession.deployedCreatureIndex
	soulSource := peerSession.soulGrant(r.now())
	if !peerSession.consumePassiveKill(creatureIndex, passiveKillStack) {
		delete(peerSession.heroBurstAttacks, firstProjectileObjectID)
		peerSession.restoreCampaignProjectileID(previousProjectileObjectID)
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		_ = peerSession.setCampaignCharacterManaPoints(
			creatureIndex, previousManaPoint,
		)
		run.Stop()
		r.registry.mutex.Unlock()
		return request.rejectScenarioAbility("passive soul state unavailable")
	}
	soulPackets, soulErr := peerSession.syncSoulRavagerPresentation(r.registry)
	if soulErr != nil {
		peerSession.restorePassiveKill(creatureIndex, passiveKillStack, soulSource)
		delete(peerSession.heroBurstAttacks, firstProjectileObjectID)
		peerSession.restoreCampaignProjectileID(previousProjectileObjectID)
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		_ = peerSession.setCampaignCharacterManaPoints(
			creatureIndex, previousManaPoint,
		)
		run.Stop()
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroBurstSoulPresentation: %w", soulErr)
	}
	immediatePackets = append(immediatePackets, soulPackets...)
	scenarioCast := peerSession.prepareScenarioBurst(request, activeAbilityID, abilityStartTime, targetPosition, targetObjectID, len(definition.HitDelays))
	var channel *rocketBarrageChannel
	if definition.Name == "MissileTempestActive" {
		channel = &rocketBarrageChannel{
			registry:     r.registry,
			scenarioCast: scenarioCast,
			run:          run, startedAt: abilityStartTime, sourceTime: packet.SourceTime,
			objectID: command.Common.ObjectID, releasePacket: releaseResponse,
			reticleDeletePacket: reticleDeletePacket,
		}
		peerSession.rocketBarrage = channel
	}
	binding := peerSession.binding
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	schedule := heroBurstSchedule{
		scenarioCast:  scenarioCast,
		channel:       channel,
		startedAt:     abilityStartTime,
		homingFlights: make(map[int]*sim.ProjectileFlight),
		ghostContacts: make([]ghostFormProjectileContacts, len(definition.HitDelays)),
		runtime:       r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: command.Common.ObjectID,
		targetObjectID:             targetObjectID,
		targetPosition:             targetPosition,
		sourcePosition:             actorPosition,
		arcFacing:                  facing,
		firstProjectileObjectID:    firstProjectileObjectID,
		previousProjectileObjectID: previousProjectileObjectID,
		creatureIndex:              creatureIndex, previousManaPoint: previousManaPoint,
		passiveKillStack: passiveKillStack, soulSource: soulSource,
		creature: creature, definition: definition, admissionRange: admissionRange,
		authoredTravelDistance: authoredTravelDistance,
		plan:                   plan,
		binding:                binding, run: run, cooldownReservation: cooldownReservation,
		payment:            payment,
		releaseReservation: releaseReservation, releaseResponse: releaseResponse,
		hitCounts:           make(map[uint32]uint32),
		shotTargetObjectIDs: make(map[int]uint32),
		shotSourcePositions: make(map[int]game.Vec3),
		shotTargetPositions: make(map[int]raknet.Vector3),
		shotTravelDistances: make(map[int]float32),
		shotGeometries:      make(map[int]zonenpc.ProjectileGeometry),
	}
	producers := make([]raknet.ScheduledPacketProducer, 0, len(definition.HitDelays)*2+2)
	if payment != nil {
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: payment.delay, Produce: schedule.produceManualPayment,
		})
	}
	for index, launchDelay := range definition.HitDelays {
		producers = append(producers, schedule.producer(index, launchDelay, true))
	}
	for index, launchDelay := range definition.HitDelays {
		if ascentDelay > 0 {
			step := heroBurstStep{schedule: schedule, index: index, deadline: launchDelay + ascentDelay}
			producers = append(producers, raknet.ScheduledPacketProducer{Delay: step.deadline, Produce: step.produceDescent})
		}
		impactDelay := launchDelay + ascentDelay + travelDelay
		if definition.IsHoming || definition.Name == "PlasmaRandom_WebbedLightning" ||
			definition.Name == fireRavagerSupportName {
			impactDelay = launchDelay + abilityraknet.ProjectileCollisionTick
		}
		// One sweep owns all twelve simultaneous projectiles and their shared hit limit.
		if index == 0 || definition.Name != "PlasmaRandom_WebbedLightning" {
			producers = append(producers, schedule.producer(index, impactDelay, false))
		}
	}
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay: definition.ReleaseDelay, Produce: schedule.produceRelease,
	})
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay: finishDelay, Produce: schedule.produceFinish,
	})
	sortScheduledPacketProducersByDelay(producers)
	producers = r.registry.producerGuard.scheduledProducers(sessionKey, producers)
	var cancel raknet.CancelSchedule
	if packet.ScheduleGroupResult != nil {
		cancel, err = packet.ScheduleGroupResult(producers, schedule.fail)
	} else {
		cancel, err = packet.ScheduleGroup(producers)
	}
	if err != nil {
		schedule.fail(err)
		return nil, fmt.Errorf("heroBurstSchedule: %w", err)
	}
	run.SetCancel(cancel)
	r.acceptScenarioRide(sessionKey, scenarioCast, r.now())
	r.logger.Printf(
		"RakNet hero projectile burst accepted ability=%s source=%d target=%d shots=%d",
		definition.Name, command.Common.ObjectID, targetObjectID,
		len(definition.HitDelays),
	)
	return append(append(admissionPackets, immediatePackets...), reticlePackets...), nil
}

func projectRetargetBurstCadence(
	random *sim.SimulatorRandom, creature game.GameplayCreature,
	definition sim.AbilityDefinition,
) ([]time.Duration, error) {
	if random == nil || definition.ShotCount == 0 || definition.FiringRate <= 0 {
		return nil, fmt.Errorf("invalid retarget cadence")
	}
	// Lightning Tempest waits its authored 0.1 s before the first scaled interval.
	deadline := 100 * time.Millisecond
	delays := make([]time.Duration, definition.ShotCount)
	for index := range delays {
		interval := definition.FiringRate
		if definition.FiringRateRandomness > 0 {
			interval += time.Duration(
				random.Float64() * float64(definition.FiringRateRandomness),
			)
		}
		projected, err := game.ResolveChannelDuration(interval, creature.TimingProfile)
		if err != nil {
			return nil, fmt.Errorf("retargetInterval[%d]: %w", index, err)
		}
		// Chunk 675 scales the interval before the channel-aware wait at 0xa07b34.
		if projected > 50*time.Millisecond {
			projected, err = game.ResolveChannelDuration(projected, creature.TimingProfile)
			if err != nil {
				return nil, fmt.Errorf("retargetWait[%d]: %w", index, err)
			}
		}
		deadline += max(50*time.Millisecond, projected)
		delays[index] = deadline
	}
	return delays, nil
}
