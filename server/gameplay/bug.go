package gameplay

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/chat"
	"github.com/darkspinnet/darkspin/server/game"
	zonemember "github.com/darkspinnet/darkspin/server/zone/member"
	zonepopulation "github.com/darkspinnet/darkspin/server/zone/population"
)

func (e *gameplaySessionRegistry) BugContext(
	ctx context.Context, req chat.BugContextRequest,
) (chat.BugContext, error) {
	err := ctx.Err()
	if err != nil {
		return chat.BugContext{}, fmt.Errorf("bugContextCheck: %w", err)
	}
	result := chat.BugContext{
		CapturedAt: time.Now().UTC(), UserID: req.Sender.ID,
		UserName: req.Sender.Name, GameID: req.GameID,
	}
	if e == nil {
		return result, nil
	}
	e.mutex.RLock()
	defer e.mutex.RUnlock()
	result.RecentFights = e.recentFightsLocked(uint64(req.Sender.ID))
	for _, peerSession := range e.sessions {
		if peerSession.binding.UserID != uint64(req.Sender.ID) ||
			(req.GameID != 0 && peerSession.binding.GameID != req.GameID) {
			continue
		}
		result, err = bugContextForSession(result, peerSession)
		if err != nil {
			return result, fmt.Errorf("bugSession: %w", err)
		}
		for _, bot := range e.sessions {
			if !bot.binding.IsServerBot || bot.binding.Mode != game.ModeChain ||
				bot.binding.GameID != peerSession.binding.GameID ||
				bot.binding.BotOwnerUserID != peerSession.binding.UserID || bot.zone == nil ||
				bot.deployedCreatureIndex >= uint32(len(bot.binding.Creatures)) {
				continue
			}
			actor, isFound := bot.zone.Hero().Snapshot(bot.binding.UserID, bot.generation)
			result.CampaignAIBots = append(result.CampaignAIBots, chat.BugCampaignAIBot{
				Slot: bot.binding.Slot, ObjectID: bot.deployedObjectID,
				NounID:   bot.binding.Creatures[bot.deployedCreatureIndex].Noun,
				HitPoint: actor.HitPoint, IsSpawned: isFound && actor.HitPoint > 0,
			})
		}
		return result, nil
	}
	return result, nil
}

