package game

import "math"

type SidekickGearRange struct {
	Minimum float32
	Maximum float32
}

type SidekickRule struct {
	ProgressionGap int32
	IsForced       bool
}

func (e *SidekickRule) IsActive(binding GameplayBinding, participantCount uint32) bool {
	return e != nil && binding.Mode == ModeChain && binding.Difficulty != 0 && (e.IsForced ||
		participantCount >= 2 && int64(binding.Difficulty) <= int64(binding.ChainProgression)-int64(e.ProgressionGap))
}

func (e *PartCatalog) sidekickRule() *SidekickRule {
	if e == nil || e.tuning == nil {
		return nil
	}
	return &SidekickRule{ProgressionGap: e.tuning.SidekickProgressionGap, IsForced: e.tuning.IsSidekickingForced}
}

type heroStatSidekick struct {
	ratio      float32
	attributes [11]float32
}

func (e *PartCatalog) forGameplayBinding(binding GameplayBinding) *PartCatalog {
	catalog := e.forGameplayMode(binding.Mode)
	if e == nil || e.tuning == nil || binding.Mode != ModeChain || binding.Difficulty == 0 ||
		int(binding.Difficulty) > len(e.tuning.SidekickGearRanges) {
		return catalog
	}
	if !e.sidekickRule().IsActive(binding, uint32(binding.ParticipantCount)) {
		return catalog
	}
	gearRange := e.tuning.SidekickGearRanges[binding.Difficulty-1]
	level := int64(math.RoundToEven(float64((gearRange.Minimum+gearRange.Maximum)*0.5))) +
		int64(e.tuning.SidekickGearScoreBonus)
	scoped := *catalog
	scoped.sidekickLevel = max(0, level)
	scoped.isSidekickLevelSet = true
	return &scoped
}

func (e *PartCatalog) sidekickRatio(flattenedGearScore float32) float32 {
	if e == nil || !e.isSidekickLevelSet || flattenedGearScore <= 0 ||
		math.IsNaN(float64(flattenedGearScore)) || math.IsInf(float64(flattenedGearScore), 0) ||
		float64(flattenedGearScore) > math.MaxInt32 {
		return 1
	}
	gearLevel := int64(math.RoundToEven(float64(flattenedGearScore)))
	if gearLevel <= e.sidekickLevel {
		return 1
	}
	return e.levelScale(uint32(e.sidekickLevel)) / e.levelScale(uint32(gearLevel))
}

func scaleSidekickStat(baseline float32, total float32, ratio float32) float32 {
	if total <= 0 {
		return 0
	}
	return baseline + (total-baseline)*ratio
}
