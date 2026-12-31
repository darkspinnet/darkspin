package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	"github.com/darkspinnet/darkspin/server/zone/boss"
	"github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	"github.com/darkspinnet/darkspin/server/zone/preview"
	"github.com/darkspinnet/darkspin/server/zone/projection"
)

// This notice is sent to the entering member only. A personal record is private.
func survivalNotice(binding game.GameplayBinding, isBest bool) ([]byte, error) {
	round := binding.SurvivalRound
	data := round<<10 | zone.SurvivalBonusPercent(round)<<3 | zone.SurvivalModifier(binding.RunSeed, round)
	if isBest {
		data |= 4
	}
	packet, err := raknet.MarshalApplication(raknet.ClientEventMessage{ClientEventID: 0x5355524e, TextValue: &data})
	if err != nil {
		return nil, fmt.Errorf("noticeMarshal: %w", err)
	}
	return packet, nil
}

func deploymentPackets(round uint32, packets ...[]byte) ([][]byte, error) {
	if round == 0 {
		return packets, nil
	}
	event, err := raknet.MarshalApplication(raknet.ClientEventMessage{ClientEventID: 0x53555252, TextValue: &round})
	if err != nil {
		return nil, fmt.Errorf("roundMarshal: %w", err)
	}
	return append([][]byte{event}, packets...), nil
}

func deploymentNouns(director game.CampaignDirector, binding game.GameplayBinding) ([6]uint32, error) {
	if !binding.IsSurvival {
		nouns, err := preview.Nouns(director, binding.Level, binding.Difficulty)
		if err != nil {
			return nouns, fmt.Errorf("campaignNouns: %w", err)
		}
		return nouns, nil
	}
	entries, err := zone.SurvivalRoster(director, binding.Difficulty)
	if err != nil {
		return [6]uint32{}, fmt.Errorf("survivalNouns: %w", err)
	}
	var names [6]string
	for i := range names {
		names[i] = entries[i%len(entries)].NounName
	}
	return preview.HashNouns(names), nil
}

type survivalClock struct {
	npc      campaignNPCActionRuntime
	lastWave int
}

func (e *campaignClockRun) publishSurvival(now time.Time, sourceTime uint64) ([][]byte, error) {
	remaining, packets, waveErr := e.survivalTick(now, sourceTime)
	// Keep the simulation clock monotonic. Fang displays the remaining seconds separately.
	seconds := uint32((remaining + 999) / 1000)
	clock, err := raknet.MarshalApplication(raknet.ClientEventMessage{ClientEventID: 0x53555256, TextValue: &seconds})
	if err != nil {
		return packets, fmt.Errorf("survivalClock: %w", errors.Join(err, waveErr))
	}
	packets = append(packets, clock)
	if waveErr != nil {
		return packets, fmt.Errorf("survivalTick: %w", waveErr)
	}
	return packets, nil
}

func (e *campaignClockRun) survivalTick(now time.Time, sourceTime uint64) (uint64, [][]byte, error) {
	e.registry.mutex.Lock()
	member := e.registry.sessions[e.sessionKey]
	if member.campaignClock != e || member.zone == nil || member.deployedObjectID == 0 || member.isZoneTerminal() {
		e.registry.mutex.Unlock()
		return 0, nil, nil
	}
	elapsed, progress := member.zone.SurvivalProgress(now)
	remaining := uint64(max(0, zone.SurvivalDuration+zone.SurvivalIntro-elapsed) / time.Millisecond)
	plans, packets, err := advanceSurvival(member, elapsed, &progress)
	if elapsed >= zone.SurvivalIntro+zone.SurvivalDuration/2 && (!progress.IsRefreshStarted || len(progress.PendingObeliskIDs) > 0) {
		refreshErr := e.refreshSurvivalObelisks(member, &progress)
		err = errors.Join(err, refreshErr)
	}
	e.registry.mutex.Unlock()
	if err != nil {
		return remaining, packets, fmt.Errorf("survivalAdvance: %w", err)
	}
	if progress.AlertWave > e.survival.lastWave && progress.AlertWave == progress.Wave && remaining > 0 {
		alert, alertErr := marshalCampaignHordeAlert(tutorialHordeIncomingClientEventID)
		if alertErr != nil {
			return remaining, packets, fmt.Errorf("survivalAlert: %w", alertErr)
		}
		packets = append(packets, alert)
		e.survival.lastWave = progress.AlertWave
	}
	if len(plans) == 0 {
		return remaining, packets, nil
	}
	if e.logger != nil {
		e.logger.Printf("Survival game=%d wave=%d charging=%d remaining=%d", member.binding.GameID, progress.Wave, len(plans), remaining)
	}
	actions, err := e.survival.npc.scheduleFirstActions(e.packet, e.sessionKey, e.generation, plans, sourceTime)
	if err != nil {
		return remaining, packets, fmt.Errorf("survivalActions: %w", err)
	}
	return remaining, append(packets, actions...), nil
}

