package npc

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"time"
)

type slowModifier struct {
	expiresAt     time.Time
	movementScale float32
	attackScale   float32
}

// IsBriarSnared excludes other slows contributed by auras and modifier instances.
func (e *Session) IsBriarSnared(objectID uint32, at time.Time) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.npcs[objectID].IsPublished && !e.npcs[objectID].IsDefeated &&
		e.npcs[objectID].HitPoint > 0 && at.Before(e.npcs[objectID].status.slowExpiresAt)
}

// ApplySlowModifier keeps each instance independent so dispels remove only its contribution.
func (e *Session) ApplySlowModifier(objectID, instanceID uint32, expiresAt time.Time, movementScale, attackScale float32) error {
	if e == nil || objectID == 0 || instanceID == 0 || expiresAt.IsZero() ||
		movementScale <= 0 || movementScale > 1 || attackScale <= 0 || attackScale > 1 ||
		math.IsNaN(float64(movementScale)) || math.IsInf(float64(movementScale), 0) ||
		math.IsNaN(float64(attackScale)) || math.IsInf(float64(attackScale), 0) {
		return errors.New("invalid npc slow modifier")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated {
		return fmt.Errorf("slowModifierMissing: %d", objectID)
	}
	actor.status.slowModifiers = maps.Clone(actor.status.slowModifiers)
	if actor.status.slowModifiers == nil {
		actor.status.slowModifiers = make(map[uint32]slowModifier)
	}
	contribution, isTracked := actor.status.slowModifiers[instanceID]
	if !isTracked {
		// Native handles reuse slots with a new generation. A retired slot's
		// stale contribution cannot survive reuse or grow historical storage.
		for previousID := range actor.status.slowModifiers {
			if uint16(previousID) == uint16(instanceID) {
				delete(actor.status.slowModifiers, previousID)
			}
		}
	}
	contribution.expiresAt = expiresAt
	contribution.movementScale = movementScale
	contribution.attackScale = attackScale
	actor.status.slowModifiers[instanceID] = contribution
	e.npcs[objectID] = actor
	return nil
}

func (e *Session) ClearSlowModifier(objectID, instanceID uint32) {
	if e == nil || objectID == 0 || instanceID == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound {
		return
	}
	if _, isTracked := actor.status.slowModifiers[instanceID]; !isTracked {
		return
	}
	actor.status.slowModifiers = maps.Clone(actor.status.slowModifiers)
	delete(actor.status.slowModifiers, instanceID)
	e.npcs[objectID] = actor
}

func (e status) slowEnd() time.Time {
	expiresAt := e.slowExpiresAt
	for _, contribution := range e.slowModifiers {
		if expiresAt.Before(contribution.expiresAt) {
			expiresAt = contribution.expiresAt
		}
	}
	return expiresAt
}

// Build 103 9E2680 adds modifiers to attributes 48 and 23. Profiles already
// include affixes, so return the ratio between the final and original speeds.
func (e Snapshot) SlowScalesAt(at time.Time, auraSlow float32) SlowScales {
	movementPenalty, attackPenalty := float64(auraSlow), float64(0)
	if at.Before(e.status.slowExpiresAt) {
		movementPenalty += 1 - float64(e.status.slowMovementScale)
		attackPenalty += 1 - float64(e.status.slowAttackScale)
	}
	for _, contribution := range e.status.slowModifiers {
		if at.Before(contribution.expiresAt) {
			movementPenalty += 1 - float64(contribution.movementScale)
			attackPenalty += 1 - float64(contribution.attackScale)
		}
	}
	movement := max(float32(0.05), 1+EffectiveMovementSpeedBuffAt(e.Plan, at))
	attack := max(float32(0.1), 1+EffectiveAttackSpeedBonus(e.Plan))
	// Keep the simulation's positive floor for movement and timing divisions.
	return SlowScales{
		Movement: max(float32(0.05), movement*areaShiftMovementScale(e, at)-float32(movementPenalty)) / movement,
		Attack:   max(float32(0.1), attack-float32(attackPenalty)) / attack,
	}
}
