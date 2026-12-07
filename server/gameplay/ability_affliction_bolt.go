package gameplay

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	geometryraknet "github.com/darkspinnet/darkspin/server/zone/geometry/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const afflictionBoltScanInterval = 100 * time.Millisecond
const afflictionBoltRetargetRange = 20
const afflictionBoltTurnRate = 6

func isAfflictionBoltReplacementInRange(plan zonenpc.SpawnPlan, projectilePosition, ownerPosition game.Vec3,
	ownerFootprintRadius float32,
) bool {
	// The projectile searches the native noun spheres. The separate owner
	// leash is GetObjectDistance, which measures the gap between footprints.
	return zonegeometry.ContainsSphereStrict(plan.Position, projectilePosition, afflictionBoltRetargetRange+plan.SpatialRadius()) &&
		campaignNPCSurfaceDistance(plan, ownerPosition, ownerFootprintRadius) < afflictionBoltRetargetRange
}

func (e campaignAbilityCommandRuntime) afflictionBoltCenter(nounID uint32, scale float32) (float32, error) {
	footprint, isFound := e.program.NavigationFootprintsByNoun[nounID]
	if !isFound {
		return 0, fmt.Errorf("afflictionNoun[%d]: center unavailable", nounID)
	}
	if scale <= 0 || math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) {
		return 0, errors.New("invalid affliction center scale")
	}
	// Build 103 9D6D40/9D9290 uses Global ObjectExtents for preset classes,
	// otherwise noun MaximumZ, then multiplies by the live object scale/2.
	height := footprint.Maximum.Z
	if footprint.SizeClass != 0 {
		if footprint.SizeClass > 17 || footprint.Extents.Z <= 0 {
			return 0, fmt.Errorf("afflictionClass[%d]: center unavailable", footprint.SizeClass)
		}
		height = footprint.Extents.Z
	}
	center := height * scale * 0.5
	if math.IsNaN(float64(center)) || math.IsInf(float64(center), 0) {
		return 0, errors.New("nonfinite affliction center")
	}
	return center, nil
}

func afflictionBoltLaunchAim(position raknet.Vector3, footprint float32, orientation raknet.Quaternion) (raknet.Vector3, error) {
	facing, err := geometryraknet.Forward(orientation)
	if err != nil {
		return raknet.Vector3{}, fmt.Errorf("launchFacing: %w", err)
	}
	distance := max(float32(1), footprint*2)
	return raknet.Vector3(game.Vec3(position).Add(game.Vec3(facing).Scale(distance))), nil
}

func afflictionBoltLaunchPose(center game.Vec3, footprint float32, facing raknet.Vector3,
	orientation raknet.Quaternion, offset game.Vec3,
) (*sim.ProjectileLaunchPose, error) {
	if offset == (game.Vec3{}) {
		return nil, nil
	}
	rotatedOffset, err := geometryraknet.RotateVector(orientation, offset)
	if err != nil {
		return nil, fmt.Errorf("afflictionRotateOffset: %w", err)
	}
	// The shared projectile template chooses its heading before applying the
	// rotated muzzle offset and retains that heading for flight.
	origin := center.Add(game.Vec3(facing).Scale(footprint)).Add(rotatedOffset)
	return &sim.ProjectileLaunchPose{Position: sim.Position(origin), Direction: sim.Position(facing)}, nil
}

type heroAfflictionBoltContact struct {
	targetID   uint32
	instanceID uint32
	expiresAt  time.Time
	deadline   time.Duration
}

type heroAfflictionBoltStep struct {
	schedule  heroProjectileStatusSchedule
	deadline  time.Duration
	targetID  uint32
	expiresAt time.Time
}

