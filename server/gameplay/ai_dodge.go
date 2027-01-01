package gameplay

import (
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
)

type orcusAttackArea struct {
	actionGeneration uint64
	until            time.Time
	origin           game.Vec3
	facing           game.Vec3
	radius           float32
	angle            float32
}

func (e gameplayPendingRuntime) botOrcusAreaLocked(member *gameplayPeerSession, now time.Time) orcusAttackArea {
	if !member.binding.IsServerBot || member.binding.Mode != game.ModeChain || member.zone == nil {
		return orcusAttackArea{}
	}
	for _, owner := range e.registry.sessions {
		if owner.zone != member.zone {
			continue
		}
		for id, state := range owner.campaignNPCOrcusStates {
			area := state.area
			if !now.Before(area.until) || !owner.isCampaignNPCSourceGenerationActive(owner.generation, id, area.actionGeneration) ||
				!owner.isCampaignNPCActionActiveAt(owner.generation, id, now) {
				continue
			}
			// Ground Slam stays at the cast point. Disease Cone samples Orcus's facing on each pulse.
			if area.angle < 360 {
				boss, isFound := member.zone.NPCs().NPC(id)
				if !isFound {
					continue
				}
				area.origin, area.facing = boss.Plan.Position, boss.Facing
			}
			return area
		}
	}
	return orcusAttackArea{}
}

func (e orcusAttackArea) contains(member *gameplayPeerSession, position raknet.Vector3) bool {
	if e.radius <= 0 {
		return false
	}
	target := zone.NPCTarget{Position: game.Vec3(position), ActorFootprintRadius: member.deployedCampaignActorFootprintRadius()}
	return isCampaignConeTarget(e.origin, e.facing, target, e.radius, e.angle)
}

func (e orcusAttackArea) escapeGoal(member *gameplayPeerSession) raknet.Vector3 {
	position := member.playerPosition
	origin := raknet.Vector3(e.origin)
	origin.Z = position.Z
	dx, dy := position.X-origin.X, position.Y-origin.Y
	distance := float32(math.Hypot(float64(dx), float64(dy)))
	outward := e.radius + member.deployedCampaignActorFootprintRadius() - distance
	if e.angle < 360 {
		// Leave through the nearer side of the cone when that is shorter than backing out.
		side := 1.0
		if e.facing.X*dy-e.facing.Y*dx < 0 {
			side = -1
		}
		edge := math.Atan2(float64(e.facing.Y), float64(e.facing.X)) + side*float64(e.angle)*math.Pi/360
		sine, cosine := math.Sincos(edge)
		nx, ny := float32(-side*sine), float32(side*cosine)
		lateral := -(dx*nx + dy*ny)
		if lateral < outward {
			position.X += nx * (lateral + 2)
			position.Y += ny * (lateral + 2)
			return position
		}
	}
	return playerAIFlee(position, origin, outward+2)
}

// Read projectile motion without consuming collision samples or changing the
// simulation. NPC attacks may be owned by any peer in the shared zone.
func (e gameplayPendingRuntime) playerAIDodgeGoalLocked(
	member gameplayPeerSession, now time.Time,
) (raknet.Vector3, bool) {
	projectiles := make([]abilityraknet.ProjectileSnapshot, 0)
	for _, candidate := range e.registry.sessions {
		if candidate.binding.GameID != member.binding.GameID || candidate.zone != member.zone {
			continue
		}
		for _, run := range candidate.campaignNPCProjectiles {
			projectiles = append(projectiles, run.Snapshot(now))
		}
		if member.binding.Mode != game.ModeArena || candidate.binding.Team == member.binding.Team {
			continue
		}
		for _, run := range candidate.sageAttacks {
			projectiles = append(projectiles, run.Snapshot(now))
		}
		for _, run := range candidate.heroProjectileRuns {
			if run != nil && run.projectile != nil {
				projectiles = append(projectiles, run.projectile.Snapshot(now))
			}
		}
		for _, run := range candidate.heroBurstAttacks {
			projectiles = append(projectiles, run.Snapshots(now)...)
		}
		for _, attack := range candidate.fieldMedicDroneAttacks {
			projectiles = append(projectiles, attack.Snapshot(now))
		}
		if candidate.fireTempestActive != nil {
			for _, flight := range candidate.fireTempestActive.fireballs {
				projectiles = append(projectiles, flight.Snapshot(now))
			}
		}
	}
	goal := member.playerPosition
	soonest := float32(0.8)
	selectedID := uint32(0)
	clearance := member.deployedCampaignFootprintRadius() + 1.5
	for _, projectile := range projectiles {
		if !projectile.IsActive || projectile.IsFrozen || projectile.Speed <= 0 ||
			projectile.SourceObjectID == member.deployedObjectID {
			continue
		}
		vx := projectile.Direction.X * projectile.Speed
		vy := projectile.Direction.Y * projectile.Speed
		speedSquared := vx*vx + vy*vy
		if speedSquared < 0.01 {
			continue
		}
		dx := member.playerPosition.X - projectile.Position.X
		dy := member.playerPosition.Y - projectile.Position.Y
		arrival := (dx*vx + dy*vy) / speedSquared
		if arrival < 0 || arrival > soonest ||
			arrival*projectile.Speed > projectile.RemainingDistance ||
			time.Duration(float64(arrival)*float64(time.Second)) > projectile.RemainingFlightDuration {
			continue
		}
		missX, missY := dx-vx*arrival, dy-vy*arrival
		height := member.playerPosition.Z - (projectile.Position.Z + projectile.Direction.Z*projectile.Speed*arrival)
		if missX*missX+missY*missY > clearance*clearance || math.Abs(float64(height)) > 3 {
			continue
		}
		if selectedID != 0 && arrival == soonest && projectile.ObjectID >= selectedID {
			continue
		}
		speed := float32(math.Sqrt(float64(speedSquared)))
		nx, ny := -vy/speed, vx/speed
		if dx*nx+dy*ny < 0 {
			nx, ny = -nx, -ny
		}
		// Move perpendicular to the incoming path, away from its centerline.
		goal = raknet.Vector3{X: member.playerPosition.X + nx*(clearance+1),
			Y: member.playerPosition.Y + ny*(clearance+1), Z: member.playerPosition.Z}
		soonest, selectedID = arrival, projectile.ObjectID
	}
	return goal, selectedID != 0
}

func playerAIStrafeGoal(source, target raknet.Vector3, isLeft bool) raknet.Vector3 {
	dx, dy := source.X-target.X, source.Y-target.Y
	distance := float32(math.Sqrt(float64(dx*dx + dy*dy)))
	if distance < 0.1 {
		return source
	}
	angle := float64(min(float32(0.25), 2/distance))
	if !isLeft {
		angle = -angle
	}
	sine, cosine := math.Sincos(angle)
	return raknet.Vector3{X: target.X + dx*float32(cosine) - dy*float32(sine),
		Y: target.Y + dx*float32(sine) + dy*float32(cosine), Z: source.Z}
}
