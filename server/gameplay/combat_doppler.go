package gameplay

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zonedifficulty "github.com/darkspinnet/darkspin/server/zone/difficulty"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

const campaignDopplerFakeLifetime = 10 * time.Second

type campaignDopplerCloneStep struct {
	runtime              campaignNPCActionRuntime
	packet               raknet.Packet
	sessionKey           string
	generation           uint64
	actionGeneration     uint64
	objectID             uint32
	fakeObjectID         uint32
	timestamp            uint64
	profile              zonenpc.ActionProfile
	threatTargetObjectID uint32
}

type campaignDopplerStrafe struct {
	targetObjectID    uint32
	targetPosition    game.Vec3
	sourceDestination game.Vec3
	fakeDestination   game.Vec3
	isSourceMoving    bool
	isFakeMoving      bool
}

func (e campaignDopplerCloneStep) planStrafe(member gameplayPeerSession, source zonenpc.Snapshot,
	fake zonenpc.SpawnPlan, targetObjectID uint32,
) (campaignDopplerStrafe, error) {
	strafe := campaignDopplerStrafe{sourceDestination: source.Plan.Position, fakeDestination: source.Plan.Position}
	target, isTargetFound := member.zone.NPCTargetForNPC(source.Plan.ObjectID, targetObjectID)
	if !isTargetFound {
		return strafe, nil
	}
	direction := target.Position.Sub(source.Plan.Position)
	length := direction.Length()
	if length == 0 {
		return strafe, nil
	}
	direction = direction.Scale(1 / length)
	left := game.Vec3{X: -direction.Y, Y: direction.X, Z: direction.Z}
	right := game.Vec3{X: direction.Y, Y: -direction.X, Z: direction.Z}
	random := member.zone.NPCRandom()
	if random == nil {
		return strafe, errors.New("doppler clone random unavailable")
	}
	fakeDirection, sourceDirection := right, left
	if random.Float64() > 0.5 {
		fakeDirection, sourceDirection = left, right
	}
	distanceRange := e.profile.Range - e.profile.MinimumRange
	fakeDistance := e.profile.MinimumRange + float32(random.Float64())*distanceRange
	sourceDistance := e.profile.MinimumRange + float32(random.Float64())*distanceRange
	mesh := member.zone.Navigation()
	fakeDestination, isFakeProjected, err := navigationClippedMovementDestination(
		mesh, fake.Position, fake.Position.Add(fakeDirection.Scale(fakeDistance)),
		max(fake.NPCProfile.FootprintRadius, 0.25),
	)
	if err != nil {
		return strafe, fmt.Errorf("dopplerFakeDestination: %w", err)
	}
	sourceDestination, isSourceProjected, err := navigationClippedMovementDestination(
		mesh, source.Plan.Position, source.Plan.Position.Add(sourceDirection.Scale(sourceDistance)),
		max(source.Plan.NPCProfile.FootprintRadius, 0.25),
	)
	if err != nil {
		return strafe, fmt.Errorf("dopplerSourceDestination: %w", err)
	}
	strafe.targetObjectID, strafe.targetPosition = target.ObjectID, target.Position
	if isFakeProjected && zonegeometry.Distance(fake.Position, fakeDestination) > 0.1 {
		strafe.fakeDestination, strafe.isFakeMoving = fakeDestination, true
	}
	if isSourceProjected && zonegeometry.Distance(source.Plan.Position, sourceDestination) > 0.1 {
		strafe.sourceDestination, strafe.isSourceMoving = sourceDestination, true
	}
	return strafe, nil
}

func (e campaignDopplerCloneStep) strafeSpeedLocked(member gameplayPeerSession, actor zonenpc.Snapshot, at time.Time) float32 {
	profile, isFound := zonenpc.ActionProfileForPlan(actor.Plan)
	if !isFound {
		return 0
	}
	return profile.MovementSpeed * e.runtime.registry.movementScaleLocked(member, actor, at)
}

