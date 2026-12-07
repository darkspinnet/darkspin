package game

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/sim"
)

// PrimaryAttributeIgnoreAmount is the signed integer at offset 0x34 in
// build-103's MagicNumbers resource, subtracted by the shared stat scaler.
const PrimaryAttributeIgnoreAmount = float32(8)

// AbilityDamage describes the authored inputs consumed by build-103's
// attacker-side damage projection before critical and target-side reduction.
type AbilityDamage struct {
	Minimum             float32
	Maximum             float32
	Coefficient         float32
	Descriptor          uint32
	DamageType          uint8
	DamageSource        uint8
	IsDescriptorFound   bool
	IsDamageTypeFound   bool
	IsDamageSourceFound bool
}

// DamageProfile is the authenticated attacker snapshot used by the recovered
// build-103 descriptor multiplier and direct-damage stages.
type DamageProfile struct {
	PrimaryAttribute                float32
	IsPrimaryAttributeFound         bool
	PrimaryAttributeBaseline        float32
	IsPrimaryAttributeBaselineFound bool
	BasicDefenseBoost               float32
	PhysicalDefenseDamageBoost      float32
	DefenseRatingPerPercent         float32
	PhysicalDefenseBoost            float32 // Total derived physical defense rating.
	EnergyDefenseBoost              float32 // Total derived energy defense rating.
	DamageBuff                      float32
	ScienceDamage                   [5]float32
	ProjectileDamage                float32
	EnergyDamageBuff                float32
	AreaDamage                      float32
	DamageOverTimeIncrease          float32
	DirectAttackDamagePercent       float32
	PhysicalDamage                  float32
	PhysicalAbilityDamageIncrease   float32
	EnergyDamage                    float32
	EnergyAbilityDamageIncrease     float32
	DirectAttackDamage              float32
	sidekickRatio                   float32
	minimumBaseWeaponDamage         float32
	maximumBaseWeaponDamage         float32
}

type DamageRange struct {
	Minimum  float32
	Maximum  float32
	sidekick sidekickDamageRange
}

// Both lines use the same draw. Interpolating the clamped endpoints would
// change a weapon roll when the authored floor crosses the scaled range.
type sidekickDamageRange struct {
	minimum, maximum           float32
	floorMinimum, floorMaximum float32
	flat                       float32
	isSet                      bool
}

// ResolveAbilityDamageRange applies sub_9E4E60, sub_9E4F40, and sub_9E4EF0 in
// their recovered order. Critical and target-side defenses are separate stages.
func ResolveAbilityDamageRange(ability AbilityDamage, profile DamageProfile) (DamageRange, error) {
	if !isFiniteDamage(float64(ability.Minimum)) || !isFiniteDamage(float64(ability.Maximum)) ||
		!isFiniteDamage(float64(ability.Coefficient)) || ability.Minimum < 0 ||
		ability.Maximum < ability.Minimum {
		return DamageRange{}, errors.New("invalid ability damage")
	}
	// Build 103 defines Generic=5 after the five science types. Generic damage
	// retains source/descriptor bonuses but has no science-specific attribute.
	if ability.IsDamageTypeFound && ability.DamageType > uint8(len(profile.ScienceDamage)) {
		return DamageRange{}, errors.New("invalid damage type")
	}
	profileNumber := []float32{
		profile.PrimaryAttribute, profile.PrimaryAttributeBaseline,
		profile.BasicDefenseBoost, profile.PhysicalDefenseDamageBoost, profile.DefenseRatingPerPercent, profile.PhysicalDefenseBoost,
		profile.EnergyDefenseBoost, profile.DamageBuff, profile.ProjectileDamage,
		profile.EnergyDamageBuff, profile.AreaDamage, profile.DamageOverTimeIncrease,
		profile.DirectAttackDamagePercent, profile.PhysicalDamage,
		profile.PhysicalAbilityDamageIncrease, profile.EnergyDamage,
		profile.EnergyAbilityDamageIncrease, profile.DirectAttackDamage,
	}
	profileNumber = append(profileNumber, profile.ScienceDamage[:]...)
	for _, number := range profileNumber {
		if !isFiniteDamage(float64(number)) {
			return DamageRange{}, errors.New("invalid damage profile")
		}
	}
	multiplier := float32(1) + profile.DamageBuff
	var defenseCoefficient float32
	if ability.IsDescriptorFound && ability.Descriptor&2 != 0 {
		defenseCoefficient += profile.BasicDefenseBoost
	}
	if ability.IsDescriptorFound && ability.Descriptor&64 != 0 {
		defenseCoefficient += profile.PhysicalDefenseDamageBoost
	}
	defenseBonus, err := resolveDefenseDamageBonus(profile, defenseCoefficient)
	if err != nil {
		return DamageRange{}, fmt.Errorf("defenseBonus: %w", err)
	}
	multiplier += defenseBonus
	if ability.IsDamageTypeFound && ability.DamageType < uint8(len(profile.ScienceDamage)) {
		multiplier += profile.ScienceDamage[ability.DamageType]
	}
	if ability.IsDescriptorFound && ability.Descriptor&8192 != 0 {
		multiplier += profile.ProjectileDamage
	}
	if ability.IsDamageSourceFound && ability.DamageSource == 1 {
		multiplier += profile.EnergyDamageBuff
	}
	if ability.IsDescriptorFound && ability.Descriptor&8 != 0 {
		multiplier += profile.AreaDamage
	}
	if ability.IsDescriptorFound && ability.Descriptor&4 != 0 {
		multiplier += profile.DamageOverTimeIncrease
	} else if ability.IsDescriptorFound {
		multiplier += profile.DirectAttackDamagePercent
	}
	if ability.IsDescriptorFound && ability.Descriptor&64 != 0 {
		multiplier += profile.PhysicalDamage
		if ability.Descriptor&2 == 0 {
			multiplier += profile.PhysicalAbilityDamageIncrease
		}
	}
	if ability.IsDescriptorFound && ability.Descriptor&128 != 0 {
		multiplier += profile.EnergyDamage
		if ability.Descriptor&2 == 0 {
			multiplier += profile.EnergyAbilityDamageIncrease
		}
	}
	minimum := ability.Minimum
	maximum := ability.Maximum
	if profile.IsPrimaryAttributeFound && ability.Coefficient != 0 {
		// sub_9E4E60 uses the same MagicNumbers baseline for hero and NPC
		// attackers. Explicit snapshot tuning remains authoritative when set.
		baseline := PrimaryAttributeIgnoreAmount
		if profile.IsPrimaryAttributeBaselineFound {
			baseline = profile.PrimaryAttributeBaseline
		}
		primaryMultiplier := 1 + (profile.PrimaryAttribute-baseline)*ability.Coefficient
		minimum *= primaryMultiplier
		maximum *= primaryMultiplier
	}
	minimum *= multiplier
	maximum *= multiplier
	var flatDamage float32
	if ability.IsDescriptorFound && ability.Descriptor&4 == 0 && ability.Descriptor&4096 == 0 {
		flatDamage = profile.DirectAttackDamage
	}
	if profile.sidekickRatio > 0 && profile.sidekickRatio < 1 && ability.IsDescriptorFound && ability.Descriptor&2 != 0 {
		projection := sidekickDamageRange{
			minimum: minimum * profile.sidekickRatio, maximum: maximum * profile.sidekickRatio,
			flat: flatDamage, isSet: true,
		}
		if ability.Descriptor&4 == 0 {
			projection.floorMinimum = profile.minimumBaseWeaponDamage
			projection.floorMaximum = profile.maximumBaseWeaponDamage
		}
		return DamageRange{Minimum: projection.at(0), Maximum: projection.at(1), sidekick: projection}, nil
	}
	minimum = max(0, minimum+flatDamage)
	maximum = max(0, maximum+flatDamage)
	return DamageRange{Minimum: minimum, Maximum: maximum}, nil
}