// The registry lock serializes party clocks through both spawn and charge.
func advanceSurvival(member gameplayPeerSession, elapsed time.Duration, progress *zone.Survival) ([]npc.SpawnPlan, [][]byte, error) {
	if progress.LeaderID != 0 {
		return nil, nil, nil
	}
	if elapsed >= zone.SurvivalIntro+zone.SurvivalDuration {
		target := member.zone.SurvivalTarget()
		if target == 0 {
			return nil, nil, nil
		}
		packets, err := clearSurvivalEnemies(member)
		if err != nil {
			return nil, nil, fmt.Errorf("survivalClear: %w", err)
		}
		plans, spawns, err := admitSurvivalWave(member, zone.SurvivalWaveCount+1, target, progress.Modifier, elapsed)
		if err != nil {
			return nil, packets, fmt.Errorf("survivalLeader: %w", err)
		}
		progress.LeaderID = plans[0].ObjectID
		progress.Wave = zone.SurvivalWaveCount + 1
		progress.IsWaiting = false
		member.zone.CommitSurvival(*progress)
		return plans, append(packets, spawns...), nil
	}
	isSpawnDue, isChargeDue := progress.NextWave(elapsed)
	var packets [][]byte
	if isSpawnDue {
		spawned, spawns, err := admitSurvivalWave(member, progress.Wave+1, 0, progress.Modifier, elapsed)
		if err != nil {
			return nil, nil, fmt.Errorf("survivalStage: %w", err)
		}
		progress.IsWaiting = len(spawned) > 0
		member.zone.CommitSurvival(*progress)
		packets = spawns
	}
	isMiniBossDue := !progress.IsMiniBossSpawned && elapsed >= zone.SurvivalIntro+zone.SurvivalDuration/2
	if !isMiniBossDue && (!isChargeDue || !progress.IsWaiting) {
		return nil, packets, nil
	}
	target := member.zone.SurvivalTarget()
	if target == 0 {
		return nil, packets, nil
	}
	var reinforcements []npc.SpawnPlan
	if isMiniBossDue {
		leader, spawns, err := admitSurvivalWave(member, 0, target, progress.Modifier, elapsed)
		if err != nil {
			return nil, packets, fmt.Errorf("miniBoss: %w", err)
		}
		progress.IsMiniBossSpawned = true
		member.zone.CommitSurvival(*progress)
		reinforcements = leader
		packets = append(packets, spawns...)
	}
	if !isChargeDue || !progress.IsWaiting {
		return reinforcements, packets, nil
	}
	acquired := member.zone.NPCs().ChargeSurvival(target)
	progress.IsWaiting = false
	progress.Wave++
	if len(acquired) > 0 {
		progress.AlertWave = progress.Wave
	}
	member.zone.CommitSurvival(*progress)
	updates, err := npcraknet.TargetUpdates(acquired)
	if err != nil {
		return nil, packets, fmt.Errorf("survivalTargets: %w", err)
	}
	member.zone.PublishNPCTargets(acquired, member.binding.UserID, member.generation)
	plans := make([]npc.SpawnPlan, len(acquired))
	for i, actor := range acquired {
		plans[i] = actor.Plan
	}
	return append(plans, reinforcements...), append(packets, updates...), nil
}

func admitSurvivalWave(member gameplayPeerSession, wave int, target, modifier uint32, elapsed time.Duration) ([]npc.SpawnPlan, [][]byte, error) {
	plans, err := member.zone.SurvivalWave(wave, member.binding.CombatParticipantCount, modifier)
	if err != nil {
		return nil, nil, fmt.Errorf("wavePlans: %w", err)
	}
	var encounter *boss.Session
	if plans[0].IsBoss {
		encounter = boss.NewSession()
		err = encounter.Arm(game.CampaignDirectorPublication{MarkerSetName: plans[0].MarkerSetName,
			TriggerMarkerID: plans[0].LocusID, CallbackName: boss.GenericCallback, EventName: "SurvivalBoss"}, plans)
		if err != nil {
			return nil, nil, fmt.Errorf("survivalArm: %w", err)
		}
	}
	originals := plans
	isDormant := target == 0
	if isDormant {
		plans, err = member.zone.NPCs().AdmitDormant(plans)
	} else {
		plans, err = member.zone.NPCs().Admit(plans, target)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("waveAdmit: %w", err)
	}
	var packets [][]byte
	if isDormant {
		packets, err = npcraknet.DormantSpawns(plans)
	} else {
		packets, err = npcraknet.TargetedSpawns(plans, target)
	}
	if err == nil && encounter != nil {
		err = encounter.AdmitPlans(originals, plans)
	}
	if err == nil {
		err = member.zone.PublishNPCSpawn(projection.NPCSpawn{Plans: plans, TargetObjectID: target, IsDormant: isDormant}, member.binding.UserID, member.generation)
	}
	if err != nil {
		rollbackErr := member.zone.NPCs().RollbackAdd(plans)
		return nil, nil, fmt.Errorf("wavePublish: %w", errors.Join(err, rollbackErr))
	}
	if encounter != nil {
		err = member.zone.Boss().Replace(encounter)
		if err != nil {
			return nil, nil, fmt.Errorf("survivalBoss: %w", err)
		}
	}
	member.zone.RegisterSurvivalWave(wave, plans, elapsed)
	return plans, packets, nil
}

func clearSurvivalEnemies(member gameplayPeerSession) ([][]byte, error) {
	var ids []uint32
	var deaths []npc.DeathEvent
	for _, enemy := range member.zone.NPCs().Snapshots() {
		if enemy.IsDefeated || !enemy.Plan.IsEncounterAuxiliary {
			continue
		}
		ids = append(ids, enemy.Plan.ObjectID)
		deaths = append(deaths, npc.DeathEvent{Kind: npc.DeathDelete, TargetObjectID: enemy.Plan.ObjectID})
	}
	if len(ids) == 0 {
		return nil, nil
	}
	packet, err := raknet.MarshalApplication(raknet.ObjectDeleteMessage{ObjectID: ids})
	if err != nil {
		return nil, fmt.Errorf("clearMarshal: %w", err)
	}
	err = member.zone.NPCs().Despawn(ids)
	if err != nil {
		return nil, fmt.Errorf("clearDespawn: %w", err)
	}
	member.zone.PublishNPCDeath(deaths, member.binding.UserID, member.generation)
	return [][]byte{packet}, nil
}
