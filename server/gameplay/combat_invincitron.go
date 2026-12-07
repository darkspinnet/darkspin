package gameplay

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
	zonedifficulty "github.com/darkspinnet/darkspin/server/zone/difficulty"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

const (
	invincitronDroneOrbitSpeed  = float32(2 * math.Pi * 2 / 6)
	invincitronDroneFollowDelay = 100 * time.Millisecond
)

func (r campaignNPCActionRuntime) ensureInvincitronDrone(
	packet raknet.Packet, sessionKey string, generation uint64,
	ownerObjectID uint32, timestamp uint64,
) ([][]byte, error) {
	if sessionKey == "" || generation == 0 || ownerObjectID == 0 {
		return nil, errors.New("invincitron drone request invalid")
	}
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(
		generation, ownerObjectID,
	)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	owner, isOwnerFound := peerSession.zone.NPCs().NPC(ownerObjectID)
	_, isInvincitron := zonenpc.NomadWithDroneShieldDuration(owner.Plan.NounName)
	if !isOwnerFound || owner.IsDefeated || !isInvincitron {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	if peerSession.zone.NPCs().OwnedActiveCount(ownerObjectID) != 0 {
		existingPlans := make([]zonenpc.SpawnPlan, 0, 1)
		for _, child := range peerSession.zone.NPCs().LiveSnapshots() {
			if child.Plan.OwnerObjectID == ownerObjectID && campaignDifficultyNounFamily(child.Plan.NounName) == "nomaddrone" {
				existingPlans = append(existingPlans, child.Plan)
			}
		}
		r.registry.mutex.Unlock()
		err := r.startInvincitronDroneFollows(packet, sessionKey, generation, existingPlans)
		if err != nil {
			return nil, fmt.Errorf("droneFollowResume: %w", err)
		}
		return nil, nil
	}
	profile, err := zonenpc.NomadDroneLaserProfile(r.program.NomadDroneLaser)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("invincitronDroneProfile: %w", err)
	}
	profile.MovementSpeed = invincitronDroneOrbitSpeed
	profile.NonCombatMovementSpeed = invincitronDroneOrbitSpeed
	objectID, err := peerSession.reserveCampaignObjectID()
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("invincitronDroneReserve: %w", err)
	}
	footprintRadius, footprintErr := r.program.FootprintRadius("NomadDrone.Noun")
	if footprintErr != nil || footprintRadius <= 0 {
		footprintRadius = 0.5
	}
	authoredProfile, profileErr := zonedifficulty.ProjectOwnedSummon(peerSession.zone.DirectorDefinition(), "NomadDrone.Noun")
	if profileErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("droneClass: %w", profileErr)
	}
	authoredProfile.IsTargetable = false
	authoredProfile.FootprintRadius = footprintRadius
	authoredProfile.BaseCombatSpeed = invincitronDroneOrbitSpeed
	authoredProfile.IdleMovementSpeed = invincitronDroneOrbitSpeed
	plan := zonenpc.SpawnPlan{
		ObjectID: objectID, OwnerObjectID: ownerObjectID,
		// Build 103 passive chunk301 calls CreateCreature(noun,"0",0,0,0)
		// before assigning the owner. These are absolute birth coordinates.
		NounName: "NomadDrone.Noun", Position: game.Vec3{},
		LocusID: owner.Plan.LocusID, MarkerSetName: owner.Plan.MarkerSetName,
		IsEncounterAuxiliary: true,
		NPCProfile:           authoredProfile,
		ActionProfile:        profile, IsActionKnown: true,
	}
	plan, err = peerSession.zone.NPCs().AdmitOne(plan, owner.TargetObjectID)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("invincitronDroneAdd: %w", err)
	}
	err = peerSession.zone.PublishNPCSpawn(zoneprojection.NPCSpawn{
		Plans: []zonenpc.SpawnPlan{plan}, TargetObjectID: owner.TargetObjectID,
	}, peerSession.binding.UserID, generation)
	if err != nil {
		rollbackErr := peerSession.zone.NPCs().RollbackAdd([]zonenpc.SpawnPlan{plan})
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf(
			"invincitronDronePublish: %w", errors.Join(err, rollbackErr),
		)
	}
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	packets, err := npcraknet.TargetedSpawn(plan, owner.TargetObjectID)
	if err != nil {
		return nil, fmt.Errorf("invincitronDroneMarshal: %w", err)
	}
	// Encode the authored birth before the action scheduler initializes the
	// server-only orbit projection; native mode 5 initializes itself from birth.
	actionPackets, err := r.scheduleFirstActions(
		packet, sessionKey, generation, []zonenpc.SpawnPlan{plan}, timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("invincitronDroneAction: %w", err)
	}
	return append(packets, actionPackets...), nil
}

