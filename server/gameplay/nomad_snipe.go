package gameplay

import (
	"time"

	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// The caller holds the registry lock. Build 103's EnemyNeedsDebuff checks
// the authored search radius and the recipient's existing effect ownership.
func (e *gameplaySessionRegistry) nomadSnipeSlowPlanLocked(member *gameplayPeerSession,
	actor zonenpc.Snapshot, target zone.NPCTarget, at time.Time,
) (zonenpc.AttackPlan, bool) {
	radius := 15 + member.zone.NPCTargetSpatialRadius(target)
	if !actor.IsNomadSnipeSlowReady(at) || target.Position.Sub(actor.Plan.Position).LengthSquared() >= radius*radius {
		return zonenpc.AttackPlan{}, false
	}
	plan, err := zonenpc.PlanSnipeSlow(actor, target.ObjectID, target.Position, target.ActorFootprintRadius)
	if err != nil || e.isNativeIrreplaceableModifierBlocked(member, target.ObjectID, plan.Profile.ModifierGUID()) {
		return zonenpc.AttackPlan{}, false
	}
	return plan, true
}
