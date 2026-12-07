package npc

import "time"

type AffixPresentation uint8

const (
	AffixPresentationResurrection AffixPresentation = iota + 1
	AffixPresentationReflective
	AffixPresentationShifted
)

func (e Snapshot) IsAffixPresentationActive(presentation AffixPresentation, at time.Time) bool {
	if presentation == AffixPresentationResurrection {
		return e.IsAffixResurrectionEffectActive(at)
	}
	// Both shaders deactivate on object destruction. An intrinsic affix
	// retains its effect while its defeated actor still owns a body.
	if !isAffixAuraSourceAvailable(e) || e.IsBirthPending {
		return false
	}
	switch presentation {
	case AffixPresentationReflective:
		return e.HasAffixModifier(reflectiveModifierName)
	case AffixPresentationShifted:
		return e.HasAffixModifier("Shifted_NPCAffixModifier")
	default:
		return false
	}
}
