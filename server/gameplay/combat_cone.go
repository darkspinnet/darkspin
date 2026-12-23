package gameplay

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	basenavigation "github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sporenet"
	zone "github.com/darkspinnet/darkspin/server/zone"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

type campaignConeSchedule struct {
	runtime             campaignNPCActionRuntime
	packet              raknet.Packet
	sessionKey          string
	generation          uint64
	actionGeneration    uint64
	objectID            uint32
	timestamp           uint64
	nextDelay           time.Duration
	hitDelay            time.Duration
	plan                zonenpc.AttackPlan
	laserEndpoints      []game.Vec3
	laserZone           *campaignLaserZone
	twinLaserEndpointID uint32
	twinLaserSecondID   uint32
	isCorruptor         bool
	isMerak             bool
}

// The cone template applies once, waits an interval, then repeats only
// while the remaining channel time exceeds another full interval.
func (e campaignConeSchedule) diseasePulses() []raknet.ScheduledPacketProducer {
	const interval = 500 * time.Millisecond
	pulses := make([]raknet.ScheduledPacketProducer, 0, 6)
	for delay := e.plan.Profile.HitDelay; delay == e.plan.Profile.HitDelay || delay+interval < e.plan.Profile.ReleaseDelay; delay += interval {
		pulse := e
		pulse.hitDelay = delay
		pulses = append(pulses, raknet.ScheduledPacketProducer{Delay: delay, Produce: pulse.hit})
	}
	return pulses
}