func (e heroAfflictionBoltStep) scan() ([][]byte, error) {
	e.schedule.runtime.registry.mutex.Lock()
	peerSession, isFound := e.schedule.runtime.registry.sessions[e.schedule.sessionKey]
	if !e.schedule.isCurrent(peerSession, isFound) {
		e.schedule.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	now := e.schedule.runtime.now()
	ownerPosition := game.Vec3(peerSession.playerPosition)
	isOwnerAlive := peerSession.deployedObjectID == e.schedule.sourceObjectID && peerSession.deployedHitPoint() > 0
	if isOwnerAlive && peerSession.playerMotion != nil {
		position, err := peerSession.playerMotion.SamplePosition(now)
		if err != nil {
			e.schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("afflictionOwner: %w", err)
		}
		ownerPosition = game.Vec3(position)
	}
	snapshot := e.schedule.run.projectile.Snapshot(now)
	if !snapshot.IsActive {
		e.schedule.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	projectilePosition := game.Vec3(snapshot.Position)
	ownerFootprintRadius := peerSession.deployedCampaignActorFootprintRadius()
	// Hero and projectile creation both publish object scale 1; noun graphics
	// scale is separate. Validate center inputs before any curse side effects.
	projectileCenter, err := e.schedule.runtime.afflictionBoltCenter(
		util.HashID(e.schedule.definition.ProjectileNoun), 1,
	)
	if err != nil {
		e.schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileCenter: %w", err)
	}
	ownerCenter := float32(0)
	if isOwnerAlive {
		ownerCenter, err = e.schedule.runtime.afflictionBoltCenter(e.schedule.creature.Noun, 1)
		if err != nil {
			e.schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("ownerCenter: %w", err)
		}
	}
	liveNPCs := peerSession.zone.NPCs().LiveSnapshots()
	centers := make(map[uint32]float32, len(liveNPCs))
	for _, candidate := range liveNPCs {
		objectID := candidate.Plan.ObjectID
		if candidate.Plan.IsFixture || !candidate.IsPublished || candidate.IsDefeated ||
			candidate.HitPoint <= 0 || candidate.Faction != zonenpc.FactionNonPlayerAligned ||
			e.schedule.run.HasSplash(objectID) || peerSession.zone.NPCs().IsStealthed(objectID) ||
			peerSession.zone.NPCs().CurseRemaining(objectID, now) > 0 {
			continue
		}
		if objectID != snapshot.TargetObjectID && (!isOwnerAlive ||
			!isAfflictionBoltReplacementInRange(candidate.Plan, projectilePosition, ownerPosition, ownerFootprintRadius)) {
			// Distant unrelated nouns cannot become this scan's replacement.
			// Swept curse contacts retain their separate contact geometry.
			continue
		}
		center, centerErr := e.schedule.runtime.afflictionBoltCenter(
			util.HashID(candidate.Plan.NounName), candidate.Plan.RuntimeObjectScale(),
		)
		if centerErr != nil {
			e.schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("targetCenter[%d]: %w", objectID, centerErr)
		}
		centers[objectID] = center
	}
	previousPosition, currentPosition := e.schedule.run.advanceScanPosition(projectilePosition)
	contacts := make([]heroAfflictionBoltContact, 0)
	for _, candidate := range liveNPCs {
		objectID := candidate.Plan.ObjectID
		contactPosition := candidate.Plan.Position
		contactPosition.Z += candidate.Plan.NPCProfile.FootprintRadius
		if candidate.Plan.IsFixture || !candidate.IsPublished || candidate.IsDefeated ||
			candidate.HitPoint <= 0 ||
			candidate.Faction != zonenpc.FactionNonPlayerAligned ||
			e.schedule.run.HasSplash(objectID) ||
			peerSession.zone.NPCs().IsStealthed(objectID) ||
			peerSession.zone.NPCs().CurseRemaining(objectID, now) > 0 ||
			!zonegeometry.SegmentIntersectsSphere(
				previousPosition, currentPosition, contactPosition,
				e.schedule.definition.Radius,
			) {
			continue
		}
		expiresAt := now.Add(e.schedule.definition.StatusDuration)
		err := peerSession.zone.NPCs().ApplyCurse(objectID, expiresAt)
		if err != nil {
			e.schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("afflictionCurse[%d]: %w", objectID, err)
		}
		instanceID, err := e.schedule.runtime.modifierPool.Allocate()
		if err != nil {
			peerSession.zone.NPCs().ClearCurse(objectID, expiresAt)
			e.schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("afflictionModifier[%d]: %w", objectID, err)
		}
		if !e.schedule.run.ApplySplash(objectID, instanceID, expiresAt) {
			peerSession.zone.NPCs().ClearCurse(objectID, expiresAt)
			_ = e.schedule.runtime.modifierPool.Release(instanceID)
			continue
		}
		contacts = append(contacts, heroAfflictionBoltContact{
			targetID: objectID, instanceID: instanceID, expiresAt: expiresAt,
			deadline: e.deadline,
		})
	}
	retarget := zonenpc.Snapshot{}
	retargetDistance := float32(0)
	for _, candidate := range liveNPCs {
		objectID := candidate.Plan.ObjectID
		_, isAimCenterFound := centers[objectID]
		if candidate.Plan.IsFixture || !candidate.IsPublished || candidate.IsDefeated ||
			candidate.HitPoint <= 0 ||
			candidate.Faction != zonenpc.FactionNonPlayerAligned ||
			!isAimCenterFound ||
			e.schedule.run.HasSplash(objectID) ||
			peerSession.zone.NPCs().IsStealthed(objectID) ||
			peerSession.zone.NPCs().CurseRemaining(objectID, now) > 0 {
			continue
		}
		// Build 103 keeps following a still-valid target. The owner leash
		// applies when looking for a replacement.
		if objectID == snapshot.TargetObjectID {
			retarget = candidate
			break
		}
		distance := candidate.Plan.Position.Sub(projectilePosition).LengthSquared()
		if retarget.Plan.ObjectID != 0 && distance >= retargetDistance {
			continue
		}
		retarget = candidate
		retargetDistance = distance
	}
	e.schedule.runtime.registry.sessions[e.schedule.sessionKey] = peerSession
	e.schedule.runtime.registry.mutex.Unlock()

	targetID := retarget.Plan.ObjectID
	targetPosition := sim.Position(retarget.Plan.Position)
	if targetID != 0 {
		targetPosition.Z += centers[targetID] - projectileCenter
	}
	if targetID == 0 && isOwnerAlive {
		targetID = e.schedule.sourceObjectID
		targetPosition = sim.Position(ownerPosition)
		targetPosition.Z += ownerCenter - projectileCenter
	}
	packets, err := e.schedule.run.projectile.RetargetAffliction(now, targetID, targetPosition, afflictionBoltTurnRate)
	if err != nil {
		return nil, fmt.Errorf("afflictionRetarget: %w", err)
	}
	if len(packets) != 0 && targetID != snapshot.TargetObjectID && e.schedule.runtime.logger != nil {
		e.schedule.runtime.logger.Printf(
			"RakNet Affliction Bolt target changed event_unix_nano=%d projectile=%d old_target=%d new_target=%d target=(%.3f,%.3f,%.3f) owner=(%.3f,%.3f,%.3f) is_owner_alive=%t",
			now.UnixNano(), e.schedule.projectileObjectID, snapshot.TargetObjectID, targetID,
			targetPosition.X, targetPosition.Y, targetPosition.Z,
			ownerPosition.X, ownerPosition.Y, ownerPosition.Z, isOwnerAlive,
		)
	}
	for index, contact := range contacts {
		packet, err := raknet.MarshalApplication(raknet.ModifierCreatedMessage{
			TargetID:     contact.targetID,
			ModifierGUID: e.schedule.definition.RootModifierID,
			InstanceID:   contact.instanceID,
			DurationMilliseconds: uint32(
				e.schedule.definition.StatusDuration.Milliseconds(),
			),
			StackCount: 1,
			StartMilliseconds: e.schedule.packet.SourceTime +
				uint64(e.deadline/time.Millisecond),
			NPCAffixAssetID: 0,
		})
		if err != nil {
			return nil, fmt.Errorf("afflictionModifierMarshal[%d]: %w", index, err)
		}
		packets = append(packets, packet)
		err = e.schedule.scheduleAfflictionContact(contact)
		if err != nil {
			return nil, fmt.Errorf("afflictionContactSchedule[%d]: %w", index, err)
		}
	}
	return packets, nil
}

func (e heroProjectileStatusSchedule) scheduleAfflictionContact(
	contact heroAfflictionBoltContact,
) error {
	producers := make([]raknet.ScheduledPacketProducer, 0, len(e.definition.HitDelays)+1)
	for _, tickDelay := range e.definition.HitDelays {
		step := heroAfflictionBoltStep{
			schedule: e, deadline: contact.deadline + tickDelay,
			targetID: contact.targetID, expiresAt: contact.expiresAt,
		}
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: tickDelay, Produce: step.tick,
		})
	}
	expiry := heroAfflictionBoltStep{
		schedule: e, deadline: contact.deadline + e.definition.StatusDuration,
		targetID: contact.targetID, expiresAt: contact.expiresAt,
	}
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay: e.definition.StatusDuration, Produce: expiry.expire,
	})
	producers = e.runtime.registry.producerGuard.scheduledProducers(
		e.sessionKey, producers,
	)
	_, err := e.packet.ScheduleProducers(producers)
	if err != nil {
		deleted := e.run.RemoveSplash(contact.targetID, contact.expiresAt)
		if deleted.instanceID == 0 {
			return fmt.Errorf("contactSchedule: %w", err)
		}
		return fmt.Errorf("contactScheduleRollback: %w", err)
	}
	return nil
}