// Build 103 chunk 180 waits for the original to get within 1.5 footprints
// of its goal, then stops both actors even if the fake has farther to go.
func (e *campaignDopplerStrafe) stopTogether(source, fake zonenpc.SpawnPlan, sourceSpeed, fakeSpeed float32) time.Duration {
	delta := e.sourceDestination.Sub(source.Position)
	distance := delta.Length()
	travel := distance - 1.5*source.ActorFootprintRadius()
	if !e.isSourceMoving || sourceSpeed <= 0 || travel <= 0 {
		e.isSourceMoving, e.isFakeMoving = false, false
		return 0
	}
	seconds := travel / sourceSpeed
	e.sourceDestination = source.Position.Add(delta.Scale(travel / distance))
	if e.isFakeMoving {
		fakeDelta := e.fakeDestination.Sub(fake.Position)
		fakeDistance := fakeDelta.Length()
		fakeTravel := min(fakeDistance, fakeSpeed*seconds)
		if fakeTravel > 0 {
			e.fakeDestination = fake.Position.Add(fakeDelta.Scale(fakeTravel / fakeDistance))
		} else {
			e.isFakeMoving = false
		}
	}
	return time.Duration(float64(seconds) * float64(time.Second))
}

func (e campaignDopplerCloneStep) spawn() ([][]byte, error) {
	packets, err := e.spawnStrafe()
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.actionGeneration)
		return nil, fmt.Errorf("dopplerCloneStrafe: %w", err)
	}
	return packets, nil
}