// startInvincitronDroneFollows also admits restored drones, whose former
// scheduler callbacks do not survive a checkpoint or transport replacement.
func (r campaignNPCActionRuntime) startInvincitronDroneFollows(
	packet raknet.Packet, sessionKey string, generation uint64, plans []zonenpc.SpawnPlan,
) error {
	for _, plan := range plans {
		if plan.OwnerObjectID == 0 || campaignDifficultyNounFamily(plan.NounName) != "nomaddrone" {
			continue
		}
		err := r.startCampaignDroneFollow(packet.Autonomous(), sessionKey, generation, plan.ObjectID)
		if err != nil {
			return fmt.Errorf("droneFollowStart[%d]: %w", plan.ObjectID, err)
		}
	}
	return nil
}

func (r campaignNPCActionRuntime) startCampaignDroneFollow(
	packet raknet.Packet, sessionKey string, generation uint64, objectID uint32,
) error {
	r.registry.mutex.Lock()
	member, isFound := r.registry.sessions[sessionKey]
	if !isFound || member.generation != generation || member.transportGeneration != packet.TransportGeneration ||
		member.zone == nil || member.squad == nil || member.isZoneTerminal() {
		r.registry.mutex.Unlock()
		return nil
	}
	drone, isDroneFound := member.zone.NPCs().NPC(objectID)
	owner, isOwnerFound := member.zone.NPCs().NPC(drone.Plan.OwnerObjectID)
	_, isInvincitron := zonenpc.NomadWithDroneShieldDuration(owner.Plan.NounName)
	isInvincitronDrone := isInvincitron && campaignDifficultyNounFamily(drone.Plan.NounName) == "nomaddrone"
	isOmicronDrone := campaignDifficultyNounFamily(owner.Plan.NounName) == "nomadcyberone" && zonenpc.IsAgentHealingChild(drone.Plan)
	if !isDroneFound || !isOwnerFound || (!isInvincitronDrone && !isOmicronDrone) || drone.IsDefeated || owner.IsDefeated || !drone.IsPublished {
		r.registry.mutex.Unlock()
		return nil
	}
	// Several peers can discover the same actor. Keep one live zone callback,
	// while allowing an obsolete transport's registration to be replaced.
	for _, peer := range r.registry.sessions {
		if peer.zone != member.zone || peer.squad == nil || peer.isZoneTerminal() {
			continue
		}
		current := peer.droneFollows[objectID]
		if current != nil && current.generation == peer.generation && current.packet.TransportGeneration == peer.transportGeneration {
			r.registry.mutex.Unlock()
			return nil
		}
	}
	definition, isOrbitFound := r.program.NounOrbitDefinition(drone.Plan.NounName)
	if !isOrbitFound {
		r.registry.mutex.Unlock()
		return fmt.Errorf("droneOrbitDefinition: missing %s", drone.Plan.NounName)
	}
	follow := &campaignDroneFollowStep{
		runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
		objectID: objectID, ownerObjectID: drone.Plan.OwnerObjectID, advancedAt: r.now(),
		orbitDefinition: definition, orbitDirection: drone.OrbitDirection, orbitRage: drone.Plan.InvincitronRage,
	}
	if follow.orbitDirection.Length() == 0 {
		// Build 103 A2F2F0 initializes member+312 from the full birth offset
		// before adding OrbitDef.Height. Coincident actors use owner forward.
		direction := drone.Plan.Position.Sub(owner.Plan.Position)
		if direction.X*direction.X+direction.Y*direction.Y+direction.Z*direction.Z <= 0.000015258789 {
			direction = owner.FacingSpawnPlan().InitialFacing()
		}
		follow.orbitDirection = direction.Scale(1 / direction.Length())
	}
	// Store the server projection immediately. The native birth is already
	// queued from the original plan and the client initializes its own orbit.
	err := follow.advanceNativeOrbit(member.zone.NPCs(), owner, drone, follow.advancedAt)
	if err != nil {
		r.registry.mutex.Unlock()
		return fmt.Errorf("droneOrbitInitial: %w", err)
	}
	if member.droneFollows == nil {
		member.droneFollows = make(map[uint32]*campaignDroneFollowStep)
	}
	member.droneFollows[objectID] = follow
	r.registry.sessions[sessionKey] = member
	r.registry.mutex.Unlock()
	err = follow.schedule()
	if err != nil {
		r.registry.mutex.Lock()
		current, isCurrentFound := r.registry.sessions[sessionKey]
		if isCurrentFound && current.droneFollows[objectID] == follow {
			delete(current.droneFollows, objectID)
			r.registry.sessions[sessionKey] = current
		}
		r.registry.mutex.Unlock()
		return fmt.Errorf("droneFollowSchedule: %w", err)
	}
	return nil
}