func bugContextForSession(
	result chat.BugContext, peerSession gameplayPeerSession,
) (chat.BugContext, error) {
	binding := peerSession.binding
	var contextErrors []error
	result.IsGameplayActive = true
	result.GameID = binding.GameID
	result.RunSeed = binding.RunSeed
	result.SessionGeneration = peerSession.generation
	result.TransportGeneration = peerSession.transportGeneration
	result.SessionStage = bugSessionStage(peerSession.stage)
	result.PlayerSlot = binding.Slot
	result.SquadID = binding.SquadID
	result.MemberLimit = binding.MemberLimit
	result.ParticipantCount = binding.ParticipantCount
	result.CombatParticipantCount = binding.CombatParticipantCount
	for slot, bot := range peerSession.campaignBots {
		if bot == nil {
			continue
		}
		result.CampaignAIBots = append(result.CampaignAIBots, chat.BugCampaignAIBot{
			Slot: slot, ObjectID: bot.objectID, NounID: bot.creature.Noun,
			HitPoint: bot.hitPoint, IsSpawned: bot.objectID != 0 && !bot.isDefeated,
		})
	}
	result.CrogenitorLevel = binding.AvatarLevel
	result.CampaignProgression = binding.ChainProgression
	result.IsReplay = binding.IsReplay
	result.IsReplayRandomized = binding.IsReplayRandomized
	result.IsNoReplay = binding.IsNoReplay
	result.IsCheckpointRestore = binding.IsCheckpointRestore
	result.IsOverdriveUnlocked = binding.IsOverdriveUnlocked
	result.IsGodModeEnabled = peerSession.isGodModeEnabled
	result.IsDungeonSetupReady = peerSession.dungeonSetup.CanReserve()
	result.IsDungeonSetupFinal = peerSession.dungeonSetup.IsCommitted()
	result.Mission = chat.BugMission{
		Label: bugMissionLabel(binding), Asset: binding.Level,
		Mode: bugModeName(binding.Mode), Index: binding.ChainLevelIndex,
		Difficulty: binding.Difficulty,
	}
	result.Location = bugLocation(peerSession)
	result.SquadHeroes = make([]chat.BugSquadHero, 0, len(binding.Creatures))
	for index, creature := range binding.Creatures {
		if creature.ID == 0 && creature.Noun == 0 {
			continue
		}
		maximumHitPoint, maximumPowerPoint := peerSession.characterResourceMaximum(
			uint32(index),
		)
		character, isCharacterFound := peerSession.squad.Character(uint32(index))
		if !isCharacterFound {
			contextErrors = append(contextErrors, fmt.Errorf("bugSquadCharacter[%d]: unavailable", index))
		}
		result.SquadHeroes = append(result.SquadHeroes, chat.BugSquadHero{
			Index: uint32(index), Name: creature.Name,
			CreatureID: creature.ID, NounID: creature.Noun,
			FunctionalItemCount:        creature.FunctionalItemCount,
			IgnoredFunctionalItemCount: creature.IgnoredFunctionalItemCount,
			FunctionalWeaponItemCount:  creature.FunctionalWeaponItemCount,
			MinimumFunctionalItemLevel: creature.MinimumFunctionalItemLevel,
			MaximumFunctionalItemLevel: creature.MaximumFunctionalItemLevel,
			WeaponItemLevel:            creature.WeaponItemLevel,
			WeaponDamageModifier:       creature.WeaponDamageModifier,
			GearScore:                  creature.GearScore,
			FlattenedGearScore:         creature.FlattenedGearScore,
			HitPoint:                   character.HitPoints,
			MaximumHitPoint:            maximumHitPoint,
			PowerPoint:                 character.ManaPoints,
			MaximumPowerPoint:          maximumPowerPoint,
			IsAvailable:                character.IsAvailable,
			IsCharacterFound:           isCharacterFound,
			IsDefeated:                 character.IsAvailable && character.HitPoints <= 0,
			MinimumWeaponDamage:        creature.MinimumWeaponDamage,
			MaximumWeaponDamage:        creature.MaximumWeaponDamage,
			PrimaryAttribute:           creature.DamageProfile.PrimaryAttribute,
			DamageBuff:                 creature.DamageProfile.DamageBuff,
			ProjectileDamage:           creature.DamageProfile.ProjectileDamage,
			EnergyDamageBuff:           creature.DamageProfile.EnergyDamageBuff,
			EnergyDamage:               creature.DamageProfile.EnergyDamage,
			DirectAttackDamage:         creature.DamageProfile.DirectAttackDamage,
			DirectAttackDamagePercent:  creature.DamageProfile.DirectAttackDamagePercent,
			CriticalRating:             creature.CriticalRating,
			AutoCrit:                   creature.AutoCrit,
			CriticalDamageIncrease:     creature.CriticalDamageIncrease,
			AttackSpeed:                creature.TimingProfile.AttackSpeed,
			CooldownReduction:          creature.TimingProfile.CooldownReduction,
		})
	}
	if peerSession.deployedObjectID != 0 &&
		peerSession.deployedCreatureIndex < uint32(len(binding.Creatures)) {
		creature := binding.Creatures[peerSession.deployedCreatureIndex]
		maximumHitPoint, maximumPowerPoint, err := peerSession.deployedResourceMaximum()
		if err != nil {
			contextErrors = append(contextErrors, fmt.Errorf("bugHeroResources: %w", err))
		}
		result.Hero = chat.BugHero{
			Name: creature.Name, CreatureID: creature.ID, NounID: creature.Noun,
			ObjectID:   peerSession.deployedObjectID,
			SquadIndex: peerSession.deployedCreatureIndex,
			Level:      binding.AvatarLevel, HitPoint: peerSession.deployedHitPoint(),
			MaximumHitPoint:   maximumHitPoint,
			PowerPoint:        peerSession.deployedManaPoint(),
			MaximumPowerPoint: maximumPowerPoint,
			IsDefeated:        peerSession.deployedHitPoint() <= 0,
		}
	}
	if peerSession.zone != nil {
		appendBugNPCs(&result, peerSession)
		zoneSnapshot := peerSession.zone.Snapshot()
		result.ZoneGeneration = zoneSnapshot.Generation
		result.ZoneState = uint32(zoneSnapshot.State)
		result.IsNPCSpawnCommandUsed = zoneSnapshot.IsNPCSpawnCommandUsed
		for _, npc := range peerSession.zone.NPCs().LiveSnapshots() {
			if npc.Plan.ScalePreviewMultiplier > 0 {
				result.NPCScalePreviews = append(result.NPCScalePreviews, chat.NPCScalePreview{
					ObjectID: npc.Plan.ObjectID, NounName: npc.Plan.NounName, Multiplier: npc.Plan.ScalePreviewMultiplier,
					ObjectScale: npc.Plan.RuntimeObjectScale(),
				})
			}
		}
		abilityCount, isFound := peerSession.zone.AbilityCount(
			zoneResultMember(peerSession),
		)
		if isFound {
			result.AbilityCount = abilityCount
		}
	}
	contextErr := errors.Join(contextErrors...)
	if contextErr != nil {
		return result, fmt.Errorf("bugPartial: %w", contextErr)
	}
	return result, nil
}