func (e campaignConeSchedule) resume(timestamp uint64) ([][]byte, error) {
	return e.runtime.produceEnemyCone(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

func isCampaignConeTarget(
	source game.Vec3, facing game.Vec3, target zone.NPCTarget,
	radius float32, angle float32,
) bool {
	deltaX := target.Position.X - source.X
	deltaY := target.Position.Y - source.Y
	distance := float32(math.Hypot(float64(deltaX), float64(deltaY)))
	if distance > radius+target.ActorFootprintRadius {
		return false
	}
	if angle >= 360 {
		return true
	}
	if distance <= 0 {
		return false
	}
	facingLength := float32(math.Hypot(float64(facing.X), float64(facing.Y)))
	if facingLength <= 0 {
		return false
	}
	dot := (deltaX*facing.X + deltaY*facing.Y) / (distance * facingLength)
	minimumDot := float32(math.Cos(float64(angle) * math.Pi / 360))
	return dot >= minimumDot
}

func isCampaignLineTarget(
	source game.Vec3, endpoint game.Vec3, target zone.NPCTarget,
) bool {
	segment := endpoint.Sub(source)
	lengthSquared := segment.X*segment.X + segment.Y*segment.Y + segment.Z*segment.Z
	if lengthSquared <= 0 || target.ActorFootprintRadius < 0 {
		return false
	}
	toTarget := target.Position.Sub(source)
	projection := (toTarget.X*segment.X + toTarget.Y*segment.Y +
		toTarget.Z*segment.Z) / lengthSquared
	if projection < 0 || projection > 1 {
		return false
	}
	closest := source.Add(segment.Scale(projection))
	distance := target.Position.Sub(closest).Length()
	return distance <= target.ActorFootprintRadius
}

func isCampaignLaserPathClear(
	campaignZone *zone.Zone, source game.Vec3, target game.Vec3,
	footprintRadius float32, actors ...basenavigation.ActorNavigation,
) (bool, error) {
	if campaignZone == nil || campaignZone.Navigation() == nil {
		return true, nil
	}
	isDirect, err := zoneaction.NPCPathClear(
		campaignZone.Navigation(), source, target, footprintRadius, actors...,
	)
	if err != nil {
		return false, fmt.Errorf("laserPath: %w", err)
	}
	return isDirect, nil
}

func campaignConeDamagePercent(
	source game.Vec3, target game.Vec3, radius float32,
	minimumDamagePercent float32,
) float32 {
	if radius <= 0 || minimumDamagePercent <= 0 || minimumDamagePercent >= 1 {
		return 1
	}
	deltaX := target.X - source.X
	deltaY := target.Y - source.Y
	distance := float32(math.Hypot(float64(deltaX), float64(deltaY)))
	distancePercent := min(distance/radius, 1)
	return minimumDamagePercent +
		(1-minimumDamagePercent)*(1-distancePercent)
}

func (e campaignConeSchedule) hit() ([][]byte, error) {
	if e.plan.Profile.AbilityName == "ChainLightningBolt" {
		packets, err := e.hitMerakChain()
		if err != nil {
			return packets, fmt.Errorf("merakChain: %w", err)
		}
		return packets, nil
	}
	if e.laserZone != nil {
		return e.startPersistentLaserZone()
	}
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isOrcusGroundSlam := e.plan.Profile.AbilityName == "VerdanthBoss_GroundSlam"
	isOrcusDisease := e.plan.Profile.AbilityName == "VerdanthBossDiseaseCone"
	isPolarisPush := e.plan.Profile.AbilityName == "ZelemBossPush"
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.actionGeneration) &&
		peerSession.isCampaignNPCActionActiveAt(e.generation, e.objectID, e.runtime.now())
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	source, isSourceFound := peerSession.zone.NPCs().NPC(e.objectID)
	if isSourceFound && isPolarisPush {
		peerSession.payPolarisCooldown(e.objectID, e.plan.Profile.AbilityName,
			e.timestamp, e.plan.Profile.Cooldown)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	primary, isPrimaryFound := peerSession.campaignNPCAttackTarget(
		e.generation, e.plan.SourceObjectID, e.plan.TargetObjectID,
	)
	if !isSourceFound || !isOrcusGroundSlam && !isOrcusDisease && !isPolarisPush && (!isPrimaryFound || primary.HitPoint <= 0) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	isTwinLaser := e.plan.Profile.AbilityName == "TwinLaser"
	if isTwinLaser && e.hitDelay == e.plan.Profile.HitDelay {
		maximumDistance := e.plan.Profile.Range + source.Plan.NPCProfile.FootprintRadius +
			primary.FootprintRadius
		isInRange := primary.Position.Sub(source.Plan.Position).Length() <= maximumDistance
		isPathClear, pathErr := isCampaignLaserPathClear(
			peerSession.zone, source.Plan.Position, primary.Position,
			source.NavigationRadius(), source.Navigation,
		)
		if pathErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyConeLaserPath: %w", pathErr)
		}
		if !isInRange || !isPathClear {
			cleanupPackets, cleanupErr := e.laserZone.finish()
			e.runtime.registry.mutex.Unlock()
			if cleanupErr != nil {
				return nil, fmt.Errorf("laserCancel: %w", cleanupErr)
			}
			e.runtime.releaseActionGeneration(
				e.sessionKey, e.generation, e.objectID, e.actionGeneration,
			)
			hitDelay := e.plan.Profile.HitDelay
			if e.hitDelay > 0 {
				hitDelay = e.hitDelay
			}
			if e.isCorruptor {
				// Retire the dodged beam and resume the boss's cooldown-aware
				// selector. Re-entering the cone producer after releasing its
				// action owner leaves the boss permanently inactive.
				nextPackets, nextErr := e.runtime.restartCorruptorAction(
					e.packet, e.sessionKey, e.generation, source,
					e.timestamp+uint64(hitDelay/time.Millisecond), source.SecondAggroGeneration(), peerSession.zone,
				)
				if nextErr != nil {
					return nil, fmt.Errorf("laserRestart: %w", nextErr)
				}
				return append(cleanupPackets, nextPackets...), nil
			}
			if zonenpc.ArcturusRank(source.Plan.NounName) > 0 {
				// The cancelled cast released its owner. Start a new generation so
				// the next attack runs and the old laser callbacks remain retired.
				nextPackets, nextErr := e.runtime.scheduleFirstActions(
					e.packet, e.sessionKey, e.generation, []zonenpc.SpawnPlan{source.Plan},
					e.timestamp+uint64(hitDelay/time.Millisecond),
				)
				if nextErr != nil {
					return nil, fmt.Errorf("bossLaserRestart: %w", nextErr)
				}
				return append(cleanupPackets, nextPackets...), nil
			}
			resumePackets, err := e.resume(
				e.timestamp + uint64(hitDelay/time.Millisecond),
			)
			if err != nil {
				return cleanupPackets, fmt.Errorf("enemyConeLaserResume: %w", err)
			}
			if !isTwinLaser || e.hitDelay <= e.plan.Profile.HitDelay {
				return append(cleanupPackets, resumePackets...), nil
			}
			endPackets, err := npcraknet.TwinLaserEnd(
				e.plan, e.twinLaserEndpointID,
				e.timestamp+uint64(hitDelay/time.Millisecond),
			)
			if err != nil {
				return nil, fmt.Errorf("enemyConeTwinLaserCancel: %w", err)
			}
			return append(endPackets, resumePackets...), nil
		}
	}
	if peerSession.zone.NPCRandom() == nil {
		e.runtime.registry.mutex.Unlock()
		return nil, errors.New("enemy cone random unavailable")
	}
	facing := game.Vec3{
		X: primary.Position.X - source.Plan.Position.X,
		Y: primary.Position.Y - source.Plan.Position.Y,
	}
	packets := make([][]byte, 0)
	isLightningBeam := e.plan.Profile.AbilityName == "CryosBasicLightningRanged"
	isMaserBeam := e.plan.Profile.AbilityName == "ScaldronBasicMaser_Shot"
	if isOrcusDisease {
		facing = source.Facing
	}
	if isOrcusGroundSlam {
		areaPacket, err := npcraknet.PositionedEffect(
			"ver_boss_thorn_barrage_physical_spikes.ServerEventDef",
			source.Plan.Position,
		)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyConeOrcusArea: %w", err)
		}
		packets = append(packets, areaPacket)
	}
	if isLightningBeam {
		beamPacket, err := npcraknet.BeamEffect(e.plan)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyConeBeam: %w", err)
		}
		packets = append(packets, beamPacket)
	}
	if isTwinLaser {
		beamPlan := e.plan
		endpoints := e.twinLaserEndpoints()
		e.laserEndpoints = endpoints[:]
		if e.hitDelay == e.plan.Profile.HitDelay {
			beamPackets, err := npcraknet.TwinLaserPairStart(
				beamPlan, [2]uint32{e.twinLaserEndpointID, e.twinLaserSecondID}, endpoints,
				e.timestamp+uint64(e.hitDelay/time.Millisecond),
			)
			if err != nil {
				e.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemyConeTwinLaserStart: %w", err)
			}
			packets = append(packets, beamPackets...)
			if peerSession.campaignTwinLaserEndpointIDs == nil {
				peerSession.campaignTwinLaserEndpointIDs = make(map[uint32]uint32)
			}
			peerSession.campaignTwinLaserEndpointIDs[e.objectID] = e.twinLaserEndpointID
		}
	}
	maserEndpoint := primary.Position
	if isMaserBeam {
		length := float32(math.Hypot(float64(facing.X), float64(facing.Y)))
		if length > 0 {
			maserEndpoint = source.Plan.Position.Add(game.Vec3{
				X: facing.X / length * e.plan.Profile.ProjectileDistance,
				Y: facing.Y / length * e.plan.Profile.ProjectileDistance,
			})
		}
		beamPacket, err := npcraknet.MaserBeamEffect(
			e.plan, maserEndpoint,
		)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyConeMaserBeam: %w", err)
		}
		packets = append(packets, beamPacket)
	}
	poisonPlans := make([]zonenpc.AttackPlan, 0)
	timedModifierPlans := make([]zonenpc.AttackPlan, 0)
	statDelta := sporenet.PlayerStatDelta{}
	targets := peerSession.zone.LiveNPCTargets()
	var pushArc polarisPushArc
	if isPolarisPush {
		pushArc = newPolarisPushArc(source, e.plan.Profile)
		at := e.runtime.now()
		var sampleErr error
		targets, sampleErr = e.runtime.registry.sampleNPCTargetsLocked(peerSession.zone, targets, at)
		if sampleErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("polarisPushTargetSample: %w", sampleErr)
		}
		for index, target := range targets {
			if target.IsHero {
				continue
			}
			companion, isCompanionFound := peerSession.zone.Companion().Snapshot(target.ObjectID)
			if isCompanionFound {
				targets[index].Position = companion.PositionAt(at)
			}
		}
	}
	if e.plan.Profile.MaximumTargetCount > 0 {
		for index, target := range targets {
			if target.ObjectID != primary.ObjectID {
				continue
			}
			targets[0], targets[index] = targets[index], targets[0]
			break
		}
	}
	selectedTargetCount := uint32(0)
	areaOrigin := source.Plan.Position
	if isOrcusGroundSlam {
		// The point-blank template samples its damage origin at cast time.
		areaOrigin = e.plan.SourcePosition
	}
	for _, target := range targets {
		if e.plan.Profile.MaximumTargetCount > 0 &&
			selectedTargetCount >= e.plan.Profile.MaximumTargetCount {
			break
		}
		var isTargeted bool
		if isPolarisPush {
			isTargeted = pushArc.contains(target, peerSession.zone.NPCTargetSpatialRadius(target))
		} else {
			isTargeted = isCampaignConeTarget(
				areaOrigin, facing, target,
				e.plan.Profile.Radius, e.plan.Profile.Angle,
			)
		}
		if (e.plan.Profile.AbilityName == "NomadBioSpecialTwoSwipe" ||
			e.plan.Profile.AbilityName == "NocturnaSpecialMunchMelee") &&
			target.ObjectID == primary.ObjectID {
			// Build 103 chunks 702 and 167 inherit the primary melee hit;
			// their secondary arc must not shorten the primary attack range.
			// Reuse melee range validation, including both actor footprints.
			primaryPlan, controlErr := zonenpc.PlanControlWithProfile(
				source, target.ObjectID, target.Position, e.plan.Profile,
				target.ActorFootprintRadius,
			)
			if controlErr != nil && !errors.Is(controlErr, zonenpc.ErrControlTargetOutOfRange) {
				e.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemySwipePrimary: %w", controlErr)
			}
			isTargeted = controlErr == nil && primaryPlan.TargetObjectID == target.ObjectID
		}
		if isTwinLaser {
			isTargeted = false
			for index, endpoint := range e.laserEndpoints {
				if isCampaignLineTarget(e.twinLaserOrigin(source, index), endpoint, target) {
					isClear, pathErr := isCampaignLaserPathClear(peerSession.zone, source.Plan.Position, target.Position, max(source.NavigationRadius(), float32(0.1)), source.Navigation)
					if pathErr != nil {
						e.runtime.registry.mutex.Unlock()
						return packets, fmt.Errorf("twinLaserHitPath: %w", pathErr)
					}
					if !isClear {
						continue
					}
					isTargeted = true
					break
				}
			}
		} else if isLightningBeam {
			isTargeted = isCampaignLineTarget(
				source.Plan.Position, primary.Position, target,
			)
		} else if isMaserBeam {
			isTargeted = isCampaignLineTarget(
				source.Plan.Position, maserEndpoint, target,
			)
		}
		if !isTargeted {
			continue
		}
		// Build-103 Twin Laser checks Incorporeal before damage or impact effects.
		if isTwinLaser && e.runtime.isGhostFormTarget(&peerSession, target) {
			continue
		}
		if isOrcusDisease {
			selectedTargetCount++
			poisonPlans = append(poisonPlans, zonenpc.AttackPlan{
				SourceObjectID: e.objectID, TargetObjectID: target.ObjectID,
				SourcePosition: source.Plan.Position, TargetPosition: target.Position,
				Profile: e.plan.Profile,
			})
			continue
		}
		plan, err := zonenpc.PlanAreaAttackWithProfile(
			source, target.ObjectID, target.Position, e.plan.Profile,
		)
		if err != nil {
			continue
		}
		selectedTargetCount++
		var damagePercent float32
		if isPolarisPush {
			damagePercent = pushArc.damagePercent(target.Position, e.plan.Profile.MinimumDamagePercent)
		} else {
			damagePercent = campaignConeDamagePercent(
				source.Plan.Position, target.Position, e.plan.Profile.Radius,
				e.plan.Profile.MinimumDamagePercent,
			)
		}
		plan.Profile.MinimumDamage *= damagePercent
		plan.Profile.MaximumDamage *= damagePercent
		if plan.Profile.ImpactEffectName != "" {
			impactPackets, marshalErr := npcraknet.AttackImpact(plan)
			if marshalErr != nil {
				e.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemyConeImpact: %w", marshalErr)
			}
			packets = append(packets, impactPackets)
		}
		result, err := zonenpc.CommitAttack(
			peerSession.zone.NPCRandom(), plan,
			source.EffectiveCriticalRating(), e.runtime.program.Critical,
		)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyConeCommit: %w", err)
		}
		hitDelay := e.plan.Profile.HitDelay
		if e.hitDelay > 0 {
			hitDelay = e.hitDelay
		}
		hitPackets, targetStatDelta, isApplied, err :=
			e.runtime.applyEnemyAreaAttackDamage(
				&peerSession, e.generation, plan, result,
				e.timestamp+uint64(hitDelay/time.Millisecond),
			)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyConeDamage: %w", err)
		}
		packets = append(packets, hitPackets...)
		statDelta.PVEDamageTaken += targetStatDelta.PVEDamageTaken
		if isApplied && plan.Profile.ModifierName != "" &&
			plan.Profile.ModifierDuration > 0 && plan.Profile.MovementSpeedBuff < 0 {
			timedModifierPlans = append(timedModifierPlans, plan)
		}
		if isApplied && (plan.Profile.ModifierName == "Poison" || plan.Profile.ModifierName == "PoisonNovaModifier") &&
			plan.Profile.ModifierChance > 0 {
			liveTarget, isLiveTargetFound := peerSession.campaignNPCTarget(
				e.generation, target.ObjectID,
			)
			isPoisonEligible := isLiveTargetFound && liveTarget.HitPoint > 0 &&
				liveTarget.HitPoint < target.HitPoint
			if isPoisonEligible {
				draw := peerSession.zone.NPCRandom().Float64() * 100
				if draw < float64(plan.Profile.ModifierChance) {
					poisonPlans = append(poisonPlans, plan)
				}
			}
		}
		if plan.Profile.ForcedMovementDistance > 0 &&
			peerSession.deployedHitPoint() > 0 {
			forcedPackets, forcedErr := e.runtime.applyEnemyForcedMovement(
				&peerSession, plan, target,
				e.timestamp+uint64(e.plan.Profile.HitDelay/time.Millisecond),
			)
			if forcedErr != nil {
				e.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemyConeKnockback: %w", forcedErr)
			}
			packets = append(packets, forcedPackets...)
		}
	}
	binding := peerSession.binding
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	err := e.runtime.stats.Record(context.Background(), binding, statDelta)
	if err != nil {
		return nil, fmt.Errorf("enemyConeStats: %w", err)
	}
	for _, plan := range poisonPlans {
		hitDelay := max(e.hitDelay, e.plan.Profile.HitDelay)
		modifierPackets, modifierErr := e.runtime.applyCampaignNPCPoison(
			e.packet, e.sessionKey, e.generation, plan,
			e.timestamp+uint64(hitDelay/time.Millisecond),
		)
		if modifierErr != nil {
			return nil, fmt.Errorf("enemyConePoison: %w", modifierErr)
		}
		packets = append(packets, modifierPackets...)
	}
	for _, plan := range timedModifierPlans {
		modifierPackets, modifierErr := e.runtime.applyCampaignNPCTimedModifier(
			e.packet, e.sessionKey, e.generation, plan,
			e.timestamp+uint64(e.plan.Profile.HitDelay/time.Millisecond),
		)
		if modifierErr != nil {
			return nil, fmt.Errorf("enemyConeModifier: %w", modifierErr)
		}
		packets = append(packets, modifierPackets...)
	}
	return packets, nil
}

