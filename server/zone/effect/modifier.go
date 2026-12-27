package effect

import (
	"errors"
	"fmt"
	"sync"

	"github.com/darkspinnet/darkspin/server/game"
)

const (
	modifierPoolCapacity      = 2048
	nounModifierGeneration    = uint16(0xfffe)
	nounAffixGenerationStart  = nounModifierGeneration - game.MaxCampaignNPCAffixCount
	nounSwiftGeneration       = nounAffixGenerationStart - 1
	nounAuraCount             = 9
	nounCaptainGeneration     = nounSwiftGeneration - nounAuraCount - 1
	nounPassiveGeneration     = nounCaptainGeneration - 1
	firstHeroAuraCount        = 3
	HeroAuraCount             = 11
	blastopodStanceGeneration = nounPassiveGeneration - firstHeroAuraCount - 1
	heroAuraGenerationFloor   = blastopodStanceGeneration - (HeroAuraCount - firstHeroAuraCount)
	timedPassiveGeneration    = heroAuraGenerationFloor - 1
)

type modifierSlot struct {
	generation  uint16
	isAllocated bool
}

// ModifierPool reproduces build 103's 32-bit component-216 handle shape.
type ModifierPool struct {
	mutex          sync.Mutex
	slot           [modifierPoolCapacity]modifierSlot
	freeSlots      []uint16
	nextGeneration uint16
}

// NewModifierPool creates a pool with every handle slot available.
func NewModifierPool() *ModifierPool {
	freeSlots := make([]uint16, modifierPoolCapacity)
	for index := range freeSlots {
		freeSlots[modifierPoolCapacity-1-index] = uint16(index)
	}
	return &ModifierPool{freeSlots: freeSlots}
}

// Allocate reserves a modifier handle.
func (p *ModifierPool) Allocate() (uint32, error) {
	if p == nil {
		return 0, errors.New("nil modifier pool")
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if len(p.freeSlots) == 0 {
		return 0, errors.New("modifier pool exhausted")
	}
	last := len(p.freeSlots) - 1
	slot := p.freeSlots[last]
	p.freeSlots = p.freeSlots[:last]
	p.nextGeneration++
	for p.nextGeneration == 0 ||
		(p.nextGeneration >= timedPassiveGeneration && p.nextGeneration <= nounModifierGeneration) {
		p.nextGeneration++
	}
	p.slot[slot] = modifierSlot{
		generation: p.nextGeneration, isAllocated: true,
	}
	return uint32(p.nextGeneration)<<16 | uint32(slot), nil
}

// NounModifierInstanceID returns the stable handle used by permanent modifiers
// constructed with an NPC noun rather than allocated by an ability runtime.
func NounModifierInstanceID(objectID uint32) uint32 {
	return uint32(nounModifierGeneration)<<16 | uint32(uint16(objectID))
}

// NounCaptainModifierInstanceID remains stable when a captain is replayed to
// a joining client and does not overlap elite, affix, aura, or pooled handles.
func NounCaptainModifierInstanceID(objectID uint32) uint32 {
	return uint32(nounCaptainGeneration)<<16 | uint32(uint16(objectID))
}

// NounPassiveModifierInstanceID identifies the permanent AI-owned spawn modifier.
func NounPassiveModifierInstanceID(objectID uint32) uint32 {
	return uint32(nounPassiveGeneration)<<16 | uint32(uint16(objectID))
}

// TimedPassiveInstanceID reserves a replayable child distinct from the permanent passive.
func TimedPassiveInstanceID(objectID uint32) uint32 {
	return uint32(timedPassiveGeneration)<<16 | uint32(uint16(objectID))
}

func BlastopodStanceInstanceID(objectID uint32) uint32 {
	return uint32(blastopodStanceGeneration)<<16 | uint32(uint16(objectID))
}

// NounSwiftModifierInstanceID is separate from permanent class affixes and
// pooled ability instances, and survives replay of the retained aura state.
func NounSwiftModifierInstanceID(objectID uint32) uint32 {
	return uint32(nounSwiftGeneration)<<16 | uint32(uint16(objectID))
}

// NounAuraModifierInstanceID reserves one stable handle per recipient and aura
// child, below the existing Swift/affix handles and outside pooled lifetimes.
func NounAuraModifierInstanceID(objectID uint32, auraIndex int) (uint32, error) {
	if auraIndex < 0 || auraIndex >= nounAuraCount {
		return 0, errors.New("noun aura index invalid")
	}
	generation := nounSwiftGeneration - 1 - uint16(auraIndex)
	return uint32(generation)<<16 | uint32(uint16(objectID)), nil
}

// HeroAuraModifierInstanceID gives every observer the same recipient modifier
// identity without borrowing a pooled handle for an open-ended passive aura.
func HeroAuraModifierInstanceID(objectID uint32, auraIndex uint8) (uint32, error) {
	if objectID == 0 || auraIndex >= HeroAuraCount {
		return 0, fmt.Errorf("hero aura recipient invalid object=%d aura=%d", objectID, auraIndex)
	}
	generation := nounPassiveGeneration - 1 - uint16(auraIndex)
	if auraIndex >= firstHeroAuraCount {
		// Keep the existing Blastopod and first three aura handles stable.
		generation--
	}
	return uint32(generation)<<16 | uint32(uint16(objectID)), nil
}

// NounAffixModifierInstanceID gives each authored affix a distinct permanent
// handle, stable across replay and disjoint from elite and ability modifiers.
func NounAffixModifierInstanceID(objectID uint32, affixIndex int) (uint32, error) {
	if affixIndex < 0 || affixIndex >= game.MaxCampaignNPCAffixCount {
		return 0, errors.New("noun affix index invalid")
	}
	generation := nounAffixGenerationStart + uint16(affixIndex)
	return uint32(generation)<<16 | uint32(uint16(objectID)), nil
}

// Release returns a live modifier handle to the pool.
func (p *ModifierPool) Release(instanceID uint32) error {
	if p == nil {
		return errors.New("nil modifier pool")
	}
	slot := uint16(instanceID)
	generation := uint16(instanceID >> 16)
	if int(slot) >= len(p.slot) || generation == 0 {
		return fmt.Errorf("instance ID invalid: %#x", instanceID)
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	state := p.slot[slot]
	if !state.isAllocated || state.generation != generation {
		return fmt.Errorf("instance ID stale: %#x", instanceID)
	}
	p.slot[slot].isAllocated = false
	p.freeSlots = append(p.freeSlots, slot)
	return nil
}
