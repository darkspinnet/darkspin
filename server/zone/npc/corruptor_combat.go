package npc

import (
	"time"

	"github.com/darkspinnet/darkspin/server/game"
)

// A phase owns its special's cooldown independently of melee and cosmetic
// actions. Keep the selected profile stable through pursuit and cast recovery.
type corruptorCombat struct {
	specialProfile           ActionProfile
	specialReadyTimestamps   [CorruptorPhaseTech + 1]uint64
	poseReadyTimestamp       uint64
	stageTwoHitPointFraction float64
}

// Chunk 81 compares each threshold with the health stored at the last
// TookDamage event. Healing alone does not update that stored fraction.
func (e *Snapshot) advanceCorruptorDamageTaunts() uint8 {
	if !e.IsCorruptorStageTwo || e.Plan.NPCProfile.HitPoint <= 0 {
		return 0
	}
	previous := e.corruptorCombat.stageTwoHitPointFraction
	if previous == 0 {
		previous = 1
	}
	current := float64(e.HitPoint) / float64(e.Plan.NPCProfile.HitPoint)
	e.corruptorCombat.stageTwoHitPointFraction = current
	thresholds := [...]float64{1, float64(float32(0.8)), float64(float32(0.6)), float64(float32(0.4)), float64(float32(0.2))}
	var tauntMask uint8
	for index, threshold := range thresholds {
		if previous > threshold && current <= threshold {
			tauntMask |= 1 << index
		}
	}
	return tauntMask
}

type CorruptorActionRequest struct {
	ObjectID         uint32
	ActionGeneration uint64
	Timestamp        uint64
	TargetPosition   game.Vec3
	RandomRoll       float64
}

func IsCorruptorNoun(nounName string) bool {
	return scaldronBossRank(nounName) != 0
}

// Virulent Vines restricts movement. Cinematic holds and charges still require waiting.
func (e Snapshot) IsCorruptorAttackAllowedInVines(family ActionFamily, at time.Time) bool {
	return at.Before(e.status.bioEntangleExpiresAt) && IsCorruptorNoun(e.Plan.NounName) &&
		family != ActionCharge && !at.Before(e.cinematic.immobilizedUntil)
}

func (e *Session) SelectCorruptorAction(req CorruptorActionRequest) (Snapshot, bool) {
	if e == nil {
		return Snapshot{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	npc, isFound := e.npcs[req.ObjectID]
	if !isFound || npc.IsDefeated || !npc.IsActionStarted ||
		npc.ActionGeneration != req.ActionGeneration || !IsCorruptorNoun(npc.Plan.NounName) {
		return Snapshot{}, false
	}
	combat := npc.corruptorCombat
	if combat.specialProfile.AbilityName == "" {
		profile, isProfileFound := ActionProfileForPlan(npc.Plan)
		if !isProfileFound {
			return Snapshot{}, false
		}
		combat.specialProfile = profile.Clone()
	}
	profile := combat.specialProfile.Clone()
	phase := corruptorSpecialPhase(profile.AbilityName)
	if req.Timestamp < combat.specialReadyTimestamps[phase] {
		var isMeleeFound bool
		profile, isMeleeFound = ScaldronBossMeleeProfile(npc.Plan.NounName, combat.specialProfile)
		if !isMeleeFound {
			return Snapshot{}, false
		}
		if req.Timestamp >= combat.poseReadyTimestamp &&
			req.TargetPosition.Sub(npc.Plan.Position).Length() <= 32 {
			profile = corruptorPoseProfile(req.RandomRoll)
		}
	}
	// The introduction belongs to the initial spawn, never to an action cycle.
	profile.FirstAggroDelay = 0
	npc.Plan.ActionProfile = profile
	npc.Plan.IsActionKnown = true
	npc.corruptorCombat = combat
	e.npcs[req.ObjectID] = npc
	return npc, true
}

func corruptorPoseProfile(randomRoll float64) ActionProfile {
	index := min(max(int(randomRoll*3), 0), 2)
	animations := [...]string{"sca_boss_pose_1", "sca_boss_pose_2", "sca_boss_pose_3"}
	durations := [...]time.Duration{3200 * time.Millisecond, 3200 * time.Millisecond, 4200 * time.Millisecond}
	return ActionProfile{
		Family: ActionRetainedArea, AbilityName: "ScaldronBoss_Pose",
		AnimationName: animations[index], ReleaseDelay: durations[index],
		Cooldown: 12 * time.Second,
		Range:    32, MovementSpeed: 5, NonCombatMovementSpeed: 3,
		IsFirstAggroDurationKnown: true,
	}
}

// CommitCorruptorAction starts cooldown only once the cast is accepted, not
// when it is selected for pursuit. Retargeting preserves the phase's cooldown.
func (e *Session) CommitCorruptorAction(plan AttackPlan, timestamp uint64) bool {
	if e == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	npc, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || npc.IsDefeated || !npc.IsActionStarted ||
		npc.ActionGeneration != plan.ActionGeneration {
		return false
	}
	if !IsCorruptorNoun(npc.Plan.NounName) {
		return true
	}
	if plan.Profile.AbilityName != npc.Plan.ActionProfile.AbilityName {
		return false
	}
	phase := corruptorSpecialPhase(plan.Profile.AbilityName)
	if phase != CorruptorPhaseUnknown {
		npc.corruptorCombat.specialReadyTimestamps[phase] = timestamp + uint64(plan.Profile.Cooldown/time.Millisecond)
	}
	if plan.Profile.AbilityName == "ScaldronBoss_Pose" {
		npc.corruptorCombat.poseReadyTimestamp = timestamp + uint64(plan.Profile.Cooldown/time.Millisecond)
	}
	e.npcs[plan.SourceObjectID] = npc
	return true
}
