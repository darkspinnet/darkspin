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
	ExpiresAt     time.Time
	Radius        float32
	Force         float32
	ForceForMover float32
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

func (e *Session) GravityField(objectID uint32, now time.Time) GravityField {
	e.mu.RLock()
	defer e.mu.RUnlock()
	field := e.gravityFields[objectID]
	if !now.Before(field.ExpiresAt) {
		return GravityField{}
	}
	return field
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

type GravityOrbPlacement struct {
	SourcePosition  game.Vec3
	Targets         []GravityOrbTarget
	OwnedObjects    []GravityOrbTarget
	FootprintRadius float32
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
		delta := req.SourcePosition.Sub(target.Position)
		length := delta.Length()
		position := target.Position
		if length > 0 {
			position = position.Add(delta.Scale((target.FootprintRadius + profile.CoreOrbRadius) / length))
		}
		if !gravityOrbPositionOverlaps(position, req.OwnedObjects, positions, req.FootprintRadius, profile.MinimumSeparation) {
			return position, true, nil
		}
	}
	for attempt := 0; attempt < 4; attempt++ {
		targetIndex, err := random.Index(uint32(len(req.Targets)))
		if err != nil {
			return game.Vec3{}, false, fmt.Errorf("orbTargetDraw: %w", err)
		}
		delta := req.Targets[targetIndex].Position.Sub(req.SourcePosition)
		angle := math.Atan2(float64(delta.Y), float64(delta.X)) + (random.Float64()-0.5)*float64(profile.SummoningArc)
		radius := profile.MinimumSummonDistance + float32(random.Float64())*(profile.MaximumSummonDistance-profile.MinimumSummonDistance)
		position := req.SourcePosition.Add(game.Vec3{X: float32(math.Cos(angle)) * radius, Y: float32(math.Sin(angle)) * radius})
		if mesh != nil {
			projected, isProjected, projectErr := zonenavigation.ProjectPosition(mesh, position, req.FootprintRadius)
			if projectErr != nil {
				return game.Vec3{}, false, fmt.Errorf("orbFloor: %w", projectErr)
			}
			if !isProjected {
				continue
			}
			position = projected
		}
		if !gravityOrbPositionOverlaps(position, req.OwnedObjects, positions, req.FootprintRadius, profile.MinimumSeparation) {
			return position, true, nil
		}
	}
	return game.Vec3{}, false, nil
}

func gravityOrbPositionOverlaps(position game.Vec3, ownedObjects []GravityOrbTarget, positions []game.Vec3, footprintRadius, separation float32) bool {
	for _, existing := range ownedObjects {
		if existing.Position.Sub(position).Length() < separation+existing.FootprintRadius {
			return true
		}
	}
	for _, previous := range positions {
		if previous.Sub(position).Length() < separation+footprintRadius {
			return true
		}
	}
	return false
}
