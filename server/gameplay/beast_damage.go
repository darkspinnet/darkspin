package gameplay

import (
	"errors"

	"github.com/darkspinnet/darkspin/server/game"
)

func (e gameplayPeerSession) beastPetDamageProfile() (game.DamageProfile, error) {
	if e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) {
		return game.DamageProfile{}, errors.New("beast owner unavailable")
	}
	creature := e.binding.Creatures[e.deployedCreatureIndex]
	// Build 103 MirrorBaseAttributes (0x9e3548) copies the owner's primary stat selector.
	return game.DamageProfile{
		PrimaryAttribute:         creature.DamageProfile.PrimaryAttribute,
		IsPrimaryAttributeFound:  creature.DamageProfile.IsPrimaryAttributeFound,
		PrimaryAttributeBaseline: game.PrimaryAttributeIgnoreAmount, IsPrimaryAttributeBaselineFound: true,
		DamageBuff: creature.PetDamage,
	}, nil
}