func (e sidekickDamageRange) at(fraction float32) float32 {
	scaled := e.minimum + (e.maximum-e.minimum)*fraction
	floor := e.floorMinimum + (e.floorMaximum-e.floorMinimum)*fraction
	return max(0, max(scaled, floor)+e.flat)
}

func (e DamageRange) Scale(multiplier float32) DamageRange {
	if e.sidekick.isSet && e.Minimum == e.sidekick.at(0) && e.Maximum == e.sidekick.at(1) {
		e.sidekick.minimum *= multiplier
		e.sidekick.maximum *= multiplier
		e.sidekick.floorMinimum *= multiplier
		e.sidekick.floorMaximum *= multiplier
		e.sidekick.flat *= multiplier
		e.Minimum, e.Maximum = e.sidekick.at(0), e.sidekick.at(1)
		return e
	}
	e.Minimum *= multiplier
	e.Maximum *= multiplier
	return e
}

func (e DamageRange) Select(random *sim.SimulatorRandom, scale float32) (float32, error) {
	if e.sidekick.isSet && e.Minimum == e.sidekick.at(0) && e.Maximum == e.sidekick.at(1) &&
		random != nil && scale >= 0 && isFiniteDamage(float64(scale)) {
		return e.sidekick.at(float32(random.Float64())) * scale, nil
	}
	damage, err := sim.SelectRankDamage(random, sim.DamageRange{Minimum: e.Minimum * scale, Maximum: e.Maximum * scale})
	if err != nil {
		return 0, fmt.Errorf("damageSelect: %w", err)
	}
	return damage, nil
}

func damageProfile(primaryAttribute float32, isPrimaryAttributeFound bool, attribute [partAttributeCount]float32) DamageProfile {
	return DamageProfile{
		PrimaryAttribute: primaryAttribute, IsPrimaryAttributeFound: isPrimaryAttributeFound,
		BasicDefenseBoost: attribute[16], PhysicalDefenseBoost: attribute[7], EnergyDefenseBoost: attribute[9],
		DamageBuff: attribute[13], ProjectileDamage: attribute[99], EnergyDamageBuff: attribute[28],
		AreaDamage: attribute[37], DamageOverTimeIncrease: attribute[85],
		DirectAttackDamagePercent: attribute[109], PhysicalDamage: attribute[88],
		PhysicalAbilityDamageIncrease: attribute[89], EnergyDamage: attribute[90],
		EnergyAbilityDamageIncrease: attribute[91], DirectAttackDamage: attribute[108],
		ScienceDamage: [5]float32{
			attribute[38], attribute[39], attribute[40], attribute[41], attribute[42],
		},
	}
}

func isFiniteDamage(number float64) bool {
	return !math.IsNaN(number) && !math.IsInf(number, 0)
}