func bugMissionLabel(binding game.GameplayBinding) string {
	if binding.Mode == game.ModeTutorial || game.IsTutorialLevel(binding.Level) {
		return "TUTORIAL"
	}
	if binding.ChainLevelIndex == 0 {
		return binding.Level
	}
	planet := (binding.ChainLevelIndex-1)/4 + 1
	mission := (binding.ChainLevelIndex-1)%4 + 1
	if binding.StarLevel != 0 {
		return fmt.Sprintf("%d-%d-star-%d", planet, mission, binding.StarLevel)
	}
	return fmt.Sprintf("%d-%d", planet, mission)
}

func bugModeName(mode game.Mode) string {
	switch mode {
	case game.ModeTutorial:
		return "tutorial"
	case game.ModeChain:
		return "campaign"
	case game.ModeArena:
		return "arena"
	default:
		return fmt.Sprintf("unknown-%d", mode)
	}
}

func bugSessionStage(stage zonemember.Stage) string {
	switch stage {
	case zonemember.StageAwaitingStart:
		return "awaiting-start"
	case zonemember.StageChainVoteSent:
		return "chain-vote-sent"
	case zonemember.StageChainCountdownSent:
		return "chain-countdown-sent"
	case zonemember.StageSquadConfirmed:
		return "squad-confirmed"
	case zonemember.StageResumePending:
		return "resume-pending"
	case zonemember.StagePreparing:
		return "preparing"
	case zonemember.StageDungeon:
		return "dungeon"
	default:
		return fmt.Sprintf("unknown-%d", stage)
	}
}

func bugLocation(peerSession gameplayPeerSession) chat.BugLocation {
	position := game.Vec3(peerSession.playerPosition)
	result := chat.BugLocation{X: position.X, Y: position.Y, Z: position.Z}
	if peerSession.zone == nil {
		return result
	}
	area := zonepopulation.MapAreaAt(peerSession.zone.Navigation(), peerSession.zone.DirectorDefinition(), position)
	result.MapAreaID = area.Key
	result.RouteSection = area.Section
	result.NavigationComponentID = area.ComponentID
	result.MapAreaMarkerSet = area.AnchorMarkerSet
	nearestDistance := float32(math.Inf(1))
	for _, markerSet := range peerSession.zone.DirectorDefinition().MarkerSets {
		for _, marker := range markerSet.Markers {
			nearestDistance = selectBugMarker(
				&result, position, markerSet.Name, marker.Name,
				marker.Position, nearestDistance,
			)
		}
		for _, trigger := range markerSet.Triggers {
			nearestDistance = selectBugMarker(
				&result, position, markerSet.Name, trigger.Name,
				trigger.Position, nearestDistance,
			)
		}
	}
	return result
}

func selectBugMarker(
	result *chat.BugLocation, position game.Vec3,
	markerSetName string, markerName string, markerPosition game.Vec3,
	nearestDistance float32,
) float32 {
	distance := position.Sub(markerPosition).Length()
	if distance >= nearestDistance {
		return nearestDistance
	}
	result.NearestMarkerSet = markerSetName
	result.NearestMarker = markerName
	result.MarkerDistance = distance
	return distance
}
