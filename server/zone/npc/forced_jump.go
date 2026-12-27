package npc

import (
	"errors"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

// IsJumping identifies a sampled pose that can change within one movement revision.
func (e Snapshot) IsJumping() bool {
	return e.forcedTravel != nil && e.Plan.Position != e.forcedTravel.Destination && e.LandingDelay() > 0
}

func (e Snapshot) LandingDelay() time.Duration {
	return max(0, time.Until(e.status.forcedJumpExpiresAt))
}

// BeginForcedJump publishes a new movement revision and its action hold atomically.
func (e *Session) BeginForcedJump(plan AttackPlan, destination game.Vec3, at time.Time, travel, outro time.Duration) error {
	if !zonegeometry.IsFinite(plan.TargetPosition) || !zonegeometry.IsFinite(destination) || travel < 0 || outro < 0 {
		return errors.New("invalid forced jump")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	objectID := plan.TargetObjectID
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated {
		return errors.New("jump target unavailable")
	}
	actor.forcedTravel = &game.ForcedTravel{Origin: plan.TargetPosition, Destination: destination, StartedAt: at, Duration: travel}
	actor.Plan.Position = destination
	actor.PositionRevision++
	expiresAt := at.Add(travel + outro)
	if actor.status.forcedJumpExpiresAt.Before(expiresAt) {
		actor.status.forcedJumpExpiresAt = expiresAt
	}
	e.npcs[objectID] = actor
	return nil
}

func (e Snapshot) sampleJump(at time.Time) Snapshot {
	if e.forcedTravel != nil && e.Plan.Position == e.forcedTravel.Destination {
		e.Plan.Position = e.forcedTravel.PositionAt(at)
	}
	return e
}

func (e *Session) BeginBinaryBossDisplacement(objectID, instanceID uint32, expiresAt time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || actor.HitPoint <= 0 {
		return false
	}
	actor.status.binaryDisplacementInstanceID = instanceID
	actor.status.binaryDisplacementExpiresAt = expiresAt
	e.npcs[objectID] = actor
	return true
}

func (e *Session) ClearBinaryBossDisplacement(objectID, instanceID uint32) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.status.binaryDisplacementInstanceID != instanceID {
		return
	}
	actor.status.binaryDisplacementInstanceID = 0
	actor.status.binaryDisplacementExpiresAt = time.Time{}
	e.npcs[objectID] = actor
}

// ForcedJumpProfile describes the build-103 JumpInDirection call and the
// modifier behavior after the jump completes.
type ForcedJumpProfile struct {
	ArcParameters [3]float32
	Outro         time.Duration
}

func (e ActionProfile) NativeForcedJump() (ForcedJumpProfile, bool) {
	// Build 103 Knockback template 921. Subclasses retain this arc unless
	// they explicitly assign their own jump-height fields.
	jump := ForcedJumpProfile{ArcParameters: [3]float32{2, 4, 4}}
	switch e.ModifierName {
	case "NomadShielderBashKnockback", "CryosBoss_Knockback", "ShadowBoss_Knockback",
		"ZelemBoss_Knockback", "Deploy_Knockback", "QuantumKnockbackModifier",
		"InstrumentKnockbackModifier", "GravityOrb_Knockback":
		jump.Outro = 500 * time.Millisecond
	case "ZelemChargeupKnockback":
		jump.Outro = 750 * time.Millisecond
	case "ZelemSpecialTwo_Knockback":
		jump.Outro = 300 * time.Millisecond
	case "KnockbackModifier":
		jump.Outro = time.Second
	case "GroundSlamKnockup":
		jump.ArcParameters[2] = 0.1
	case "NomadBioSpecialOneKnockbackModifier":
		jump.ArcParameters = [3]float32{4, 5, 0.5}
		jump.Outro = time.Second
	case "ZelemSpecialTwo_Tractor", "SpectraObjectPull_Tractor":
		// Pull template 967 omits the three height arguments. Build 103's
		// JumpInDirection reads omitted numbers as zero.
		jump = ForcedJumpProfile{Outro: 400 * time.Millisecond}
	default:
		return ForcedJumpProfile{}, false
	}
	return jump, true
}
