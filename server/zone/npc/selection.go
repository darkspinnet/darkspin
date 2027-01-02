package npc

import (
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
)

// SnapshotSelection identifies a narrow polling consumer. Filtering happens
// under the NPC lock before copying the large combat records into an output
// array. Results remain detached, ordered and current; no cache is retained.
type SnapshotSelection uint8

const (
	SelectFireVent SnapshotSelection = iota + 1
	SelectCryosGeyser
	SelectCryosMalfunction
	SelectCryosFungus
	SelectWarpTotem
	SelectTripMine
	SelectSilenceField
	SelectIdleAction
	SelectScenarioFixture
	SelectNativeSilence
	SelectPlayerAligned
	SelectDrifterAura
	SelectDrainerWarning
	SelectPackflyBoost
	SelectAffixPresentation
	SelectIntroductionEffect
)

func (e *Session) SelectedSnapshots(selection SnapshotSelection) []Snapshot {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.refreshAttributeMirrorsLocked()
	var snapshots []Snapshot
	for _, objectID := range e.objectIDs {
		if !e.matchesSnapshotSelection(objectID, selection) {
			continue
		}
		snapshots = append(snapshots, e.npcs[objectID])
	}
	return snapshots
}

// Read scalar map fields before copying a Snapshot. In particular, fixture
// polls reject ordinary actors without copying their combat state or profiles.
// The caller holds e.mu throughout selection and the detached result copy.
func (e *Session) matchesSnapshotSelection(objectID uint32, selection SnapshotSelection) bool {
	switch selection {
	case SelectFireVent:
		return game.IsFireVentFixtureNoun(e.npcs[objectID].Plan.NounName)
	case SelectCryosGeyser:
		return game.CryosGeyserHook(e.npcs[objectID].Plan.NounName, e.npcs[objectID].Plan.NPCProfile) != ""
	case SelectCryosMalfunction:
		return isCryosMalfunction(e.npcs[objectID].Plan.NounName, e.npcs[objectID].Plan.IsFixture)
	case SelectCryosFungus:
		return isCryosFungus(e.npcs[objectID].Plan.NounName, e.npcs[objectID].Plan.IsFixture)
	case SelectWarpTotem:
		return isWarpTotem(e.npcs[objectID].Plan.NounName, e.npcs[objectID].Plan.IsFixture)
	case SelectTripMine:
		return e.npcs[objectID].Plan.IsFixture && strings.EqualFold(e.npcs[objectID].Plan.NounName, "DEST_prefab_tnx_object_tripmine.Noun")
	case SelectSilenceField:
		return e.npcs[objectID].Plan.IsFixture && strings.EqualFold(e.npcs[objectID].Plan.NounName, "DEST_prefab_tnx_object_silenceField.Noun")
	case SelectIdleAction:
		if e.npcs[objectID].IsDefeated || e.npcs[objectID].Plan.IsFixture ||
			e.npcs[objectID].TargetObjectID == 0 || e.npcs[objectID].IsActionStarted {
			return false
		}
		npc := e.npcs[objectID]
		if npc.IsMutationAgent() && (npc.IsFirstActionStarted || npc.Plan.Introduction != SpawnIntroductionFloorWarp) {
			return false
		}
		return npc.IsScenarioAIEnabled() && !IsAgentHealingChild(npc.Plan) &&
			!IsArcturusTurret(npc.Plan) && !npc.IsNashiraSplitActive(time.Now()) &&
			!time.Now().Before(npc.actionRetryAt)
	case SelectScenarioFixture:
		if !e.npcs[objectID].Plan.IsFixture {
			return false
		}
		npc := e.npcs[objectID]
		return npc.IsScenarioControlled()
	case SelectNativeSilence:
		return !e.npcs[objectID].IsDefeated && !e.npcs[objectID].IsBirthPending && NativePassiveAura(e.npcs[objectID].Plan) == "CitadelSpecialTwo_SilenceAura"
	case SelectPlayerAligned:
		return !e.npcs[objectID].IsDefeated && !e.npcs[objectID].IsBirthPending && e.npcs[objectID].Faction == FactionPlayerAligned
	case SelectDrifterAura:
		source := e.npcs[objectID]
		return source.IsPublished && !source.IsBirthPending && !source.IsDefeated && source.HitPoint > 0 &&
			source.Faction == FactionNonPlayerAligned && !source.Plan.IsIntroductionHidden && HasDrifterAura(source.Plan)
	case SelectDrainerWarning:
		return e.npcs[objectID].DrainerWarningStage() != 0
	case SelectPackflyBoost:
		return e.npcs[objectID].PackflyBoostEffectName() != ""
	case SelectAffixPresentation:
		source, now := e.npcs[objectID], time.Now()
		return source.IsAffixPresentationActive(AffixPresentationResurrection, now) ||
			source.IsAffixPresentationActive(AffixPresentationReflective, now) ||
			source.IsAffixPresentationActive(AffixPresentationShifted, now)
	case SelectIntroductionEffect:
		return e.npcs[objectID].IntroductionEffect(time.Now()) != ""
	default:
		return false
	}
}

