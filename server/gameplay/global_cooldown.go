package gameplay

import (
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
)

type heroGlobalCooldown struct {
	objectID  uint32
	end       time.Time
	sourceEnd uint64
}

func isManualPlacementTrap(name string) bool {
	return name == "ClaymoreTrap" || name == "TurretTrap"
}

func (e gameplayPeerSession) globalCooldown(at time.Time) heroGlobalCooldown {
	if e.deployedCreatureIndex < uint32(len(e.globalCooldowns)) {
		cooldown := e.globalCooldowns[e.deployedCreatureIndex]
		if cooldown.objectID == e.deployedObjectID && at.Before(cooldown.end) {
			return cooldown
		}
	}
	return heroGlobalCooldown{}
}

// Manual payment is relative to activation, including when a more recent
// cast has already established a later deadline on the same combatant.
func (e gameplayPeerSession) nextGlobalCooldown(start, now time.Time, sourceStart uint64) heroGlobalCooldown {
	current := e.globalCooldown(now)
	duration := 500 * time.Millisecond
	if e.binding.Mode == game.ModeArena {
		duration = time.Second
	}
	end := start.Add(duration)
	if !end.After(now) || !end.After(current.end) {
		return current
	}
	return heroGlobalCooldown{objectID: e.deployedObjectID, end: end,
		sourceEnd: advanceHeroArrivalTimestamp(sourceStart, start, end)}
}

func (e gameplayActionRuntime) globalCooldownAbility(peer gameplayPeerSession, command raknet.ActionCommandData) zonecontent.HeroAbility {
	if command.Ability == nil || peer.deployedObjectID == 0 || command.Common.ObjectID != peer.deployedObjectID ||
		(command.Common.Type != raknet.ActionUseCharacterAbility && command.Common.Type != raknet.ActionUseSquadAbility) {
		return zonecontent.HeroAbility{}
	}
	index := peer.deployedCreatureIndex
	slot := zonecontent.HeroAbilityBasic
	switch command.Ability.Index {
	case 0:
	case 2:
		slot = zonecontent.HeroAbilitySpecialTwo
	case 3:
		slot = zonecontent.HeroAbilityRandom
	case 6, 7, 8:
		slot = zonecontent.HeroAbilitySpecialOne
		index = command.Ability.Index - 6
	default:
		return zonecontent.HeroAbility{}
	}
	if index >= uint32(len(peer.binding.Creatures)) {
		return zonecontent.HeroAbility{}
	}
	ability, isFound := e.ability.program.HeroAbility(peer.binding.Creatures[index].Noun, slot)
	if !isFound {
		return zonecontent.HeroAbility{}
	}
	if isManualPlacementTrap(ability.AssetName) || isAttackPaymentDeferred(ability.Definition.Name, peer.binding.Mode) ||
		(peer.binding.Mode != game.ModeArena && ability.AssetName == "EnergySentinelActive") {
		ability.Definition.GlobalCooldown.IsKnown = true
		ability.Definition.GlobalCooldown.IsManual = true
	}
	return ability
}

// Templates 832 and 38 pay on the first swing or launch in either mode.
func isAttackPaymentDeferred(name string, mode game.Mode) bool {
	switch name {
	case "EnergySentinelSupport", "ShadowRavagerActive", "LFPoisonRavager_Expunge",
		"LightningTempest_Support", "TechRandom3", "FireRavagerActive", "LightspeedTempestSupport", "SpacetimeRandom1", "AfflictionBolt", "PhantomCharge":
		return true
	case "CastEnrage", "PlasmaSentinelSupport", "TechRandom":
		return true
	case "EnergySentinelActive":
		return mode != game.ModeArena
	}
	return false
}

func (e gameplayActionRuntime) isGlobalCooldownActive(sessionKey string, peer gameplayPeerSession, at time.Time) bool {
	e.registry.mutex.RLock()
	defer e.registry.mutex.RUnlock()
	current, isFound := e.registry.sessions[sessionKey]
	return isFound && current.generation == peer.generation && current.deployedObjectID == peer.deployedObjectID &&
		current.transportGeneration == peer.transportGeneration && !current.globalCooldown(at).end.IsZero()
}

func (e gameplayActionRuntime) publishGlobalCooldown(packet raknet.Packet, peer gameplayPeerSession,
	abilityID uint32, policy sim.GlobalCooldownPolicy, syncStamp uint8, start time.Time, packets [][]byte) {
	acceptedID, isAccepted := raknet.AcceptedAbilityForSync(packets, syncStamp)
	if !isAccepted || peer.deployedCreatureIndex >= uint32(len(peer.globalCooldowns)) {
		return
	}
	key := packet.Address.String()
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	current, isFound := e.registry.sessions[key]
	if !isFound || current.generation != peer.generation || current.transportGeneration != peer.transportGeneration ||
		current.deployedObjectID != peer.deployedObjectID || current.deployedCreatureIndex != peer.deployedCreatureIndex {
		return
	}
	now := e.now()
	cooldown := current.globalCooldown(now)
	if abilityID == acceptedID && policy.IsKnown && !policy.IsManual && !policy.IsExempt {
		cooldown = current.nextGlobalCooldown(start, now, packet.SourceTime)
		current.globalCooldowns[current.deployedCreatureIndex] = cooldown
		e.registry.sessions[key] = current
	}
	if cooldown.sourceEnd != 0 {
		raknet.ApplyAbilityGlobalDeadline(packets, syncStamp, current.deployedObjectID, acceptedID, cooldown.sourceEnd)
	}
}
