package companion

import "github.com/darkspinnet/darkspin/server/game"

// MirroredAttributes contains the native 103 MirrorBaseAttributes set and
// the child's own class speeds, which do not inherit the owner's base speeds.
type MirroredAttributes struct {
	Strength          float32
	Dexterity         float32
	Mind              float32
	MaximumHitPoint   float32
	PhysicalDefense   float32
	EnergyDefense     float32
	CriticalRating    float32
	MovementSpeedBuff float32
	CombatSpeed       float32
	NonCombatSpeed    float32
	IsMirrored        bool
}

func ProjectMirroredAttributes(owner game.GameplayCreature, ownerHealth float32, bases [22]float32, tuning game.AttributeMirrorTuning) MirroredAttributes {
	return MirroredAttributes{
		Strength:          limitMirroredAttribute(bases[2]*owner.Strength, 0, bases[15], tuning),
		Dexterity:         limitMirroredAttribute(bases[3]*owner.Dexterity, 1, bases[16], tuning),
		Mind:              limitMirroredAttribute(bases[4]*owner.Mind, 2, bases[17], tuning),
		MaximumHitPoint:   limitMirroredAttribute(bases[0]*ownerHealth*(1+owner.PetHealthIncrease), 4, bases[13], tuning),
		PhysicalDefense:   limitMirroredAttribute(bases[5]*owner.PhysicalDefense, 7, bases[18], tuning),
		EnergyDefense:     limitMirroredAttribute(bases[7]*owner.EnergyDefense, 9, bases[20], tuning),
		CriticalRating:    limitMirroredAttribute(bases[8]*owner.CriticalRating, 10, bases[21], tuning),
		MovementSpeedBuff: limitMirroredAttribute(bases[12]*owner.PartAttribute[48], 48, 0, tuning),
		CombatSpeed:       bases[9],
		NonCombatSpeed:    bases[10],
		IsMirrored:        true,
	}
}

func limitMirroredAttribute(attribute float32, index int, classMaximum float32, tuning game.AttributeMirrorTuning) float32 {
	if classMaximum > 0 {
		attribute = min(attribute, classMaximum)
	}
	if tuning.GlobalBaseMaximums[index] != 0 {
		attribute = min(attribute, tuning.GlobalBaseMaximums[index])
	}
	if tuning.GlobalMaximums[index] != 0 {
		attribute = min(attribute, tuning.GlobalMaximums[index])
	}
	return attribute
}