func (e campaignConeSchedule) finish() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation
	isSourceCurrent := isCurrent &&
		peerSession.campaignTwinLaserEndpointIDs[e.objectID] == e.twinLaserEndpointID
	if isSourceCurrent {
		delete(peerSession.campaignTwinLaserEndpointIDs, e.objectID)
	}
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	packets, err := npcraknet.TwinLaserSweepCleanup(
		e.plan, e.twinLaserEndpointID,
		e.timestamp+uint64(e.nextDelay/time.Millisecond), isSourceCurrent,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyConeTwinLaserEnd: %w", err)
	}
	if e.twinLaserSecondID != 0 {
		secondPackets, secondErr := npcraknet.TwinLaserCleanup(e.plan, e.twinLaserSecondID,
			e.timestamp+uint64(e.nextDelay/time.Millisecond), false)
		if secondErr != nil {
			return packets, fmt.Errorf("laserSecondCleanup: %w", secondErr)
		}
		packets = append(packets, secondPackets...)
	}
	return packets, nil
}

func (e campaignConeSchedule) releaseCryosBossChain() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	packets, err := npcraknet.CryosBossChainEnd(e.plan)
	if err != nil {
		return nil, fmt.Errorf("enemyConeCryosChainEnd: %w", err)
	}
	return packets, nil
}