func (e campaignDopplerCloneStep) spawnStrafe() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.actionGeneration,
	)
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	source, isSourceFound := peerSession.zone.NPCs().NPC(e.objectID)
	if !isSourceFound || source.IsDefeated {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	targetObjectID := e.threatTargetObjectID
	if targetObjectID == 0 {
		targetObjectID = source.TargetObjectID
	}
	peerSession, err := e.runtime.pursuit.advanceTargetPoseLocked(peerSession, targetObjectID)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("dopplerTargetPose: %w", err)
	}
	plan := source.Plan.Clone()
	plan.NPCPassiveRank = 0
	plan.InvincitronRage = zonenpc.InvincitronRage{}
	plan.ObjectID = e.fakeObjectID
	// Build-103 ScaldronBasicDoppler_Passive kills its retained fake on
	// owner death. Use the auxiliary-owner lifecycle to retire it immediately.
	plan.OwnerObjectID = e.objectID
	plan.NounName = e.profile.RetainedObjectNoun
	plan.LocusID = 0
	plan.Kind = 0
	plan.IsCaptain = false
	plan.IsBoss = false
	plan.IsElite = source.Plan.IsEliteModifierApplied()
	plan.Experience = 0
	// Chunk 180 calls MarkCantDropLoot only; keep the source XP gate.
	plan.IsLootSuppressed = true
	plan.IsEncounterAuxiliary = true
	plan.MarkerSetName = ""
	plan.BossIdentity = zonenpc.BossIdentity{}
	plan.ActionProfile = zonenpc.ActionProfile{}
	plan.IsActionKnown = false
	childProfile, profileErr := zonedifficulty.ProjectOwnedSummon(peerSession.zone.DirectorDefinition(), plan.NounName)
	if profileErr != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("dopplerCloneProfile: %w", profileErr)
	}
	if plan.IsElite {
		childProfile = zonenpc.ApplyEliteProfile(childProfile)
	}
	plan.NPCProfile = childProfile
	plan.InitialHitPoint = source.HitPoint
	plan.AffixAuras = nil
	strafe, err := e.planStrafe(peerSession, source, plan, targetObjectID)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("dopplerStrafePlan: %w", err)
	}
	npcSession := peerSession.zone.NPCs()
	plan, err = npcSession.AdmitOne(plan, targetObjectID)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("dopplerCloneAdd: %w", err)
	}
	// Build 103 starts the fake's passive when its agent is created. Chunk
	// 327 waits ten seconds from that activation, independent of its strafe.
	expiresAt := e.runtime.now().Add(campaignDopplerFakeLifetime)
	spawnPackets, err := npcraknet.TargetedSpawn(plan, targetObjectID)
	if err != nil {
		rollbackErr := npcSession.RollbackAdd([]zonenpc.SpawnPlan{plan})
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("dopplerCloneMarshal: %w", errors.Join(err, rollbackErr))
	}
	if e.threatTargetObjectID != 0 {
		// The clone's birth calls native AlertObject with the captured GetBestTarget.
		_, _, alertErr := npcSession.AlertObject(plan.ObjectID, targetObjectID)
		if alertErr != nil {
			rollbackErr := npcSession.RollbackAdd([]zonenpc.SpawnPlan{plan})
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("dopplerCloneAlert: %w", errors.Join(alertErr, rollbackErr))
		}
	}
	if peerSession.campaignNPCDopplerFakeObjectIDs == nil {
		peerSession.campaignNPCDopplerFakeObjectIDs = make(map[uint32]uint32)
	}
	peerSession.campaignNPCDopplerFakeObjectIDs[e.objectID] = e.fakeObjectID
	err = peerSession.zone.PublishNPCSpawn(zoneprojection.NPCSpawn{
		Plans: []zonenpc.SpawnPlan{plan}, TargetObjectID: targetObjectID,
	}, peerSession.binding.UserID, e.generation)
	if err != nil {
		delete(peerSession.campaignNPCDopplerFakeObjectIDs, e.objectID)
		rollbackErr := npcSession.RollbackAdd([]zonenpc.SpawnPlan{plan})
		e.runtime.registry.mutex.Unlock()
		if rollbackErr != nil {
			return nil, fmt.Errorf(
				"dopplerCloneRollback: %w", errors.Join(err, rollbackErr),
			)
		}
		return nil, fmt.Errorf("dopplerClonePublish: %w", err)
	}
	at := e.runtime.now()
	sourceSpeed := e.strafeSpeedLocked(peerSession, source, at)
	fakeSpeed := float32(0)
	fake, isFakeFound := npcSession.NPC(e.fakeObjectID)
	if isFakeFound {
		fakeSpeed = e.strafeSpeedLocked(peerSession, fake, at)
	}
	sourceGoal, fakeGoal := strafe.sourceDestination, strafe.fakeDestination
	strafeDuration := strafe.stopTogether(source.Plan, plan, sourceSpeed, fakeSpeed)
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	packets := make([][]byte, 0, len(spawnPackets)+6)
	packets = append(packets, spawnPackets...)
	splitPacket, err := raknet.MarshalApplication(raknet.ObjectPresentationMessage{
		Asset: util.HashID(e.profile.ImpactEffectName), ObjectID: e.objectID,
	})
	if err != nil {
		return nil, fmt.Errorf("dopplerCloneSplit: %w", err)
	}
	shaderPackets, err := npcraknet.DopplerShaders(e.objectID, e.fakeObjectID, false)
	if err != nil {
		return nil, fmt.Errorf("dopplerCloneShader: %w", err)
	}
	packets = append(packets, splitPacket)
	packets = append(packets, shaderPackets...)
	producers := make([]raknet.ScheduledPacketProducer, 0, 4)
	if strafe.isSourceMoving || strafe.isFakeMoving {
		if strafe.isSourceMoving {
			sourcePackets, movementErr := npcraknet.BoundedStrafe(e.objectID, source.Plan.Position,
				sourceGoal, strafe.targetObjectID, strafe.targetPosition, 0.1)
			if movementErr != nil {
				return nil, fmt.Errorf("dopplerSourceStrafe: %w", movementErr)
			}
			packets = append(packets, sourcePackets...)
		}
		if strafe.isFakeMoving {
			fakePackets, movementErr := npcraknet.BoundedStrafe(e.fakeObjectID, plan.Position,
				fakeGoal, strafe.targetObjectID, strafe.targetPosition, 0.1)
			if movementErr != nil {
				return nil, fmt.Errorf("dopplerFakeStrafe: %w", movementErr)
			}
			packets = append(packets, fakePackets...)
		}
		arrival := campaignDopplerStrafeArrival{
			runtime: e.runtime, sessionKey: e.sessionKey,
			generation: e.generation, sourceObjectID: e.objectID,
			actionGeneration: e.actionGeneration,
			fakeObjectID:     e.fakeObjectID,
			strafe:           strafe,
		}
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: strafeDuration, Produce: arrival.produce,
		})
	}
	// The authored clone ability removes both attached shaders when the
	// split/strafe ends, independently of the fake's remaining lifetime.
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay: strafeDuration, Produce: e.removeShaders,
	})
	resumeDelay := max(strafeDuration, e.profile.ReleaseDelay-e.profile.HitDelay)
	resume := e
	resume.timestamp += uint64((e.profile.HitDelay + resumeDelay) / time.Millisecond)
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay: resumeDelay, Produce: resume.next,
	})
	expiry := campaignDopplerFakeExpiry{
		runtime: e.runtime, packet: e.packet, sessionKey: e.sessionKey,
		generation: e.generation, sourceObjectID: e.objectID,
		fakeObjectID: e.fakeObjectID,
		timestamp: e.timestamp + uint64(e.profile.HitDelay/time.Millisecond) +
			uint64(campaignDopplerFakeLifetime/time.Millisecond),
	}
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay: max(time.Duration(0), expiresAt.Sub(e.runtime.now())), Produce: expiry.produce,
	})
	sortScheduledPacketProducersByDelay(producers)
	_, err = scheduleNPCProducers(e.runtime.registry, e.packet, producers)
	if err != nil {
		return nil, fmt.Errorf("dopplerCloneExpirySchedule: %w", err)
	}
	return packets, nil
}

