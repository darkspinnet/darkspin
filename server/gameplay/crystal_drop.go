package gameplay

import (
	"math"

	"github.com/darkspinnet/darkspin/server/sim"
)

func (e gameplayPeerSession) crystalDropDestination(source sim.Position) sim.Position {
	random := e.zone.DropRandom()
	if random == nil {
		return source
	}
	// Build 103 draws distance before direction and snaps the landing to the ground.
	distance := max(float32(0), e.deployedCampaignActorFootprintRadius()) + 1 + float32(random.Float64()*2)
	angle := random.Float64() * (2 * math.Pi)
	candidate := sim.Position{
		X: source.X + distance*float32(math.Cos(angle)),
		Y: source.Y + distance*float32(math.Sin(angle)),
		Z: source.Z,
	}
	projector := campaignDropProjector{mesh: e.zone.Navigation()}
	destination, isFound := projector.ProjectDropPosition(candidate)
	if !isFound {
		return source
	}
	return destination
}