func (e campaignConeSchedule) next() ([][]byte, error) {
	timestamp := e.timestamp + uint64(e.nextDelay/time.Millisecond)
	if e.laserZone != nil {
		e.runtime.registry.mutex.RLock()
		member, isFound := e.runtime.registry.sessions[e.sessionKey]
		isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.actionGeneration)
		e.runtime.registry.mutex.RUnlock()
		if !isCurrent {
			return nil, nil
		}
	}
	if e.runtime.finishScenarioNPCManualAction(e.sessionKey, e.generation,
		e.objectID, e.actionGeneration) {
		return nil, nil
	}
	additionalPackets, isAdditionalHandled, additionalErr := e.runtime.produceAdditionalKitAction(e.packet, e.sessionKey, e.generation, e.objectID, timestamp)
	if additionalErr != nil {
		return nil, fmt.Errorf("additionalConeNext: %w", additionalErr)
	}
	if isAdditionalHandled {
		return additionalPackets, nil
	}
	if e.laserZone != nil {
		packets, err := e.resume(timestamp)
		if err != nil {
			return nil, fmt.Errorf("laserNext: %w", err)
		}
		return packets, nil
	}
	if e.isCorruptor {
		step := campaignNPCFirstActionStep{
			runtime: e.runtime, packet: e.packet, sessionKey: e.sessionKey,
			generation: e.generation, objectID: e.objectID,
			actionGeneration: e.actionGeneration, timestamp: timestamp,
		}
		return step.produce()
	}
	if e.plan.Profile.AbilityName == "VerdanthBossDiseaseCone" ||
		e.plan.Profile.AbilityName == "VerdanthBoss_GroundSlam" {
		return e.runtime.produceDronePunch(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
		)
	}
	if e.plan.Profile.AbilityName == "ZelemBossPush" {
		return e.runtime.producePolarisPhaseTransition(
			e.packet, e.sessionKey, e.generation, e.objectID, e.actionGeneration, timestamp,
		)
	}
	if e.plan.Profile.AbilityName == "NomadBioSpecialTwoSwipe" {
		step := campaignNPCFirstActionStep{
			runtime: e.runtime, packet: e.packet, sessionKey: e.sessionKey,
			generation: e.generation, objectID: e.objectID, timestamp: timestamp,
			actionGeneration: e.actionGeneration,
		}
		return step.produce()
	}
	return e.resume(timestamp)
}