func (e campaignDopplerCloneStep) removeShaders() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	packets, err := npcraknet.DopplerShaders(e.objectID, e.fakeObjectID, true)
	if err != nil {
		return nil, fmt.Errorf("dopplerShaderRemove: %w", err)
	}
	return packets, nil
}

func (e campaignDopplerCloneStep) next() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.actionGeneration)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	return e.runtime.produceZelemShot(
		e.packet, e.sessionKey, e.generation, e.objectID, e.timestamp,
	)
}

type campaignDopplerStrafeArrival struct {
	runtime          campaignNPCActionRuntime
	sessionKey       string
	generation       uint64
	actionGeneration uint64
	sourceObjectID   uint32
	fakeObjectID     uint32
	strafe           campaignDopplerStrafe
}

func (e campaignDopplerStrafeArrival) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isSourceCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(e.generation, e.sourceObjectID, e.actionGeneration)
	isFakeCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.campaignNPCDopplerFakeObjectIDs[e.sourceObjectID] == e.fakeObjectID
	if !isSourceCurrent && !isFakeCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	peerSession, err := e.runtime.pursuit.advanceTargetPoseLocked(peerSession, e.strafe.targetObjectID)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("dopplerArrivalTarget: %w", err)
	}
	targetPosition := e.strafe.targetPosition
	target, isTargetFound := peerSession.zone.NPCTarget(e.strafe.targetObjectID)
	if isTargetFound {
		targetPosition = target.Position
	}
	packets := make([][]byte, 0, 6)
	arrivals := [...]struct {
		objectID    uint32
		destination game.Vec3
		isMoving    bool
	}{
		{e.sourceObjectID, e.strafe.sourceDestination, isSourceCurrent && e.strafe.isSourceMoving},
		{e.fakeObjectID, e.strafe.fakeDestination, isFakeCurrent && e.strafe.isFakeMoving},
	}
	for _, arrival := range arrivals {
		if !arrival.isMoving {
			continue
		}
		actor, isActorFound := peerSession.zone.NPCs().LiveNPC(arrival.objectID)
		if !isActorFound {
			continue
		}
		err = peerSession.zone.NPCs().SetPosition(arrival.objectID, arrival.destination)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("dopplerStrafePosition[%d]: %w", arrival.objectID, err)
		}
		facing := actor.Facing
		if targetPosition != arrival.destination {
			err = peerSession.zone.NPCs().FacePosition(arrival.objectID, targetPosition)
			if err != nil {
				e.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("dopplerStrafeFacing[%d]: %w", arrival.objectID, err)
			}
			facing = targetPosition.Sub(arrival.destination)
		}
		arrivalPackets, err := npcraknet.StopAtPose(arrival.objectID, arrival.destination, facing)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("dopplerStrafeStop[%d]: %w", arrival.objectID, err)
		}
		packets = append(packets, arrivalPackets...)
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	return packets, nil
}

