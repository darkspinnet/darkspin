package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const blockedPositionRange = 2

// Build 103 chunks 25, 415, 700 and 940 inherit projectile template 38's
// IsAbleToHit. Laser Zone and Twin Laser use the native default at 9DD8CD.
func isNPCShotObstructed(world *zone.Zone, source zonenpc.Snapshot, target zone.NPCTarget, profile zonenpc.ActionProfile) bool {
	switch profile.AbilityName {
	case "GhostlyBolt", "SawBladeShot", "ZelemBasicRanged", "CitadelBasicRanged_Bolt", "CitadelSpecialThree_LaserZone":
	case "TwinLaser":
		if zonenpc.ArcturusRank(source.Plan.NounName) == 0 {
			return false
		}
	default:
		return false
	}
	return campaignNPCWithinStopDistance(source.Plan, target.Position, target.ActorFootprintRadius, profile) &&
		!isNPCPositionSightClear(world, source, target.Position)
}

func (e campaignNPCPursuitRuntime) approachForSight(packet raknet.Packet, sessionKey string, generation, timestamp uint64,
	world *zone.Zone, source zonenpc.Snapshot, target zone.NPCTarget, profile zonenpc.ActionProfile, resume campaignNPCArrival,
) ([][]byte, error) {
	id := source.Plan.ObjectID
	sightRange, err := zoneaction.NPCStopDistance(profile.Range, source.Plan.ActorFootprintRadius(), target.ActorFootprintRadius)
	if err != nil {
		return nil, fmt.Errorf("sightRange: %w", err)
	}
	// Retain the server's close approach for Laser Zone, but stop as soon
	// as cover clears. The cast keeps its original range on reselection.
	profile.Range = 1
	action, err := campaignNPCActionWithProfile(source.Plan, target.ObjectID, target.Position, profile, target.ActorFootprintRadius)
	if err != nil {
		return nil, fmt.Errorf("sightPlan: %w", err)
	}
	if !action.IsPursuitNeeded || profile.MovementSpeed <= 0 {
		world.NPCs().ReleaseBlockedPursuit(id, source.ActionOwner, source.ActionGeneration, e.now().Add(500*time.Millisecond))
		return nil, nil
	}
	packets, err := npcraknet.Pursuit(action)
	if err != nil {
		return nil, fmt.Errorf("sightMove: %w", err)
	}
	e.sightRange = sightRange
	err = e.scheduleActionCorrection(packet, sessionKey, generation, source.ActionGeneration, id, 0,
		timestamp, target.Position, timestamp, action.Profile, resume, e.now(), false, false, nil)
	if err != nil {
		return nil, fmt.Errorf("sightSchedule: %w", err)
	}
	return packets, nil
}

// Both position scripts recheck sight after each MoveToObject yield.
func npcPositionStopDistance(world *zone.Zone, source zonenpc.Snapshot, target zone.NPCTarget, profile zonenpc.ActionProfile) float32 {
	var stanceRange float32
	switch profile.AbilityName {
	case "CitadelSpecificFour_Bolt":
		stanceRange = blastopodAttackDistance
	case "NomadShielderPositionForAttack":
		shield, isFound := zonenpc.NomadShielderDirectionalShieldProfile(source.Plan)
		if !isFound {
			return profile.Range
		}
		stanceRange = shield.Range
	default:
		return profile.Range
	}
	if campaignNPCSurfaceDistance(source.Plan, target.Position, target.ActorFootprintRadius) > stanceRange ||
		!isNPCPositionSightClear(world, source, target.Position) {
		return profile.Range
	}
	return stanceRange + source.Plan.ActorFootprintRadius() + target.ActorFootprintRadius
}

// Build 103 9D7580 returns half extents. 9E4C10 halves them again and
// raises both endpoints by the caster's center height.
func isNPCPositionSightClear(world *zone.Zone, source zonenpc.Snapshot, target game.Vec3) bool {
	footprint := source.Plan.NPCProfile.ActorFootprint
	if footprint == nil || world == nil || world.Navigation() == nil {
		return true
	}
	scale := source.Plan.RuntimeObjectScale()
	lower, upper, isValid := footprint.ProjectileBounds(scale)
	if !isValid {
		return true
	}
	extent := upper.Sub(lower).Scale(0.25)
	if footprint.SizeClass != 0 && footprint.Extents.Y > 0 {
		extent.Y = footprint.Extents.Y * scale * 0.25
	}
	height := footprint.ProjectileCenterHeight(scale, (upper.Z+lower.Z)*0.5)
	start := source.Plan.Position
	start.Z += height
	target.Z += height
	return world.Navigation().IsSightClear(navigation.Vec3(start), navigation.Vec3(target),
		navigation.Vec3(source.Facing), navigation.Vec3(extent))
}
