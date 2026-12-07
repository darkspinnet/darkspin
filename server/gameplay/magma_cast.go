package gameplay

import (
	"fmt"
	"sort"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonehero "github.com/darkspinnet/darkspin/server/zone/hero"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func campaignMagmaTargets(world *zone.Zone, center game.Vec3, radius float32) []zonehero.Actor {
	var targets []zonehero.Actor
	for _, member := range world.Snapshot().Members {
		if !member.IsConnected {
			continue
		}
		target, isFound := world.Hero().Snapshot(member.UserID, member.PeerGeneration)
		// The native creature query includes the target sphere. Its
		// player-controlled flag is independent of visibility and ownership.
		if isFound && target.HitPoint > 0 && zonegeometry.Distance(center, target.Position) < radius+target.FootprintRadius {
			targets = append(targets, target)
		}
	}
	sort.Slice(targets, func(first, second int) bool {
		return targets[first].ObjectID < targets[second].ObjectID
	})
	return targets
}

func (e campaignNPCActionRuntime) campaignNPCTossPlan(world *zone.Zone, source zonenpc.SpawnPlan, plan zonenpc.AttackPlan) (zoneability.TossPlan, error) {
	definition := campaignNPCTossDefinition(plan.Profile)
	origin := plan.SourcePosition
	if footprint := source.NPCProfile.ActorFootprint; plan.Profile.AbilityName == "ShadowToss" && footprint != nil {
		// GetCenterPoint (103 9D6D40) uses size-class extent Z or the custom
		// MaximumZ, scaled by the actual object multiplier.
		height := footprint.Maximum.Z
		if footprint.SizeClass != 0 {
			height = footprint.Extents.Z
		}
		origin.Z += height * source.RuntimeObjectScale() * 0.5
	}
	distance := zonegeometry.Distance(origin, plan.TargetPosition)
	cast, err := sim.ResolveTossCast(definition, distance)
	if err != nil {
		return zoneability.TossPlan{}, fmt.Errorf("tossCast: %w", err)
	}
	launchPosition, err := zoneability.TossLaunchPosition(origin, plan.TargetPosition, cast.Offset)
	if err != nil {
		return zoneability.TossPlan{}, fmt.Errorf("tossPosition: %w", err)
	}
	destination := sim.Position(plan.TargetPosition)
	lob, err := sim.BuildTossLob(plan.Profile.HitDelay, launchPosition, destination, cast.Height,
		definition.Toss.FlightTime, cast.Speed, 0, 0, true, false)
	if err != nil {
		return zoneability.TossPlan{}, fmt.Errorf("tossTrajectory: %w", err)
	}
	toss := zoneability.TossPlan{
		SourceObjectID: plan.SourceObjectID, TargetObjectID: plan.TargetObjectID,
		AbilityID: util.HashID(plan.Profile.AbilityName), Definition: definition,
		Cast: cast, LaunchPosition: launchPosition, Destination: destination, Lob: lob,
	}
	volume := e.program.ProjectileDefinition(definition.Toss.ProjectileNoun, 0).OtherVolume
	toss, err = clipLobObstacles(world.Navigation(), toss, volume)
	if err != nil {
		return zoneability.TossPlan{}, fmt.Errorf("tossScenery: %w", err)
	}
	return toss, nil
}

func (e campaignNPCLobSchedule) magmaSchedules(world *zone.Zone, targets []zonehero.Actor) ([]campaignNPCLobSchedule, error) {
	if len(targets) <= 1 {
		return nil, nil
	}
	schedules := make([]campaignNPCLobSchedule, 0, len(targets)-1)
	for index, target := range targets[1:] {
		shot := e
		shot.plan.TargetObjectID = target.ObjectID
		shot.plan.TargetPosition = target.Position
		toss, err := e.runtime.campaignNPCTossPlan(world, shot.source.Plan, shot.plan)
		if err != nil {
			return nil, fmt.Errorf("magmaToss[%d]: %w", index+1, err)
		}
		shot.projectileObjectID += uint32(2 * (index + 1))
		shot.retainedObjectID = shot.projectileObjectID + 1
		shot.toss = toss
		shot.run = &campaignNPCLobRun{}
		schedules = append(schedules, shot)
	}
	return schedules, nil
}

func (e campaignNPCLobSchedule) appendMagmaTicks(producers []raknet.ScheduledPacketProducer, landingDelay time.Duration) []raknet.ScheduledPacketProducer {
	profile := e.plan.Profile
	for tick := uint32(1); tick < profile.NumberOfTicks; tick++ {
		delay := time.Duration(tick) * profile.TickDuration
		step := campaignNPCMagmaStep{schedule: e, delay: delay}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: landingDelay + delay, Produce: step.produce})
	}
	effectDelay := time.Duration(profile.NumberOfTicks) * profile.TickDuration
	effectRemoval := campaignNPCMagmaStep{schedule: e, delay: effectDelay, isEffectRemoval: true}
	cleanupDelay := effectDelay + 3*time.Second
	cleanup := campaignNPCMagmaStep{schedule: e, delay: cleanupDelay, isFinal: true}
	return append(producers,
		raknet.ScheduledPacketProducer{Delay: landingDelay + effectDelay, Produce: effectRemoval.produce},
		raknet.ScheduledPacketProducer{Delay: landingDelay + cleanupDelay, Produce: cleanup.produce},
	)
}