// ActorSnapshot contains only the live geometry and target state needed by
// contacts and combat-presence polling, without profiles, affixes or timelines.
type ActorSnapshot struct {
	ObjectID                        uint32
	Position                        game.Vec3
	FootprintRadius                 float32
	HitPoint                        float32
	Faction                         Faction
	TargetObjectID                  uint32
	IsPublished                     bool
	IsFixture                       bool
	IsInvisibleToSecurityTeleporter bool
}

// LiveActorSnapshots preserves LiveSnapshots' defeat/birth filtering. In
// particular, unpublished actors and zero-health actors retain their semantics
// at the consuming feature, rather than being silently filtered here.
func (e *Session) LiveActorSnapshots() []ActorSnapshot {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.refreshAttributeMirrorsLocked()
	actors := make([]ActorSnapshot, 0, len(e.objectIDs))
	for _, objectID := range e.objectIDs {
		if e.npcs[objectID].IsDefeated || e.npcs[objectID].IsBirthPending {
			continue
		}
		actors = append(actors, ActorSnapshot{
			ObjectID: objectID, Position: e.npcs[objectID].Plan.Position, FootprintRadius: e.npcs[objectID].Plan.NPCProfile.FootprintRadius,
			HitPoint: e.npcs[objectID].HitPoint, Faction: e.npcs[objectID].Faction, TargetObjectID: e.npcs[objectID].TargetObjectID,
			IsPublished: e.npcs[objectID].IsPublished, IsFixture: e.npcs[objectID].Plan.IsFixture,
			IsInvisibleToSecurityTeleporter: e.npcs[objectID].IsInvisibleToSecurityTeleporter,
		})
	}
	return actors
}

// TargetSnapshot is the detached hostile-candidate view used by player AI.
// Pending births keep the existing publication-based targeting semantics.
type TargetSnapshot struct {
	ObjectID       uint32
	Position       game.Vec3
	Radius         float32
	TargetObjectID uint32
	HealthRatio    float32
	IsDestructible bool
	IsPriority     bool
}

func (e *Session) TargetSnapshots() []TargetSnapshot {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.refreshAttributeMirrorsLocked()
	var targets []TargetSnapshot
	for _, objectID := range e.objectIDs {
		if !e.npcs[objectID].IsPublished || e.npcs[objectID].IsDefeated || e.npcs[objectID].HitPoint <= 0 ||
			e.npcs[objectID].Faction != FactionNonPlayerAligned || e.npcs[objectID].IsSpawnStealthActive || !e.npcs[objectID].Plan.NPCProfile.IsTargetable {
			continue
		}
		npc := e.npcs[objectID]
		if npc.IsFullyShielded() {
			continue
		}
		targets = append(targets, TargetSnapshot{ObjectID: npc.Plan.ObjectID, Position: npc.Plan.Position,
			Radius: npc.Plan.ActorFootprintRadius(), TargetObjectID: npc.TargetObjectID,
			HealthRatio:    npc.HitPoint / max(float32(1), npc.Plan.NPCProfile.HitPoint),
			IsDestructible: npc.Plan.IsFixture || npc.Plan.NPCProfile.NounType == game.NounTypeDestructibleOrnament,
			IsPriority:     npc.Plan.IsElite || npc.Plan.IsCaptain || npc.Plan.IsBoss,
		})
	}
	return targets
}