func (e heroAfflictionBoltStep) tick() ([][]byte, error) {
	e.schedule.runtime.registry.mutex.Lock()
	peerSession, isFound := e.schedule.runtime.registry.sessions[e.schedule.sessionKey]
	if !e.schedule.isCurrent(peerSession, isFound) ||
		!e.schedule.run.HasSplash(e.targetID) {
		e.schedule.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	target, isTargetFound := peerSession.zone.NPCs().NPC(e.targetID)
	if !isTargetFound || target.IsDefeated || target.HitPoint <= 0 {
		e.schedule.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	definition := e.schedule.definition
	definition.MinimumDamage = definition.MinimumDamagePerTick
	definition.MaximumDamage = definition.MaximumDamagePerTick
	plan := zoneability.AreaPlan{
		SourceObjectID: e.schedule.sourceObjectID,
		AbilityID:      e.schedule.projectileObjectID,
		Definition:     definition, Damage: e.schedule.damage,
		Center: target.Plan.Position, Target: []zonenpc.Snapshot{target},
	}
	results, err := zoneability.CommitArea(
		peerSession.zone.Population().Random(), peerSession.zone.NPCs(), plan,
		e.schedule.creature, peerSession.binding.Difficulty,
		e.schedule.runtime.program.Critical,
	)
	if err != nil {
		e.schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("afflictionDamage: %w", err)
	}
	e.schedule.run.AdvanceSplashTick(e.targetID)
	transitions := make([]campaignDamageTransition, 0, len(results))
	for index, result := range results {
		transition, transitionErr := peerSession.applyCampaignDamageTransition(
			result.Damage,
		)
		if transitionErr != nil {
			e.schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("afflictionTransition[%d]: %w", index, transitionErr)
		}
		transitions = append(transitions, transition)
	}
	e.schedule.runtime.registry.sessions[e.schedule.sessionKey] = peerSession
	e.schedule.runtime.registry.mutex.Unlock()
	packets, err := e.schedule.runtime.damage.publishAreaResults(
		e.schedule.packet, e.schedule.sessionKey, e.schedule.generation,
		e.schedule.sourceObjectID,
		e.schedule.packet.SourceTime+uint64(e.deadline/time.Millisecond),
		e.schedule.binding, results, transitions, nil, false,
	)
	if err != nil {
		return nil, fmt.Errorf("afflictionPublish: %w", err)
	}
	return packets, nil
}

func (e heroAfflictionBoltStep) expire() ([][]byte, error) {
	e.schedule.runtime.registry.mutex.RLock()
	peerSession, isFound := e.schedule.runtime.registry.sessions[e.schedule.sessionKey]
	isCurrent := e.schedule.isCurrent(peerSession, isFound)
	e.schedule.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	deleted := e.schedule.run.RemoveSplash(e.targetID, e.expiresAt)
	if deleted.instanceID == 0 {
		return nil, nil
	}
	packet, err := raknet.MarshalApplication(raknet.ModifierDeletedMessage{
		TargetID: deleted.targetID, InstanceID: deleted.instanceID,
	})
	if err != nil {
		return nil, fmt.Errorf("afflictionDelete: %w", err)
	}
	return [][]byte{packet}, nil
}

func (e heroProjectileStatusSchedule) finishAfflictionFlight() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	if e.run.projectile.RemainingFlightDelay(e.runtime.now()) > afflictionBoltScanInterval {
		step := heroAfflictionBoltStep{schedule: e, deadline: e.run.projectile.Now()}
		packets, err := step.scan()
		if err != nil {
			return nil, fmt.Errorf("afflictionSlowScan: %w", err)
		}
		err = scheduleNPCProducer(e.runtime.registry, e.packet, afflictionBoltScanInterval, e.finishAfflictionFlight)
		if err != nil {
			return nil, fmt.Errorf("afflictionSlowResume: %w", err)
		}
		return packets, nil
	}
	packets, _, err := e.run.projectile.DeleteProjectile(context.Background())
	if err != nil {
		return nil, fmt.Errorf("afflictionProjectileDelete: %w", err)
	}
	err = scheduleNPCProducer(e.runtime.registry, e.packet, e.definition.StatusDuration, e.finish)
	if err != nil {
		return nil, fmt.Errorf("afflictionSlowFinish: %w", err)
	}
	return packets, nil
}

func afflictionBoltFlightDuration(definition sim.AbilityDefinition) time.Duration {
	if definition.Speed <= 0 || definition.Distance <= 0 {
		return 0
	}
	return time.Duration(
		float64(definition.Distance) / float64(definition.Speed) * float64(time.Second),
	)
}