type campaignDopplerFakeExpiry struct {
	runtime        campaignNPCActionRuntime
	packet         raknet.Packet
	sessionKey     string
	generation     uint64
	sourceObjectID uint32
	fakeObjectID   uint32
	timestamp      uint64
}

func withDopplerFakeDeath(snapshot zonenpc.Snapshot, definition zoneNPCDeathDefinition) zoneNPCDeathDefinition {
	switch strings.ToLower(snapshot.Plan.NounName) {
	case "scaldronbasicdopplerfake.noun", "scaldronbasicdopplerfake_2.noun", "scaldronbasicdopplerfake_3.noun":
		definition.isImmediateDelete = true
		definition.isDeathAnimationSuppressed = true
		definition.ordinaryDeathAnimation = ""
		definition.corpseFadeDelay = 0
		definition.graphicsState = 0
		definition.explosionEffectName = "shadow_doppler_death_effect.ServerEventDef"
		definition.deleteDelay = 0
	}
	return definition
}

func (e campaignDopplerFakeExpiry) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.campaignNPCDopplerFakeObjectIDs[e.sourceObjectID] == e.fakeObjectID
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	fake, isFakeFound := peerSession.zone.NPCs().LiveNPC(e.fakeObjectID)
	if !isFakeFound || fake.IsDefeated {
		delete(peerSession.campaignNPCDopplerFakeObjectIDs, e.sourceObjectID)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	result, err := peerSession.zone.NPCs().Defeat(
		e.fakeObjectID, e.fakeObjectID,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("dopplerFakeDamage: %w", err)
	}
	transition, err := peerSession.applyCampaignNPCSelfDamageTransition(result)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("dopplerFakeTransition: %w", err)
	}
	delete(peerSession.campaignNPCDopplerFakeObjectIDs, e.sourceObjectID)
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	deathPackets, err := e.runtime.publishNPCSelfDeath(
		e.packet, e.sessionKey, e.generation, fake, result, transition, e.timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("dopplerFakeDeathPublish: %w", err)
	}
	return deathPackets, nil
}

