package npc

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	basenavigation "github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/sim"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
)

type GravityOrbProfile struct {
	Cast                       ActionProfile
	NounName                   string
	BaseOrbCount               uint32
	AddedOrbPerPlayer          uint32
	MaximumTargetDistance      float32
	CoreOrbRadius              float32
	MinimumSummonDistance      float32
	MaximumSummonDistance      float32
	MinimumSeparation          float32
	SummoningArc               float32
	Radius                     float32
	PlayerPullDistance         float32
	ProjectilePullDistance     float32
	ExplosionKnockbackDistance float32
	ActivationDelay            time.Duration
	InstabilityDelay           time.Duration
	Lifetime                   time.Duration
	CooldownModifyPeriod       time.Duration
	CooldownModifyAmount       time.Duration
	LifecyclePollPeriod        time.Duration
	StartupEffectName          string
	StableEffectName           string
	UnstableEffectName         string
	FizzleEffectName           string
}

type GravityField struct {
	ExpiresAt         time.Time
	Radius            float32
	Force             float32
	ForceForMover     float32
	FeedOwnerObjectID uint32
	FeedUntil         time.Time
}

func IsSummonedGravityOrb(plan SpawnPlan) bool {
	return plan.OwnerObjectID != 0 && strings.EqualFold(plan.NounName, "ZelemGravityOrb.Noun")
}

func (e *Session) SetGravityField(objectID uint32, field GravityField) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if field.Radius <= 0 {
		delete(e.gravityFields, objectID)
		return
	}
	npc, isFound := e.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return
	}
	if e.gravityFields == nil {
		e.gravityFields = make(map[uint32]GravityField)
	}
	e.gravityFields[objectID] = field
}

// HasGravityFields avoids sampling movement on maps without active wells.
func (e *Session) HasGravityFields() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return len(e.gravityFields) != 0
}

// MoverGravity sums hostile fields using build 103's planar footprint gap at 0x9bee82.
func (e *Session) MoverGravity(position game.Vec3, radius float32, now time.Time) sim.Position {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var force sim.Position
	for id, field := range e.gravityFields {
		source, isFound := e.npcs[id]
		if !isFound || !source.IsPublished || source.IsDefeated || source.Faction != FactionNonPlayerAligned ||
			!now.Before(field.ExpiresAt) || field.Radius <= 0 || field.ForceForMover == 0 {
			continue
		}
		offset := position.Sub(source.Plan.Position)
		distance := float32(math.Hypot(float64(offset.X), float64(offset.Y)))
		gap := max(float32(0), distance-radius-source.Plan.ActorFootprintRadius())
		if distance == 0 || gap >= field.Radius {
			continue
		}
		scale := field.ForceForMover * (1 - gap/field.Radius) / distance
		force.X += offset.X * scale
		force.Y += offset.Y * scale
	}
	return force
}

func (e *Session) GravityField(objectID uint32, now time.Time) GravityField {
	e.mu.RLock()
	defer e.mu.RUnlock()
	field := e.gravityFields[objectID]
	if !now.Before(field.ExpiresAt) {
		return GravityField{}
	}
	owner, isOwnerFound := e.npcs[field.FeedOwnerObjectID]
	if !isOwnerFound || owner.IsDefeated || owner.HitPoint <= 0 || !now.Before(field.FeedUntil) {
		field.FeedOwnerObjectID = 0
	}
	return field
}

func (e *Session) StopGravityOrbFeed(objectID uint32) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stopGravityOrbFeedLocked(objectID, e.gravityFields[objectID])
}

func (e *Session) stopGravityOrbFeedLocked(objectID uint32, field GravityField) bool {
	if field.FeedOwnerObjectID == 0 {
		return false
	}
	field.FeedOwnerObjectID = 0
	field.FeedUntil = time.Time{}
	e.gravityFields[objectID] = field
	return true
}

func (e *Session) RetireGravityOrbFeeds(now time.Time) []uint32 {
	e.mu.Lock()
	defer e.mu.Unlock()
	var objectIDs []uint32
	for objectID, field := range e.gravityFields {
		if field.FeedOwnerObjectID == 0 {
			continue
		}
		orb, isOrbFound := e.npcs[objectID]
		owner, isOwnerFound := e.npcs[field.FeedOwnerObjectID]
		if isOrbFound && !orb.IsDefeated && orb.HitPoint > 0 && isOwnerFound && !owner.IsDefeated &&
			owner.HitPoint > 0 && now.Before(field.FeedUntil) {
			continue
		}
		e.stopGravityOrbFeedLocked(objectID, field)
		objectIDs = append(objectIDs, objectID)
	}
	slices.Sort(objectIDs)
	return objectIDs
}

func (e *Session) RetireGravityFields(now time.Time) []uint32 {
	e.mu.Lock()
	defer e.mu.Unlock()
	var objectIDs []uint32
	for objectID, field := range e.gravityFields {
		npc, isLive := e.npcs[objectID]
		if isLive && !npc.IsDefeated && now.Before(field.ExpiresAt) {
			continue
		}
		delete(e.gravityFields, objectID)
		objectIDs = append(objectIDs, objectID)
	}
	slices.Sort(objectIDs)
	return objectIDs
}

