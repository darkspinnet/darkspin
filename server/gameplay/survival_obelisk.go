package gameplay

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/zone"
	"github.com/darkspinnet/darkspin/server/zone/object"
	objectraknet "github.com/darkspinnet/darkspin/server/zone/object/raknet103"
)

func (e campaignPreparation) survivalObelisks(ctx context.Context, registry *game.CampaignScriptRegistry,
	level string, mesh *navigation.Mesh) ([]game.CampaignScriptObject, error) {
	if mesh == nil {
		return nil, fmt.Errorf("survival navigation missing for %s", level)
	}
	center := zone.SurvivalCenter(level)
	radius := float32(19)
	if strings.EqualFold(level, "test_survivor_arena") {
		radius = 16
	}
	positions := []game.Vec3{center, center}
	for ; radius >= 11; radius-- {
		positions[0].X, positions[1].X = center.X-radius, center.X+radius
		left, isLeftGround := mesh.RollingGround(navigation.Vec3(positions[0]), 3)
		right, isRightGround := mesh.RollingGround(navigation.Vec3(positions[1]), 3)
		if isLeftGround && isRightGround {
			positions[0].Z, positions[1].Z = left, right
			break
		}
	}
	if radius < 11 {
		return nil, fmt.Errorf("survival obelisk ground missing for %s", level)
	}
	objects, err := e.setup.SurvivalObelisks(ctx, registry, positions)
	if err != nil {
		return nil, fmt.Errorf("survivalObelisks: %w", err)
	}
	return objects, nil
}

// Snapshot spent uses once. An obelisk still playing its animation at 5:00
// becomes available after retirement, while unused charges never stack.
func (e *campaignClockRun) refreshSurvivalObelisks(member gameplayPeerSession, progress *zone.Survival) error {
	world := member.zone
	if !progress.IsRefreshStarted {
		for _, use := range world.Script().SnapshotUses() {
			if use.Invocation.CallbackName == "InteractHealthObelisk" {
				progress.PendingObeliskIDs = append(progress.PendingObeliskIDs, use.Invocation.TargetObjectID)
			}
		}
		progress.IsRefreshStarted = true
		world.CommitSurvival(*progress)
	}
	if len(progress.PendingObeliskIDs) == 0 {
		return nil
	}
	for _, plan := range world.ScriptObjectPlans() {
		publication, err := object.PublishScript(plan)
		if err != nil {
			return fmt.Errorf("obeliskPlan: %w", err)
		}
		index := slices.Index(progress.PendingObeliskIDs, publication.ObjectID)
		if index < 0 {
			continue
		}
		packets, err := objectraknet.Script(plan)
		if err != nil {
			return fmt.Errorf("obeliskRefresh: %w", err)
		}
		if !world.Script().RechargeHealthObelisk(publication.ObjectID) {
			continue
		}
		progress.PendingObeliskIDs = slices.Delete(slices.Clone(progress.PendingObeliskIDs), index, index+1)
		world.CommitSurvival(*progress)
		for key, peer := range e.registry.sessions {
			if peer.zone != world || !peer.stage.IsDungeon() || !peer.dungeonSetup.IsCommitted() || peer.isRejoinPending {
				continue
			}
			peer.queueCampaignPackets(packets)
			e.registry.sessions[key] = peer
		}
	}
	return nil
}
