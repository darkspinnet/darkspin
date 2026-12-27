package gameplay

import (
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/zone"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const projectileGravityInterval = 250 * time.Millisecond

func (e campaignNPCActionRuntime) pullProjectilesLocked(world *zone.Zone, field zonenpc.Snapshot,
	center game.Vec3, radius, force float32, now time.Time,
) ([][]byte, error) {
	if field.Faction == zonenpc.FactionUnknown || radius <= 0 {
		return nil, nil
	}
	type mover struct {
		run        *abilityraknet.ProjectileRun
		burst      *abilityraknet.BurstRun
		shot       abilityraknet.ProjectileSnapshot
		isHeroShot bool
	}
	runs := make(map[uint32]mover)
	for _, member := range e.registry.sessions {
		if member.zone != world {
			continue
		}
		for id, run := range member.campaignNPCProjectiles {
			runs[id] = mover{run: run}
		}
		if field.Faction == zonenpc.FactionPlayerAligned {
			continue
		}
		if member.fireTempestActive != nil {
			for id, run := range member.fireTempestActive.fireballs {
				runs[id] = mover{run: run, isHeroShot: true}
			}
		}
		for _, burst := range member.heroBurstAttacks {
			if !burst.IsSwept() {
				continue
			}
			for _, shot := range burst.Snapshots(now) {
				runs[shot.ObjectID] = mover{burst: burst, shot: shot, isHeroShot: true}
			}
		}
		for id, run := range member.sageAttacks {
			owner := e.registry.projectileRetirements[run]
			if owner != nil && owner.isAdmitted && owner.isPublished && !owner.isRetired && !owner.isRetirementPending {
				runs[id] = mover{run: run, isHeroShot: true}
			}
		}
	}
	var packets [][]byte
	fieldRadius := field.Plan.ActorFootprintRadius()
	for id, projectile := range runs {
		shot := projectile.shot
		if projectile.run != nil {
			shot = projectile.run.Snapshot(now)
		}
		if !shot.IsActive || shot.IsFrozen || shot.RemainingDistance <= 0 {
			continue
		}
		if !projectile.isHeroShot {
			faction := world.NPCs().Faction(shot.SourceObjectID)
			if faction == zonenpc.FactionUnknown || faction == field.Faction {
				continue
			}
		}
		// Build 103 0x9bee82 uses planar separation and subtracts both footprints.
		offset := center.Sub(game.Vec3(shot.Position))
		distance := float32(math.Hypot(float64(offset.X), float64(offset.Y)))
		shotRadius := e.program.NounPhysics[shot.ProjectileNoun].FootprintRadius
		gap := max(float32(0), distance-fieldRadius-shotRadius)
		if gap >= radius {
			continue
		}
		acceleration := force * ((radius - gap) / radius)
		var added [][]byte
		var err error
		if projectile.burst != nil {
			added, err = projectile.burst.ApplyGravity(shot, now, sim.Position(center), acceleration, projectileGravityInterval)
		} else {
			added, err = projectile.run.ApplyGravity(now, sim.Position(center), acceleration, projectileGravityInterval)
		}
		if err != nil {
			return packets, fmt.Errorf("projectileGravity[%d]: %w", id, err)
		}
		packets = append(packets, added...)
	}
	return packets, nil
}