type campaignDroneFollowStep struct {
	runtime         campaignNPCActionRuntime
	packet          raknet.Packet
	sessionKey      string
	generation      uint64
	objectID        uint32
	ownerObjectID   uint32
	advancedAt      time.Time
	orbitDefinition zonecontent.OrbitDefinition
	orbitDirection  game.Vec3
	orbitRage       zonenpc.InvincitronRage
}

func (e *campaignDroneFollowStep) release() {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || member.droneFollows[e.objectID] != e {
		return
	}
	delete(member.droneFollows, e.objectID)
	e.runtime.registry.sessions[e.sessionKey] = member
}

func (e *campaignDroneFollowStep) schedule() error {
	cancel, err := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{{
		Delay: invincitronDroneFollowDelay, Produce: e.produce,
	}})
	if err != nil {
		return fmt.Errorf("droneFollowSchedule: %w", err)
	}
	if cancel == nil {
		return errors.New("drone follow cancellation unavailable")
	}
	return nil
}

func (e *campaignDroneFollowStep) produce() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	// Orbiting belongs to the live drone, even between combat actions when
	// IsActionStarted and ActionOwner are cleared.
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.transportGeneration == e.packet.TransportGeneration &&
		peerSession.droneFollows[e.objectID] == e &&
		peerSession.squad != nil && peerSession.zone != nil &&
		!peerSession.isZoneTerminal() &&
		peerSession.zone.NPCs() != nil &&
		(peerSession.zone.Boss() == nil || !peerSession.zone.Boss().IsBeamOutCommitted())
	if !isCurrent {
		e.runtime.registry.mutex.RUnlock()
		e.release()
		return nil, nil
	}
	owner, isOwnerFound := peerSession.zone.NPCs().NPC(e.ownerObjectID)
	drone, isDroneFound := peerSession.zone.NPCs().NPC(e.objectID)
	if !isOwnerFound || !isDroneFound || owner.IsDefeated || drone.IsDefeated ||
		!drone.IsPublished || drone.HitPoint <= 0 ||
		drone.Plan.OwnerObjectID != e.ownerObjectID {
		e.runtime.registry.mutex.RUnlock()
		e.release()
		return nil, nil
	}
	err := e.advanceNativeOrbit(peerSession.zone.NPCs(), owner, drone, e.runtime.now())
	e.runtime.registry.mutex.RUnlock()
	if err != nil {
		return nil, fmt.Errorf("droneOrbitAdvance: %w", err)
	}
	// Native mode 5 owns client motion through the reflected OwnerID and OrbitDef.
	err = e.schedule()
	if err != nil {
		e.release()
		return nil, fmt.Errorf("droneOrbitNext: %w", err)
	}
	return nil, nil
}
