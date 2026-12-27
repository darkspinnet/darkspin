package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/sim"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func isLaunchAimedShot(profile zonenpc.ActionProfile) bool {
	switch profile.AbilityName {
	case "CitadelBasicGunner_Shot", "CitadelBasicRanged_Bolt", "SawBladeShot",
		"CryosBasicFireWave", "NocturnaBasicRangedSilence", "PoisonSpit":
		return profile.IsProjectileLeadingTarget || profile.ProjectileMaximumLeadAngle > 0 ||
			profile.IsProjectileTrackingBetweenShots
	}
	return false
}

// Build 103 template 38 resolves the intercept after WaitUntilTime. Chunk 406
// measures the lead angle from the actor's facing before applying muzzle offsets.
func (e campaignNPCProjectileSchedule) prepareAimLocked(member *gameplayPeerSession, now time.Time) error {
	profile := e.plan.Profile
	if !isLaunchAimedShot(profile) || !e.isProjectileTrajectoryFound {
		return nil
	}
	source, isSourceFound := member.zone.NPCs().NPC(e.sourceObjectID)
	target, isTargetFound := member.campaignNPCAttackTarget(e.generation, e.sourceObjectID, e.target.ObjectID)
	if !isSourceFound || !isTargetFound {
		return nil
	}
	sample, err := e.runtime.registry.sampleNPCTargetLocked(member.zone, target, now)
	if err != nil {
		return fmt.Errorf("aimSample: %w", err)
	}
	origin := e.projectileSourcePosition
	aim := origin.Add(sample.Position.Sub(source.Plan.Position))
	if profile.IsProjectileLeadingTarget || profile.ProjectileMaximumLeadAngle > 0 {
		angle := profile.ProjectileMaximumLeadAngle
		if angle <= 0 {
			angle = 45
		}
		intercept := zonenpc.PredictFacingProjectileTarget(source.Plan.Position, source.Facing,
			sample.Position, sample.LinearVelocity, profile.ProjectileSpeed, angle)
		aim = origin.Add(intercept.Sub(source.Plan.Position))
	}
	if aim.Sub(origin).Length() < 0.0001 {
		if source.Facing.Length() == 0 {
			return nil
		}
		aim = origin.Add(source.Facing)
	}
	if profile.IsProjectilePiercing {
		aim = campaignNPCProjectileRangeEndpoint(origin, aim, profile.ProjectileDistance)
	}
	direction := zonegeometry.Direction(origin, aim)
	launch := origin.Add(direction.Scale(e.source.Plan.ActorFootprintRadius()))
	pose := sim.ProjectileLaunchPose{Position: sim.Position(launch), Direction: sim.Position(direction)}
	volume := e.runtime.program.ProjectileDefinition(profile.ProjectileNoun, 0).OtherVolume
	obstacle, err := predictProjectileObstacle(member.zone.Navigation(), pose.Position, pose.Direction,
		profile.ProjectileDistance, volume)
	if err != nil {
		return fmt.Errorf("aimObstacle: %w", err)
	}
	err = e.run.PrepareLaunch(pose, sim.Position(aim), obstacle)
	if err != nil {
		return fmt.Errorf("aimLaunch: %w", err)
	}
	return nil
}
