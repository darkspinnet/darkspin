package gameplay

import (
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneinteract "github.com/darkspinnet/darkspin/server/zone/interact"
	zoneloot "github.com/darkspinnet/darkspin/server/zone/loot"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
)

const campaignDNAPlacementClearance = float32(2.5)

func (e *gameplayPeerSession) fixtureDNADropDestination(source sim.Position, destination sim.Position, clearance float32) sim.Position {
	player := game.Vec3(e.playerPosition)
	if float32Hypot(destination.X-player.X, destination.Y-player.Y) > campaignDNAPlacementClearance {
		return destination
	}
	mesh := e.zone.Navigation()
	if mesh == nil {
		return destination
	}
	// Avoid throwing DNA across wreckage just to prevent immediate pickup.
	toward := campaignDropDestination(source, e.playerPosition)
	radius := campaignDNAPlacementClearance + 0.5
	dx := (toward.X - source.X) * radius / 2
	dy := (toward.Y - source.Y) * radius / 2
	for _, offset := range [3]game.Vec3{{X: -dy, Y: dx}, {X: dy, Y: -dx}, {X: dx, Y: dy}} {
		candidate := game.Vec3{X: player.X + offset.X, Y: player.Y + offset.Y, Z: player.Z}
		land, isDirect, err := zonenavigation.DirectMovementDestination(
			mesh, player, candidate, e.deployedCampaignNavigationRadius(),
		)
		if err != nil || !isDirect || land.Sub(candidate).Length() > 1 {
			continue
		}
		if float32Hypot(land.X-player.X, land.Y-player.Y) <= campaignDNAPlacementClearance ||
			float32Hypot(land.X-source.X, land.Y-source.Y) < max(clearance, campaignDNAPickupRadius) {
			continue
		}
		return sim.Position(land)
	}
	return destination
}

// Sample around the source for every drop. A fixed point toward the player
// can land under the hero, and reusing it piles up equipment and catalysts.
func (e *gameplayPeerSession) separatedCampaignDropDestination(
	source sim.Position, destination sim.Position, footprint, clearance float32,
) sim.Position {
	if e == nil || e.zone == nil || e.zone.Pickups() == nil || e.zone.DropRandom() == nil {
		return destination
	}
	pickups := e.zone.Pickups().Snapshots()
	// Reuse the build-103 DropStuffForObject ring sampler rather than giving
	// every item and catalyst the same player-directed compatibility point.
	placement, err := zoneloot.NewPlacement(source, footprint, e.zone.DropRandom())
	if err != nil {
		// Placement is cosmetic; retain the validated landing and its reward.
		return destination
	}
	projector := campaignDropProjector{mesh: e.zone.Navigation()}
	for attempt := 0; attempt < 32; attempt++ {
		candidate, placementErr := placement.Next(projector)
		if placementErr != nil {
			// A failed alternate must not discard a successfully rolled pickup.
			return destination
		}
		if clearance > 0 && float32Hypot(candidate.X-source.X, candidate.Y-source.Y) < clearance {
			continue
		}
		if isCampaignDropPositionClear(candidate, pickups) {
			return candidate
		}
	}
	// Keep the validated original destination if the local area has no room.
	return destination
}

func (e *gameplayPeerSession) obeliskDropDestination(source, sampled sim.Position) sim.Position {
	mesh := e.zone.Navigation()
	if mesh == nil || e.zone.Pickups() == nil {
		return sampled
	}
	player := game.Vec3(e.playerPosition)
	reach := campaignPickupAbilityRange + campaignPickupObjectFootprintRadius
	if float32Hypot(source.X-player.X, source.Y-player.Y) > 2*reach {
		return sampled
	}
	// Keep the ring sample when possible. Try nearby landings without drawing
	// from the random stream shared with subsequent reward rolls.
	toward := campaignDropDestination(source, e.playerPosition)
	dx, dy := source.X-toward.X, source.Y-toward.Y
	candidates := []game.Vec3{
		game.Vec3(sampled),
		{X: player.X + dx, Y: player.Y + dy, Z: player.Z},
		{X: player.X + dx - dy, Y: player.Y + dy + dx, Z: player.Z},
		{X: player.X + dx + dy, Y: player.Y + dy - dx, Z: player.Z},
		{X: player.X - dy, Y: player.Y + dx, Z: player.Z},
		{X: player.X + dy, Y: player.Y - dx, Z: player.Z},
	}
	pickups := e.zone.Pickups().Snapshots()
	for _, candidate := range candidates {
		if float32Hypot(candidate.X-player.X, candidate.Y-player.Y) > reach {
			continue
		}
		land, isDirect, err := zonenavigation.DirectMovementDestination(
			mesh, player, candidate, e.deployedCampaignNavigationRadius(),
		)
		if err != nil || !isDirect || float32Hypot(land.X-candidate.X, land.Y-candidate.Y) > 1 {
			continue
		}
		distance := float32Hypot(land.X-player.X, land.Y-player.Y)
		if distance < campaignPickupObjectFootprintRadius || distance > reach ||
			float32Hypot(land.X-source.X, land.Y-source.Y) < campaignPickupObjectFootprintRadius {
			continue
		}
		if isCampaignDropPositionClear(sim.Position(land), pickups) {
			return sim.Position(land)
		}
	}
	return sampled
}

func isCampaignDropPositionClear(destination sim.Position, pickups []zoneinteract.Pickup) bool {
	for _, pickup := range pickups {
		if pickup.Kind != zoneinteract.PickupEquipment && pickup.Kind != zoneinteract.PickupCrystal {
			continue
		}
		occupied := pickup.Position
		if !pickup.Flight.StartedAt.IsZero() {
			// New pickups still occupy their launch pose while in flight.
			// Reserve the landing now so the next drop cannot select it too.
			occupied = game.Vec3(pickup.Flight.Destination)
		}
		if math.Abs(float64(destination.Z-occupied.Z)) > 2 {
			continue
		}
		dx := destination.X - occupied.X
		dy := destination.Y - occupied.Y
		if dx*dx+dy*dy < 2.25 {
			return false
		}
	}
	return true
}
