package ability

import (
	"slices"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// TargetReader is the hostile-object view consumed by the shared ability
// geometry. An Arena implementation projects player objects into this view;
// their resources remain owned by the player squad, never an NPC session.
type TargetReader interface {
	NPC(uint32) (zonenpc.Snapshot, bool)
	LiveSnapshots() []zonenpc.Snapshot
}

// CampaignTargets excludes noncombatants from attack selection and collision
// while leaving their movement and support actions in the NPC session.
type CampaignTargets struct {
	*zonenpc.Session
}

func (e CampaignTargets) NPC(id uint32) (zonenpc.Snapshot, bool) {
	target, isFound := e.Session.NPC(id)
	if !isFound || target.Plan.NPCProfile.IsNonCombatant {
		return zonenpc.Snapshot{}, false
	}
	return target, true
}

func (e CampaignTargets) LiveSnapshots() []zonenpc.Snapshot {
	return slices.DeleteFunc(e.Session.LiveSnapshots(), func(target zonenpc.Snapshot) bool {
		return target.Plan.NPCProfile.IsNonCombatant
	})
}

// LiveSnapshotsNear is LiveSnapshots limited to actors around center. Without
// it, the embedded session would answer and include the noncombatants.
func (e CampaignTargets) LiveSnapshotsNear(center game.Vec3, radius float32) []zonenpc.Snapshot {
	return slices.DeleteFunc(e.Session.LiveSnapshotsNear(center, radius), func(target zonenpc.Snapshot) bool {
		return target.Plan.NPCProfile.IsNonCombatant
	})
}

// IsHostileTarget is the shared live-target boundary for hero attack selection,
// admission and impact. Visibility and authored targeting exceptions remain
// owned by their existing ability and NPC policies.
func IsHostileTarget(target zonenpc.Snapshot) bool {
	return !target.Plan.NPCProfile.IsNonCombatant && target.Plan.ObjectID != 0 && target.IsPublished && !target.IsBirthPending &&
		!target.IsDefeated && target.HitPoint > 0 && target.Faction == zonenpc.FactionNonPlayerAligned
}

// IsDamageableTarget applies build 103's damageableObjectTypes before hostile validation.
func IsDamageableTarget(target zonenpc.Snapshot) bool {
	switch target.Plan.NPCProfile.NounType {
	case game.NounTypeCreature, game.NounTypeVehicle, game.NounTypeDestructibleOrnament:
		return IsHostileTarget(target)
	case 0:
		return !target.Plan.IsFixture && IsHostileTarget(target)
	default:
		return false
	}
}

type DamageTargets interface {
	TargetReader
	Hit(zonenpc.HitRequest) (zonenpc.DamageResult, error)
}

type RecentDamageReader interface {
	RecentDamage(uint32, time.Time) float32
}