func ZelemGravityOrbProfile(nounName string) (GravityOrbProfile, bool) {
	switch strings.ToLower(nounName) {
	case "zelemboss.noun", "zelemboss_2.noun", "zelemboss_3.noun":
		return gravityOrbProfile(ActionProfile{
			Family: ActionRetainedArea, AbilityName: "SummonGravityOrb",
			AnimationName: "zlm_boss_sp_attack1",
			HitDelay:      2200 * time.Millisecond, ReleaseDelay: 3700 * time.Millisecond,
			Cooldown: 10 * time.Second, Range: 50, MovementSpeed: 5,
		}), true
	default:
		return GravityOrbProfile{}, false
	}
}

func gravityOrbProfile(cast ActionProfile) GravityOrbProfile {
	profile := GravityOrbProfile{
		Cast:         cast,
		NounName:     "ZelemGravityOrb.Noun",
		BaseOrbCount: 1, AddedOrbPerPlayer: 1,
		MaximumTargetDistance: 50, CoreOrbRadius: 1,
		MinimumSummonDistance: 6, MaximumSummonDistance: 12,
		MinimumSeparation: 1.5, SummoningArc: math.Pi * 0.5,
		Radius: 8, ActivationDelay: time.Second, InstabilityDelay: 10 * time.Second,
		CooldownModifyPeriod: time.Second,
		CooldownModifyAmount: -time.Second, LifecyclePollPeriod: 500 * time.Millisecond,
		StartupEffectName:  "gravity_orb_startup.ServerEventDef",
		StableEffectName:   "gravity_orb_stable.ServerEventDef",
		UnstableEffectName: "gravity_orb_unstable.ServerEventDef",
		FizzleEffectName:   "gravity_orb_fizzle.ServerEventDef",
	}
	return profile.WithPassiveRank(1)
}

// WithPassiveRank uses the new orb's own startup rank for GravityOrbPassive
// and the explosion it requests with GetRank.
func (e GravityOrbProfile) WithPassiveRank(rank int32) GravityOrbProfile {
	rankIndex := max(int32(1), min(int32(3), rank)) - 1
	e.PlayerPullDistance = [...]float32{2, 2.5, 3}[rankIndex]
	e.ProjectilePullDistance = [...]float32{200, 250, 300}[rankIndex]
	e.ExplosionKnockbackDistance = [...]float32{8, 10, 12}[rankIndex]
	e.Lifetime = [...]time.Duration{14 * time.Second, 12 * time.Second, 10 * time.Second}[rankIndex]
	return e
}

// Build 103 GravityOrbExplode, followed by the GravityOrb_Knockback modifier
// on targets for which TakeDamage succeeds.
func GravityOrbExplosionProfile(orb GravityOrbProfile) ActionProfile {
	return ActionProfile{
		AbilityName: "GravityOrbExplode", Family: ActionRetainedArea,
		Radius: 5, MinimumDamage: 16, MaximumDamage: 24,
		DamageType: 1, DamageSource: 1, DescriptorMask: 1<<3 | 1<<7,
		IsDamageProfileKnown: true, IsRetainedVolumeDamage: true,
		ForcedMovementSpeed: 20, ForcedMovementDistance: orb.ExplosionKnockbackDistance,
		ForcedMovementReactionName: "react_knockback", ModifierName: "GravityOrb_Knockback",
	}
}

func GravityOrbPushCooldown(
	cooldown time.Duration, orbElapsed time.Duration, orbCount uint32,
	profile GravityOrbProfile,
) time.Duration {
	if cooldown <= 0 || orbElapsed < 0 || orbCount == 0 ||
		profile.CooldownModifyPeriod <= 0 ||
		profile.CooldownModifyAmount >= 0 || profile.LifecyclePollPeriod <= 0 {
		return cooldown
	}
	firstTick := profile.ActivationDelay + profile.LifecyclePollPeriod
	lastTick := profile.InstabilityDelay + profile.LifecyclePollPeriod
	for firstTick <= orbElapsed {
		firstTick += profile.CooldownModifyPeriod
	}
	remaining := cooldown
	readyDelay := time.Duration(0)
	cursor := orbElapsed
	reduction := -profile.CooldownModifyAmount * time.Duration(orbCount)
	for tick := firstTick; tick <= lastTick; tick += profile.CooldownModifyPeriod {
		wait := tick - cursor
		if remaining <= wait {
			return readyDelay + remaining
		}
		remaining -= wait
		readyDelay += wait
		remaining -= reduction
		if remaining <= 0 {
			return readyDelay
		}
		cursor = tick
	}
	return readyDelay + remaining
}

type GravityOrbTarget struct {
	Position        game.Vec3
	FootprintRadius float32
}

type GravityOrbOccupant struct {
	Position      game.Vec3
	SpatialRadius float32
}

type GravityOrbPlacement struct {
	SourcePosition  game.Vec3
	CasterPosition  game.Vec3
	Targets         []GravityOrbTarget
	OwnedObjects    []GravityOrbOccupant
	FootprintRadius float32
	SpatialRadius   float32
	Profile         GravityOrbProfile
}

