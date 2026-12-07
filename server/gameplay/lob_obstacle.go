package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
)

// Keep the original coefficients so the flight follows the same parabola up
// to its first contact. Moving blockers and bounces need a live flight owner.
func clipLobObstacles(mesh *navigation.Mesh, plan zoneability.TossPlan, volume sim.ProjectileVolume) (zoneability.TossPlan, error) {
	if mesh == nil || volume.Kind != sim.ProjectileVolumeSphere || plan.Lob.BounceCount != 0 {
		return plan, nil
	}
	for elapsed := time.Duration(0); elapsed < plan.Lob.Duration; {
		next := min(elapsed+abilityraknet.ProjectileCollisionTick, plan.Lob.Duration)
		start := game.Vec3(sim.LobPositionAt(plan.LaunchPosition, plan.Lob, elapsed))
		end := game.Vec3(sim.LobPositionAt(plan.LaunchPosition, plan.Lob, next))
		delta := end.Sub(start)
		length := delta.Length()
		if length == 0 {
			elapsed = next
			continue
		}
		contact, isHit, err := mesh.FirstStaticProjectileObstacleContact(
			navigation.Vec3(start), navigation.Vec3(delta.Scale(1/length)), length, volume,
		)
		if err != nil {
			return zoneability.TossPlan{}, fmt.Errorf("lobObstacle: %w", err)
		}
		if isHit {
			fraction := contact / length
			plan.Destination = sim.Position(start.Add(delta.Scale(fraction)))
			at := elapsed + time.Duration(float64(next-elapsed)*float64(fraction))
			plan.Lob.Duration = min(plan.Lob.Duration, max(time.Millisecond, at))
			return plan, nil
		}
		elapsed = next
	}
	return plan, nil
}