func (r campaignNPCActionRuntime) produceEnemyCone(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	return r.produceEnemyConeAttack(packet, sessionKey, generation, objectID, timestamp, 0)
}

func (r campaignNPCActionRuntime) produceEnemyConeAttack(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64, polarisTargetID uint32,
) ([][]byte, error) {
	launchPackets, isLaunchHandled, launchErr := r.produceArcturusLaunch(packet, sessionKey, generation, objectID, timestamp)
	if launchErr != nil {
		return nil, fmt.Errorf("enemyConeArcturus: %w", launchErr)
	}
	if isLaunchHandled {
		return launchPackets, nil
	}
	stormPackets, isStormHandled, stormErr := r.produceMerakStorm(packet, sessionKey, generation, objectID, timestamp)
	if stormErr != nil {
		return nil, fmt.Errorf("enemyStorm: %w", stormErr)
	}
	if isStormHandled {
		return stormPackets, nil
	}
	phasePackets, isPhaseHandled, phaseErr := r.produceCitadelSpecialFour(
		packet, sessionKey, generation, objectID, timestamp,
	)
	if phaseErr != nil {
		return nil, fmt.Errorf("enemyConeCitadelSpecialFour: %w", phaseErr)
	}
	if isPhaseHandled {
		return phasePackets, nil
	}
	resume := campaignConeSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
	}
	isDeferred, err := r.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp, resume.resume,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyConeStun: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	cleansePackets, isCleanseSelected, err := r.produceScaldronBasicMaserCleanse(
		packet, sessionKey, generation, objectID, timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyConeCleanse: %w", err)
	}
	if isCleanseSelected {
		return cleansePackets, nil
	}
	consumePackets, isConsumeHandled, err := r.produceCarrionConsume(
		packet, sessionKey, generation, objectID, timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyConeConsume: %w", err)
	}
	if isConsumeHandled {
		return consumePackets, nil
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	if isEnemyFound && isMerakPrioritySource(enemy) {
		r.registry.mutex.RUnlock()
		packets, merakErr := r.produceMerakPriority(packet, sessionKey, generation, enemy, timestamp)
		if merakErr != nil {
			r.releaseActionGeneration(sessionKey, generation, objectID, enemy.ActionGeneration)
			return nil, fmt.Errorf("enemyConeMerak: %w", merakErr)
		}
		return packets, nil
	}
	if isEnemyFound && polarisTargetID != 0 {
		enemy.TargetObjectID = polarisTargetID
	}
	target, isTargetFound := peerSession.campaignNPCAttackTarget(generation, objectID, enemy.TargetObjectID)
	if isTargetFound {
		// Commands retain their start pose until the next owner update. Cone
		// admission must use current motion before deciding to attack or pursue.
		sampledTarget, sampleErr := r.registry.sampleNPCTargetLocked(peerSession.zone, target, r.now())
		if sampleErr != nil {
			r.registry.mutex.RUnlock()
			return nil, fmt.Errorf("coneTargetSample: %w", sampleErr)
		}
		target = sampledTarget
	}
	profile, isProfileFound := campaignNPCActionProfile(
		enemy.Plan, target.Position, target.ActorFootprintRadius,
	)
	if profile.AbilityName == "SawBladeShot" && r.now().Before(enemy.ArcturusSawReadyAt) {
		profile, isProfileFound = zonenpc.ActionProfileForPlan(enemy.Plan)
	}
	if profile.AbilityName == "NomadBioSpecialTwoJumpAttack" && r.now().Before(enemy.NomadLeapReadyAt) {
		profile, isProfileFound = zonenpc.ActionProfileForPlan(enemy.Plan)
	}
	nextDelay := profile.Cooldown
	if profile.AbilityName == "ZelemBossPush" {
		nextDelay = max(profile.HitDelay, profile.ReleaseDelay)
	}
	if profile.AbilityName == "StagnantNova" {
		nextDelay = max(nextDelay, profile.ReleaseDelay)
	}
	laserHold := time.Duration(0)
	if profile.AbilityName == "CitadelSpecialThree_LaserZone" && isEnemyFound && isTargetFound &&
		target.Position.Sub(enemy.Plan.Position).Length() > campaignLaserHoldRange {
		laserHold = r.registry.laserHoldUntilLocked(peerSession, objectID).Sub(r.now())
	}
	r.registry.mutex.RUnlock()
	if !isEnemyFound || !isTargetFound || !isProfileFound {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	if profile.AbilityName == "ZelemBossPush" && polarisTargetID == 0 {
		return r.producePolarisPhaseTransition(packet, sessionKey, generation, objectID, enemy.ActionGeneration, timestamp)
	}
	resume.actionGeneration = enemy.ActionGeneration
	if laserHold > 0 {
		delay := min(laserHold, 300*time.Millisecond)
		resume.timestamp += uint64(delay / time.Millisecond)
		err := scheduleNPCProducer(r.registry, packet, delay, resume.retryLaserGambit)
		if err != nil {
			r.releaseActionGeneration(sessionKey, generation, objectID, enemy.ActionGeneration)
			return nil, fmt.Errorf("laserHoldSchedule: %w", err)
		}
		return nil, nil
	}
	_, resume.isCorruptor = zonenpc.ScaldronBossMeleeProfile(
		enemy.Plan.NounName, profile,
	)
	if resume.isCorruptor {
		nextDelay = max(profile.HitDelay, profile.ReleaseDelay)
	}
	if profile.AbilityName == "CryosBasicLightningRanged" &&
		target.Position.Sub(enemy.Plan.Position).Length() < profile.MinimumRange {
		fizzlePacket, fizzleErr := npcraknet.AnimationState(
			objectID, profile.EndAnimationName, timestamp,
		)
		if fizzleErr != nil {
			return nil, fmt.Errorf("enemyConeFizzleMarshal: %w", fizzleErr)
		}
		const fizzleDelay = 2300 * time.Millisecond
		step := campaignElectronBursterFleeStep{
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, objectID: objectID,
			timestamp: timestamp + uint64(fizzleDelay/time.Millisecond),
		}
		cancel, scheduleErr := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{{
			Delay: fizzleDelay, Produce: step.produce,
		}})
		if scheduleErr == nil && cancel == nil {
			scheduleErr = errors.New("nil cancellation")
		}
		if scheduleErr != nil {
			return nil, fmt.Errorf("enemyConeFizzleSchedule: %w", scheduleErr)
		}
		return [][]byte{fizzlePacket}, nil
	}
	if profile.Family == zonenpc.ActionLeap &&
		profile.AbilityName == "NomadBioSpecialTwoJumpAttack" {
		return r.produceEnemyLeap(
			packet, sessionKey, generation, objectID, timestamp,
		)
	}
	if profile.Family == zonenpc.ActionMelee &&
		profile.AbilityName == "CryosBossMelee" {
		return r.produceEnemyMelee(
			packet, sessionKey, generation, objectID, timestamp,
		)
	}
	if profile.AbilityName == "SawBladeShot" {
		return r.produceZelemShot(packet, sessionKey, generation, objectID, timestamp)
	}
	if profile.Family != zonenpc.ActionCone {
		return nil, nil
	}
	isLaserZone := profile.AbilityName == "CitadelSpecialThree_LaserZone"
	if isLaserZone {
		isPathClear, pathErr := isCampaignLaserPathClear(
			peerSession.zone, enemy.Plan.Position, target.Position,
			enemy.NavigationRadius(), enemy.Navigation,
		)
		if pathErr != nil {
			return nil, fmt.Errorf("enemyConeLaserAdmission: %w", pathErr)
		}
		if !isPathClear {
			profile.Range = 1
		}
	}
	if profile.AbilityName == "TwinLaser" && zonenpc.ArcturusRank(enemy.Plan.NounName) > 0 {
		// Chunk 565: one-second wind-up, 0.1 seconds of hold per metre,
		// then 1.9 seconds of end animation (including the 0.5-second sweep).
		holdDuration := time.Duration(float64(target.Position.Sub(enemy.Plan.Position).Length()) * 0.1 * float64(time.Second))
		profile.ReleaseDelay = profile.HitDelay + holdDuration + 1900*time.Millisecond
		profile.Cooldown = profile.ReleaseDelay
		nextDelay = profile.ReleaseDelay
	}
	var plan zonenpc.AttackPlan
	if profile.AbilityName == "VerdanthBossDiseaseCone" {
		// The breath applies disease without a direct damage hit.
		plan, err = zonenpc.PlanControlWithProfile(
			enemy, target.ObjectID, target.Position, profile, target.ActorFootprintRadius,
		)
	} else {
		plan, err = zonenpc.PlanAttackWithProfile(
			enemy, target.ObjectID, target.Position, profile, target.ActorFootprintRadius,
		)
	}
	if err != nil {
		action, actionErr := campaignNPCActionWithProfile(
			enemy.Plan, target.ObjectID, target.Position, profile,
			target.ActorFootprintRadius,
		)
		if actionErr != nil {
			return nil, fmt.Errorf("conePursuit: %w", actionErr)
		}
		if !action.IsPursuitNeeded {
			return nil, fmt.Errorf("coneAttack: %w", err)
		}
		packets, marshalErr := npcraknet.Pursuit(action)
		if marshalErr != nil {
			return nil, fmt.Errorf("enemyConePursuitMarshal: %w", marshalErr)
		}
		scheduleErr := r.pursuit.scheduleTarget(
			packet, sessionKey, generation, objectID, polarisTargetID, timestamp,
			action.TargetPosition, action.Profile, resume.resume,
		)
		if scheduleErr != nil {
			return nil, fmt.Errorf("enemyConePursuitSchedule: %w", scheduleErr)
		}
		return packets, nil
	}
	var startPackets [][]byte
	if isLaserZone {
		startPackets, err = r.startLaserWindup(sessionKey, generation, plan)
	} else {
		startPackets, err = r.startNPCAttack(sessionKey, generation, plan, timestamp)
	}
	if err != nil {
		return nil, fmt.Errorf("enemyConeStart: %w", err)
	}
	if isLaserZone && len(startPackets) == 0 {
		return nil, nil
	}
	resume.plan = plan
	resume.nextDelay = nextDelay
	if profile.AbilityName == "TwinLaser" {
		endpointObjectID, reserveErr := peerSession.reserveCampaignProjectileIDs(2, 2000)
		if reserveErr != nil {
			return nil, fmt.Errorf("enemyConeTwinLaserEndpoint: %w", reserveErr)
		}
		resume.twinLaserEndpointID = endpointObjectID
		resume.twinLaserSecondID = endpointObjectID + 1
	}
	if isLaserZone {
		resume.laserZone = &campaignLaserZone{}
	}
	producers := []raknet.ScheduledPacketProducer{
		{Delay: profile.HitDelay, Produce: resume.hit},
		{Delay: nextDelay, Produce: resume.next},
	}
	if profile.AbilityName == "VerdanthBossDiseaseCone" {
		producers = append(resume.diseasePulses(), producers[1])
	}
	if profile.AbilityName == "TwinLaser" {
		producers = producers[:0]
		_, sweepDuration := resume.twinLaserSweep()
		holdDuration := time.Duration(
			float64(plan.TargetPosition.Sub(plan.SourcePosition).Length()) *
				0.1 * float64(time.Second),
		)
		channelDuration := holdDuration + sweepDuration
		phaseDurations := []time.Duration{channelDuration}
		if resume.isCorruptor && holdDuration > 0 {
			// The Corruptor starts a fresh damage timer for the inward sweep.
			phaseDurations = []time.Duration{holdDuration, sweepDuration}
		}
		phaseStart := profile.HitDelay
		for _, phaseDuration := range phaseDurations {
			phaseEnd := phaseStart + phaseDuration
			for delay := phaseStart; delay < phaseEnd; delay += profile.TickDuration {
				pulse := resume
				pulse.hitDelay = delay
				producers = append(producers, raknet.ScheduledPacketProducer{
					Delay: delay, Produce: pulse.hit,
				})
			}
			phaseStart = phaseEnd
		}
		finishDelay := profile.HitDelay + channelDuration
		if resume.isCorruptor {
			nextDelay = finishDelay + 900*time.Millisecond
			resume.nextDelay = nextDelay
		}
		endAnimation := resume
		endAnimation.hitDelay = finishDelay - sweepDuration
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: endAnimation.hitDelay, Produce: endAnimation.endTwinLaserAnimation,
		})
		for delay := profile.HitDelay + 50*time.Millisecond; delay < finishDelay; delay += 50 * time.Millisecond {
			movement := resume
			movement.hitDelay = delay
			producers = append(producers, raknet.ScheduledPacketProducer{Delay: delay, Produce: movement.moveTwinLaser})
		}
		finish := resume
		finish.nextDelay = finishDelay
		producers = append(producers,
			raknet.ScheduledPacketProducer{Delay: finishDelay, Produce: finish.finish},
			raknet.ScheduledPacketProducer{Delay: nextDelay, Produce: resume.next},
		)
	}
	if profile.AbilityName == "StagnantNovaAbove" {
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: profile.ReleaseDelay, Produce: resume.endStagnantNovaAbove,
		})
	}
	sortScheduledPacketProducersByDelay(producers)
	cancel, err := scheduleNPCProducers(r.registry, packet, producers)
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		if isLaserZone {
			r.releaseActionGeneration(sessionKey, generation, objectID, enemy.ActionGeneration)
		}
		return nil, fmt.Errorf("enemyConeSchedule: %w", err)
	}
	return startPackets, nil
}
