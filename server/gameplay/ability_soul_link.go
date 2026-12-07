package gameplay

import (
	"errors"
	"fmt"

	"github.com/darkspinnet/darkspin/server/squad"
	zonehero "github.com/darkspinnet/darkspin/server/zone/hero"
)

type soulLinkShare struct {
	creatureIndex uint32
	hitPoint      float32
	damage        float32
}

type soulLinkDistribution struct {
	activeDamage float32
	shares       []soulLinkShare
}

func (e gameplayPeerSession) prepareSoulLinkDamage(
	damage float32,
) (soulLinkDistribution, error) {
	distribution := soulLinkDistribution{activeDamage: damage}
	if damage <= 0 || e.squad == nil || !e.hasSoulLinkModifier() {
		return distribution, nil
	}
	livingCount := e.squad.LivingCount()
	if livingCount <= 1 {
		return distribution, nil
	}
	distribution.activeDamage = damage / float32(livingCount)
	distribution.shares = make([]soulLinkShare, 0, livingCount-1)
	for index := uint32(0); index < squad.Size; index++ {
		if index == e.deployedCreatureIndex {
			continue
		}
		character, isFound := e.squad.Character(index)
		if !isFound {
			return soulLinkDistribution{}, fmt.Errorf(
				"soulLinkCharacter[%d]: %w", index, errors.New("missing"),
			)
		}
		if !character.IsAvailable || character.HitPoints <= 0 {
			continue
		}
		hitPoint := max(float32(0), character.HitPoints-distribution.activeDamage)
		distribution.shares = append(distribution.shares, soulLinkShare{
			creatureIndex: index, hitPoint: hitPoint,
			damage: character.HitPoints - hitPoint,
		})
	}
	return distribution, nil
}

func (e soulLinkDistribution) commit(
	peerSession *gameplayPeerSession,
) ([][]byte, float32, error) {
	if peerSession == nil || peerSession.squad == nil {
		return nil, 0, errors.New("soul link squad unavailable")
	}
	packets := make([][]byte, len(e.shares))
	for index, share := range e.shares {
		packet, err := peerSession.marshalCampaignCharacterResourceAt(
			share.creatureIndex, share.hitPoint,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("soulLinkResource[%d]: %w", index, err)
		}
		packets[index] = packet
	}
	totalDamage := float32(0)
	for index, share := range e.shares {
		_, err := peerSession.squad.SetHitPoints(
			share.creatureIndex, share.hitPoint,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("soulLinkHealth[%d]: %w", index, err)
		}
		totalDamage += share.damage
	}
	return packets, totalDamage, nil
}

func (e gameplayPeerSession) soulLinkHealingShares(overflow float32, directHealings []zoneSquadHealing) []zoneSquadHealing {
	if overflow <= 0 || e.squad == nil || !e.hasSoulLinkModifier() {
		return nil
	}
	var hitPoints [squad.Size]float32
	var maximumHitPoints [squad.Size]float32
	var areEligible [squad.Size]bool
	eligibleCount := 0
	for index := uint32(0); index < squad.Size; index++ {
		character, isFound := e.squad.Character(index)
		if index == e.deployedCreatureIndex || !isFound || !character.IsAvailable || character.HitPoints <= 0 {
			continue
		}
		hitPoints[index] = character.HitPoints
		maximumHitPoints[index] = e.characterHitPointMaximum(index)
		areEligible[index] = true
		eligibleCount++
	}
	for _, directHealing := range directHealings {
		if areEligible[directHealing.creatureIndex] {
			hitPoints[directHealing.creatureIndex] = directHealing.hitPoint
		}
	}
	startingHitPoints := hitPoints
	// Build 103 makes one pass for any positive overflow, then redistributes
	// when a capped recipient leaves more than 0.1 for the remaining squad.
	for eligibleCount > 0 {
		share := overflow / float32(eligibleCount)
		for index, isEligible := range areEligible {
			if !isEligible {
				continue
			}
			room := max(float32(0), maximumHitPoints[index]-hitPoints[index])
			if share > room {
				areEligible[index] = false
				eligibleCount--
			}
			amount := min(share, room)
			hitPoints[index] += amount
			overflow -= amount
		}
		if float64(overflow) <= 0.1 {
			break
		}
	}
	var shares []zoneSquadHealing
	for index, hitPoint := range hitPoints {
		if hitPoint <= startingHitPoints[index] {
			continue
		}
		creatureIndex := uint32(index)
		shares = append(shares, zoneSquadHealing{
			creatureIndex: creatureIndex, objectID: zonehero.ObjectID(e.binding.Slot, creatureIndex),
			hitPoint: hitPoint, amount: hitPoint - startingHitPoints[index],
		})
	}
	return shares
}

// commitHeroHealing applies a reduced, capped heal and publishes the bench
// resource changes caused by Soul Link. The caller owns direct heal feedback.
func (e *gameplayPeerSession) commitHeroHealing(creatureIndex uint32, previousHitPoint, hitPoint, requestedAmount float32) ([][]byte, error) {
	if e.squad == nil || e.squad.IsGameOver() || previousHitPoint <= 0 {
		return nil, nil
	}
	var shares []zoneSquadHealing
	if creatureIndex == e.deployedCreatureIndex {
		headroom := max(float32(0), e.characterHitPointMaximum(creatureIndex)-previousHitPoint)
		shares = e.soulLinkHealingShares(requestedAmount-headroom, nil)
	}
	if len(shares) == 0 {
		if hitPoint <= previousHitPoint {
			return nil, nil
		}
		isGameOver, err := e.setCampaignCharacterHitPoints(creatureIndex, hitPoint)
		if err != nil {
			return nil, fmt.Errorf("healCharacterCommit: %w", err)
		}
		if isGameOver {
			return nil, errors.New("healed squad became terminal")
		}
		return nil, nil
	}
	packets := make([][]byte, 0, len(shares))
	for _, share := range shares {
		packet, err := e.marshalCampaignCharacterResourceAt(share.creatureIndex, share.hitPoint)
		if err != nil {
			return nil, fmt.Errorf("healOverflowResource[%d]: %w", share.creatureIndex, err)
		}
		packets = append(packets, packet)
	}
	if hitPoint > previousHitPoint {
		shares = append(shares, zoneSquadHealing{
			creatureIndex: creatureIndex, hitPoint: hitPoint, amount: hitPoint - previousHitPoint,
		})
	}
	err := e.commitZoneSquadHealing(shares)
	if err != nil {
		return nil, fmt.Errorf("healOverflowCommit: %w", err)
	}
	return packets, nil
}

func (e gameplayPeerSession) addSquadHealOverflow(healings []zoneSquadHealing, overflow float32) []zoneSquadHealing {
	for _, share := range e.soulLinkHealingShares(overflow, healings) {
		isAlreadyHealing := false
		for index := range healings {
			if healings[index].creatureIndex != share.creatureIndex {
				continue
			}
			healings[index].hitPoint = share.hitPoint
			healings[index].amount += share.amount
			isAlreadyHealing = true
			break
		}
		if !isAlreadyHealing {
			healings = append(healings, share)
		}
	}
	return healings
}