func PlanGravityOrbPositions(mesh *basenavigation.Mesh, random *sim.SimulatorRandom,
	req GravityOrbPlacement,
) ([]game.Vec3, error) {
	profile := req.Profile
	if len(req.Targets) == 0 {
		return nil, nil
	}
	if random == nil || profile.MinimumSummonDistance <= 0 ||
		profile.MaximumSummonDistance < profile.MinimumSummonDistance ||
		profile.SummoningArc <= 0 || profile.MinimumSeparation <= 0 || profile.CoreOrbRadius <= 0 {
		return nil, errors.New("gravity orb placement invalid")
	}
	count := profile.BaseOrbCount + uint32(len(req.Targets))*profile.AddedOrbPerPlayer
	positions := make([]game.Vec3, 0, count)
	for index := uint32(0); index < count; index++ {
		position, isFound, err := gravityOrbPosition(mesh, random, req, positions, index)
		if err != nil {
			return nil, fmt.Errorf("orbPlacement[%d]: %w", index, err)
		}
		if isFound {
			position.Z++
			positions = append(positions, position)
		}
	}
	return positions, nil
}

func gravityOrbPosition(mesh *basenavigation.Mesh, random *sim.SimulatorRandom,
	req GravityOrbPlacement, positions []game.Vec3, index uint32,
) (game.Vec3, bool, error) {
	profile := req.Profile
	if index < uint32(len(req.Targets)) {
		target := req.Targets[index]
		direction := gravityOrbDirection(req.CasterPosition.Sub(target.Position))
		position := target.Position.Add(direction.Scale(target.FootprintRadius + profile.CoreOrbRadius))
		if !gravityOrbPositionOverlaps(position, req.OwnedObjects, positions, req.SpatialRadius, profile.MinimumSeparation) {
			return position, true, nil
		}
	}
	for range 4 {
		targetIndex, err := random.Index(uint32(len(req.Targets)))
		if err != nil {
			return game.Vec3{}, false, fmt.Errorf("orbTargetDraw: %w", err)
		}
		direction := gravityOrbDirection(req.Targets[targetIndex].Position.Sub(req.CasterPosition))
		position, isFound, err := gravityOrbConePosition(mesh, random, req, direction)
		if err != nil {
			return game.Vec3{}, false, fmt.Errorf("orbCone: %w", err)
		}
		if isFound && !gravityOrbPositionOverlaps(position, req.OwnedObjects, positions, req.SpatialRadius, profile.MinimumSeparation) {
			return position, true, nil
		}
	}
	return game.Vec3{}, false, nil
}

func gravityOrbConePosition(mesh *basenavigation.Mesh, random *sim.SimulatorRandom,
	req GravityOrbPlacement, direction game.Vec3,
) (game.Vec3, bool, error) {
	profile := req.Profile
	centerAngle := math.Atan2(float64(direction.Y), float64(direction.X))
	coneCosine := float32(math.Cos(float64(profile.SummoningArc) * 0.5))
	// Build 103's Navigation.lua retries the same target's cone four times
	// before Summon Gravity Orb picks its next fallback target.
	for range 4 {
		angle := centerAngle + (random.Float64()-0.5)*float64(profile.SummoningArc)
		radius := profile.MinimumSummonDistance + float32(random.Float64())*(profile.MaximumSummonDistance-profile.MinimumSummonDistance)
		position := req.SourcePosition.Add(game.Vec3{X: float32(math.Cos(angle)) * radius, Y: float32(math.Sin(angle)) * radius})
		if mesh != nil {
			projected, isProjected, err := zonenavigation.ProjectPosition(mesh, position, req.FootprintRadius)
			if err != nil {
				return game.Vec3{}, false, fmt.Errorf("orbFloor: %w", err)
			}
			if !isProjected {
				continue
			}
			position = projected
		}
		delta := position.Sub(req.SourcePosition)
		distance := delta.Length()
		if distance < profile.MinimumSummonDistance || distance > profile.MaximumSummonDistance {
			continue
		}
		candidateDirection := gravityOrbDirection(delta)
		if candidateDirection.X*direction.X+candidateDirection.Y*direction.Y > coneCosine {
			return position, true, nil
		}
	}
	return game.Vec3{}, false, nil
}

func gravityOrbDirection(delta game.Vec3) game.Vec3 {
	length := math.Sqrt(float64(delta.X*delta.X+delta.Y*delta.Y+delta.Z*delta.Z) + 1e-8)
	return delta.Scale(float32(1 / length))
}

func gravityOrbPositionOverlaps(position game.Vec3, ownedObjects []GravityOrbOccupant, positions []game.Vec3, spatialRadius, separation float32) bool {
	for _, existing := range ownedObjects {
		if zonegeometry.ContainsSphereStrict(existing.Position, position, separation+existing.SpatialRadius) {
			return true
		}
	}
	for _, previous := range positions {
		if zonegeometry.ContainsSphereStrict(previous, position, separation+spatialRadius) {
			return true
		}
	}
	return false
}
