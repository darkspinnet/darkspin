package gameplay

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
	zonedifficulty "github.com/darkspinnet/darkspin/server/zone/difficulty"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

const (
	invincitronDroneOrbitRadius   = float32(2)
	invincitronDroneOrbitHeight   = float32(2)
	invincitronDroneOrbitDuration = 6 * time.Second
	invincitronDroneOrbitSpeed    = float32(2 * math.Pi * 2 / 6)
	invincitronDroneFollowDelay   = 100 * time.Millisecond
	invincitronDroneGoalLead      = 300 * time.Millisecond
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
	angle := math.Atan2(float64(drone.Plan.Position.Y-owner.Plan.Position.Y), float64(drone.Plan.Position.X-owner.Plan.Position.X))
	if angle < 0 {
		angle += 2 * math.Pi
	}
	period := invincitronDroneOrbitDuration
	if isOmicronDrone {
		period = omicronDroneOrbitDuration
	}
	follow := &campaignDroneFollowStep{
		runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
		objectID: objectID, ownerObjectID: drone.Plan.OwnerObjectID, advancedAt: r.now(),
		orbitElapsed: time.Duration(angle / (2 * math.Pi) * float64(period)),
		orbitPeriod:  period,
	}
	if isInvincitronDrone {
		definition, isOrbitFound := r.program.OrbitDefinitionsByNoun[util.HashID(drone.Plan.NounName)]
		if !isOrbitFound {
			r.registry.mutex.Unlock()
			return fmt.Errorf("droneOrbitDefinition: missing %s", drone.Plan.NounName)
		}
		follow.orbitDefinition = &definition
		follow.orbitDirection = drone.OrbitDirection
		if follow.orbitDirection.Length() == 0 {
			// Build 103 A2F2F0 initializes member+312 from the full birth
			// offset, including Z. Do not flatten it or include OrbitDef.Height.
			follow.orbitDirection = drone.Plan.Position.Sub(owner.Plan.Position)
			direction := follow.orbitDirection
			// Native A2F2F0's squared near-coincident threshold selects
			// the resolved owner's forward, not an invented planar offset.
			if direction.X*direction.X+direction.Y*direction.Y+direction.Z*direction.Z <= 0.000015258789 {
				follow.orbitDirection = owner.FacingSpawnPlan().InitialFacing()
			}
			follow.orbitDirection = follow.orbitDirection.Scale(1 / follow.orbitDirection.Length())
		}
		follow.orbitRage = drone.Plan.InvincitronRage
		// Project immediately at dt=0 so server AI never spends the first
		// 100ms at world origin. The encoded native birth remains unchanged.
		err := follow.advanceNativeOrbit(member.zone.NPCs(), owner, drone, follow.advancedAt)
		if err != nil {
			r.registry.mutex.Unlock()
			return fmt.Errorf("droneOrbitInitial: %w", err)
		}
	}
	if member.droneFollows == nil {
		member.droneFollows = make(map[uint32]*campaignDroneFollowStep)
	}
	member.droneFollows[objectID] = follow
	r.registry.sessions[sessionKey] = member
	r.registry.mutex.Unlock()
	err := follow.schedule()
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
	orbitElapsed    time.Duration
	orbitPeriod     time.Duration
	orbitDefinition *zonecontent.OrbitDefinition
	orbitDirection  game.Vec3
	orbitRage       zonenpc.InvincitronRage
	isMoveStarted   bool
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

// This is the retained Omicron trajectory. Invincitron's native mode-5
// continuation uses the installed OrbitDef instead.
func campaignDroneOrbitPosition(owner game.Vec3, elapsed, period time.Duration) game.Vec3 {
	angle := (elapsed % period).Seconds() * 2 * math.Pi / period.Seconds()
	return owner.Add(game.Vec3{
		X: invincitronDroneOrbitRadius * float32(math.Cos(angle)),
		Y: invincitronDroneOrbitRadius * float32(math.Sin(angle)),
		Z: invincitronDroneOrbitHeight,
	})
}

func invincitronDroneFacing(position game.Vec3, goal game.Vec3) raknet.Vector3 {
	delta := goal.Sub(position)
	length := float32(math.Sqrt(float64(
		delta.X*delta.X + delta.Y*delta.Y + delta.Z*delta.Z,
	)))
	if length == 0 {
		return raknet.Vector3{X: 1}
	}
	return raknet.Vector3{
		X: delta.X / length, Y: delta.Y / length, Z: delta.Z / length,
	}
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
	now := e.runtime.now()
	if e.orbitDefinition != nil {
		err := e.advanceNativeOrbit(peerSession.zone.NPCs(), owner, drone, now)
		e.runtime.registry.mutex.RUnlock()
		if err != nil {
			return nil, fmt.Errorf("droneOrbitAdvance: %w", err)
		}
		// Native mode 5 owns its physical orbit through OwnerID and
		// OrbitDef; walking goals and discontinuity pose writes do not drive it.
		err = e.schedule()
		if err != nil {
			e.release()
			return nil, fmt.Errorf("droneOrbitNext: %w", err)
		}
		return nil, nil
	}
	interval := max(time.Duration(0), now.Sub(e.advancedAt))
	e.orbitElapsed += interval
	// Integrate the active interval so rage expiry cannot jump the orbit phase.
	activeInterval := min(interval, max(time.Duration(0), drone.Plan.InvincitronRage.ExpiresAt.Sub(e.advancedAt)))
	e.orbitElapsed += time.Duration(float64(activeInterval) * float64(drone.Plan.InvincitronRage.MovementBuff))
	e.advancedAt = now
	position := campaignDroneOrbitPosition(owner.Plan.Position, e.orbitElapsed, e.orbitPeriod)
	lead := invincitronDroneGoalLead
	if drone.Plan.InvincitronRage.IsActive(now) {
		lead = time.Duration(float64(lead) * float64(1+drone.Plan.InvincitronRage.MovementBuff))
	}
	goal := campaignDroneOrbitPosition(
		owner.Plan.Position, e.orbitElapsed+lead, e.orbitPeriod,
	)
	isMoved := position != drone.Plan.Position
	var err error
	if isMoved {
		err = peerSession.zone.NPCs().SetPosition(e.objectID, position)
	}
	e.runtime.registry.mutex.RUnlock()
	if err != nil {
		return nil, fmt.Errorf("droneFollowPosition: %w", err)
	}
	packets := make([][]byte, 0, 3)
	if isMoved {
		// Keep ordinary orbit steps interpolated. Reconcile discontinuities
		// such as an owner warp with a position update.
		isDiscontinuous := position.Sub(drone.Plan.Position).Length() > 2*invincitronDroneOrbitRadius
		if isDiscontinuous {
			positionPacket, positionErr := raknet.MarshalApplication(raknet.ObjectPositionUpdateMessage{
				ObjectID: e.objectID, PositionX: position.X, PositionY: position.Y, PositionZ: position.Z,
			})
			if positionErr != nil {
				return nil, fmt.Errorf("droneFollowPose: %w", positionErr)
			}
			packets = append(packets, positionPacket)
		}
		goalPosition := raknet.Vector3(goal)
		facing := invincitronDroneFacing(position, goal)
		goalFlags := uint32(0x01)
		stopDistance := float32(0)
		targetObjectID := uint32(0)
		if !e.isMoveStarted || isDiscontinuous {
			goalPacket, marshalErr := raknet.MarshalApplication(raknet.ObjectPlayerMoveMessage{
				ObjectID: e.objectID, GoalFlags: 0x01, GoalPosition: goalPosition, Facing: facing,
			})
			if marshalErr != nil {
				return nil, fmt.Errorf("droneFollowStart: %w", marshalErr)
			}
			packets = append(packets, goalPacket)
		}
		// Combat leaves the drone with a fifteen-metre attack stop distance.
		// Orbit goals are less than a metre apart: clear that distance and
		// any combat target whenever the orbit reclaims locomotion ownership.
		locomotionPacket, marshalErr := raknet.MarshalApplication(raknet.LocomotionUpdateContractMessage{
			ObjectID: e.objectID, Locomotion: raknet.LocomotionReflection{
				GoalPosition: &goalPosition, PartialGoalPosition: &goalPosition, Facing: &facing,
				GoalFlags: &goalFlags, AllowedStopDistance: &stopDistance,
				DesiredStopDistance: &stopDistance, TargetObjectID: &targetObjectID,
			},
		})
		if marshalErr != nil {
			return nil, fmt.Errorf("droneFollowLocomotion: %w", marshalErr)
		}
		packets = append(packets, locomotionPacket)
		e.isMoveStarted = true
	}
	err = e.schedule()
	if err != nil {
		e.release()
		return nil, fmt.Errorf("droneFollowNext: %w", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) syncInvincitronDroneTarget(
	sessionKey string, generation uint64, objectID uint32,
) error {
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil
	}
	drone, isDroneFound := peerSession.zone.NPCs().NPC(objectID)
	owner, isOwnerFound := peerSession.zone.NPCs().NPC(drone.Plan.OwnerObjectID)
	_, isInvincitron := zonenpc.NomadWithDroneShieldDuration(owner.Plan.NounName)
	if !isDroneFound || !isOwnerFound || owner.IsDefeated || !isInvincitron ||
		owner.TargetObjectID == 0 || drone.TargetObjectID == owner.TargetObjectID {
		r.registry.mutex.RUnlock()
		return nil
	}
	target, isTargetFound := peerSession.campaignNPCTarget(
		generation, owner.TargetObjectID,
	)
	if !isTargetFound {
		r.registry.mutex.RUnlock()
		return nil
	}
	_, _, err := peerSession.zone.NPCs().Retarget(objectID, zonenpc.Target{
		ObjectID: target.ObjectID, Position: target.Position,
		FootprintRadius: target.FootprintRadius,
		Faction:         zonenpc.FactionPlayerAligned,
		Owner: zonenpc.ActionOwner{
			UserID: target.UserID, PeerGeneration: target.PeerGeneration,
		},
		IsAlive: true,
	})
	r.registry.mutex.RUnlock()
	if err != nil {
		return fmt.Errorf("invincitronDroneRetarget: %w", err)
	}
	return nil
}