func (r campaignNPCActionRuntime) produceScaldronBasicDopplerClone(
	packet raknet.Packet, sessionKey string, generation uint64,
	source zonenpc.Snapshot, timestamp uint64,
) ([][]byte, bool, error) {
	if sessionKey == "" || generation == 0 || source.Plan.ObjectID == 0 {
		return nil, false, errors.New("doppler clone request invalid")
	}
	profile, isProfileFound := zonenpc.ScaldronBasicDopplerCloneProfile(
		source.Plan.NounName,
	)
	if !isProfileFound {
		return nil, false, nil
	}
	profile = zonenpc.ApplyAffixTiming(profile, source.Plan)
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(
		generation, source.Plan.ObjectID,
	)
	if !isCurrent ||
		peerSession.campaignNPCDopplerCloneReadiness[source.Plan.ObjectID] > timestamp {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	existingObjectID := peerSession.campaignNPCDopplerFakeObjectIDs[source.Plan.ObjectID]
	if _, isExistingFound := peerSession.zone.NPCs().LiveNPC(existingObjectID); isExistingFound {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	if peerSession.campaignNPCDopplerCloneReadiness == nil {
		peerSession.campaignNPCDopplerCloneReadiness = make(map[uint32]uint64)
	}
	nextReady := timestamp + uint64(profile.Cooldown/time.Millisecond)
	if dopplerCreatureCount(peerSession.zone, source.Plan.Position) >= 15 {
		peerSession.campaignNPCDopplerCloneReadiness[source.Plan.ObjectID] = nextReady
		r.registry.sessions[sessionKey] = peerSession
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	fakeObjectID, err := peerSession.reserveCampaignObjectID()
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, false, fmt.Errorf("dopplerCloneReserve: %w", err)
	}
	peerSession.campaignNPCDopplerCloneReadiness[source.Plan.ObjectID] = nextReady
	// The installed callback captures GetBestTarget before waiting for the split.
	threatTargetObjectID, isThreatTarget := campaignNPCSplitTarget(peerSession.zone, source)
	if !isThreatTarget {
		threatTargetObjectID = 0
	}
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	plan := zonenpc.AttackPlan{
		ActionGeneration: source.ActionGeneration,
		SourceObjectID:   source.Plan.ObjectID,
		TargetObjectID:   source.Plan.ObjectID,
		SourcePosition:   source.Plan.Position,
		TargetPosition:   source.Plan.Position,
		Profile:          profile,
	}
	startPackets, err := r.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		r.releaseAction(sessionKey, generation, source.Plan.ObjectID)
		return nil, false, fmt.Errorf("dopplerCloneStart: %w", err)
	}
	step := campaignDopplerCloneStep{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: source.Plan.ObjectID,
		actionGeneration: source.ActionGeneration,
		fakeObjectID:     fakeObjectID, timestamp: timestamp, profile: profile,
		threatTargetObjectID: threatTargetObjectID,
	}
	cancel, err := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{
		{Delay: profile.HitDelay, Produce: step.spawn},
	})
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		r.releaseAction(sessionKey, generation, source.Plan.ObjectID)
		return nil, false, fmt.Errorf("dopplerCloneSchedule: %w", err)
	}
	return startPackets, true, nil
}

// Build 103 chunk 180 counts all nearby creature objects before creating a fake.
func dopplerCreatureCount(world *zone.Zone, center game.Vec3) int {
	const radius = 50
	count := 0
	for _, actor := range world.NPCs().Snapshots() {
		if actor.IsPublished && !actor.IsBirthPending && actor.Plan.NPCProfile.NounType == game.NounTypeCreature &&
			zonegeometry.ContainsSphereStrict(center, actor.Plan.Position, radius+actor.Plan.SpatialRadius()) {
			count++
		}
	}
	for _, actor := range world.Hero().Snapshots() {
		bodyRadius := world.NPCTargetSpatialRadius(zone.NPCTarget{ObjectID: actor.ObjectID, FootprintRadius: actor.FootprintRadius, IsHero: true})
		if zonegeometry.ContainsSphereStrict(center, actor.Position, radius+bodyRadius) {
			count++
		}
	}
	for _, actor := range world.Companion().Snapshots() {
		if !actor.IsCombatant {
			continue
		}
		bodyRadius := world.NPCTargetSpatialRadius(zone.NPCTarget{ObjectID: actor.ObjectID, FootprintRadius: actor.FootprintRadius})
		if zonegeometry.ContainsSphereStrict(center, actor.Position, radius+bodyRadius) {
			count++
		}
	}
	return count
}
