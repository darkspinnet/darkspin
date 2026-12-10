package gameplay

import (
	"slices"
	"time"

	"github.com/darkspinnet/darkspin/server/chat"
	"github.com/darkspinnet/darkspin/server/game"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const maximumRecentFightCount = 4
const maximumFightSampleCount = 32
const maximumFightHistoryCount = 512

// Registry ownership survives ship transitions and transport replacement. No
// zone, NPC, or client-memory references are retained by historical records.
type recentFightHistory struct {
	updatedAt  time.Time
	nextPollAt time.Time
	fights     []chat.BugFight
}

// All history mutations share the gameplay registry lock with combat.
func (e *gameplaySessionRegistry) fightHistoryLocked(userID uint64, at time.Time) *recentFightHistory {
	if e.fightHistories == nil {
		e.fightHistories = make(map[uint64]*recentFightHistory)
	}
	history := e.fightHistories[userID]
	if history != nil {
		history.updatedAt = at
		return history
	}
	if len(e.fightHistories) >= maximumFightHistoryCount {
		oldestID := uint64(0)
		oldestAt := at
		for candidateID, candidate := range e.fightHistories {
			if oldestID == 0 || candidate.updatedAt.Before(oldestAt) {
				oldestID, oldestAt = candidateID, candidate.updatedAt
			}
		}
		delete(e.fightHistories, oldestID)
	}
	history = &recentFightHistory{updatedAt: at}
	e.fightHistories[userID] = history
	return history
}

func (e *gameplaySessionRegistry) pollFightHistoryLocked(member *gameplayPeerSession, at time.Time) {
	if member.zone == nil || member.binding.IsServerBot || member.binding.UserID == 0 || member.binding.Mode != game.ModeChain {
		return
	}
	history := e.fightHistoryLocked(member.binding.UserID, at)
	if at.Before(history.nextPollAt) {
		return
	}
	history.nextPollAt = at.Add(time.Second)
	leader, isLeaderFound := member.zone.Boss().LeaderPlan()
	if !isLeaderFound {
		return
	}
	npc, isFound := member.zone.NPCs().NPC(leader.ObjectID)
	if !isFound || !npc.IsPublished {
		return
	}
	observeRecentFight(history, member, npc, at)
}

func (e *gameplaySessionRegistry) recordFightDamageLocked(member *gameplayPeerSession, npc zonenpc.Snapshot, result zonenpc.DamageResult, at time.Time) {
	if e == nil || member.zone == nil || (!npc.Plan.IsBoss && !npc.Plan.IsCaptain) || member.binding.Mode != game.ModeChain {
		return
	}
	// A co-op hit is shared encounter evidence, regardless of who dealt it.
	observedUserIDs := make([]uint64, 0, game.MaxGamePlayers)
	for _, observer := range e.sessions {
		if observer.zone != member.zone || observer.binding.IsServerBot || observer.binding.UserID == 0 {
			continue
		}
		if slices.Contains(observedUserIDs, observer.binding.UserID) {
			continue
		}
		observedUserIDs = append(observedUserIDs, observer.binding.UserID)
		history := e.fightHistoryLocked(observer.binding.UserID, at)
		fight := observeRecentFight(history, &observer, npc, at)
		if fight.HitCount == 0 && fight.FirstObservedAt.Equal(at) {
			fight.FirstHitPoint = result.PreviousHealth
		}
		fight.HitCount++
		fight.TotalDamage += float64(result.Damage)
		fight.AbsorbedDamage += float64(result.AbsorbedDamage)
		if result.IsDamageImmune {
			fight.ImmuneHitCount++
		}
		if result.IsDefeated && npc.IsDefeated && fight.DefeatingHit == nil {
			fight.DefeatingHit = &chat.BugFightHit{
				PreviousHitPoint: result.PreviousHealth, Damage: result.Damage, AbsorbedDamage: result.AbsorbedDamage,
			}
		}
		if result.Damage > 0 || result.AbsorbedDamage > 0 {
			if fight.FirstDamageAt.IsZero() {
				fight.FirstDamageAt = at
			}
			fight.LastDamageAt = at
		}
	}
}

func observeRecentFight(history *recentFightHistory, member *gameplayPeerSession, npc zonenpc.Snapshot, at time.Time) *chat.BugFight {
	encounterID := member.zone.CompletionID()
	index := slices.IndexFunc(history.fights, func(fight chat.BugFight) bool {
		return fight.EncounterID == encounterID && fight.ObjectID == npc.Plan.ObjectID && fight.NounName == npc.Plan.NounName
	})
	if index < 0 {
		binding := member.binding
		fight := chat.BugFight{
			Mission: chat.BugMission{Label: bugMissionLabel(binding), Asset: binding.Level,
				Mode: bugModeName(binding.Mode), Index: binding.ChainLevelIndex, Difficulty: binding.Difficulty},
			RunSeed: binding.RunSeed, GameID: binding.GameID, EncounterID: encounterID,
			ObjectID: npc.Plan.ObjectID, NounName: npc.Plan.NounName, DisplayName: npc.Plan.BossIdentity.DisplayName,
			MarkerSetName: npc.Plan.MarkerSetName, Position: vec3(npc.Plan.Position),
			IsBoss: npc.Plan.IsBoss, IsCaptain: npc.Plan.IsCaptain,
			IsReplayRandomized: binding.IsReplayRandomized, IsNoReplay: binding.IsNoReplay,
			IsGodModeEnabled: member.isGodModeEnabled, PartyCount: binding.CombatParticipantCount,
			HeroLevel: binding.AvatarLevel, NPCRank: npc.Plan.NPCProfile.NPCRank, NPCType: npc.Plan.NPCProfile.NPCType,
			PreModifierMaximumHitPoint: npc.Plan.NPCProfile.BaseHitPoint,
			FirstMaximumHitPoint:       npc.Plan.NPCProfile.HitPoint, FirstObservedAt: at,
			FirstHitPoint: npc.HitPoint,
		}
		for _, name := range npc.Plan.BossIdentity.AffixNames {
			if name != "" {
				fight.AffixNames = append(fight.AffixNames, name)
			}
		}
		// Field captains have their own quota so they cannot evict a recent
		// end-of-mission boss or captain.
		count := 0
		for previousIndex := len(history.fights) - 1; previousIndex >= 0; previousIndex-- {
			if history.fights[previousIndex].IsBoss != fight.IsBoss {
				continue
			}
			count++
			if count == maximumRecentFightCount {
				history.fights = slices.Delete(history.fights, previousIndex, previousIndex+1)
				break
			}
		}
		history.fights = append(history.fights, fight)
		index = len(history.fights) - 1
	}
	fight := &history.fights[index]
	if !fight.DefeatedAt.IsZero() && npc.IsDefeated {
		// Do not let an idle corpse replace the fight's final HP samples.
		return fight
	}
	if !npc.IsDefeated {
		fight.DefeatedAt = time.Time{}
		fight.DefeatingHit = nil
	}
	fight.LastObservedAt = at
	fight.HitPoint, fight.MaximumHitPoint = npc.HitPoint, npc.Plan.NPCProfile.HitPoint
	fight.IsGodModeEnabled = fight.IsGodModeEnabled || member.isGodModeEnabled
	fight.PartyCount = member.binding.CombatParticipantCount
	if member.deployedCreatureIndex < uint32(len(member.binding.Creatures)) {
		fight.HeroName = member.binding.Creatures[member.deployedCreatureIndex].Name
	}
	if npc.IsDefeated && fight.DefeatedAt.IsZero() {
		fight.DefeatedAt = at
	}
	// Retain at most one ordinary sample per second, but preserve terminal HP.
	if len(fight.Samples) == 0 || at.Sub(fight.Samples[len(fight.Samples)-1].ObservedAt) >= time.Second ||
		(npc.IsDefeated && !fight.Samples[len(fight.Samples)-1].IsDefeated) {
		fight.Samples = append(fight.Samples, chat.BugFightSample{ObservedAt: at,
			HitPoint: npc.HitPoint, MaximumHitPoint: npc.Plan.NPCProfile.HitPoint, IsDefeated: npc.IsDefeated})
		if len(fight.Samples) > maximumFightSampleCount {
			fight.Samples = slices.Delete(fight.Samples, 0, 1)
		}
	}
	return fight
}

func (e *gameplaySessionRegistry) recentFightsLocked(userID uint64) []chat.BugFight {
	history := e.fightHistories[userID]
	if history == nil {
		return nil
	}
	fights := slices.Clone(history.fights)
	for index := range fights {
		fights[index].AffixNames = slices.Clone(fights[index].AffixNames)
		fights[index].Samples = slices.Clone(fights[index].Samples)
		if fights[index].DefeatingHit != nil {
			hit := *fights[index].DefeatingHit
			fights[index].DefeatingHit = &hit
		}
	}
	return fights
}
