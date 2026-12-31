package companion

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const CompatibilityAggroRadius = 10
const CompatibilityMovementSpeed = 6

const attackRangeTolerance = 0.25
const minimumPursuitDuration = 50 * time.Millisecond

type Actor struct {
	Navigation                navigation.ActorNavigation
	navigationMesh            *navigation.Mesh
	hordeGateContactMarkerID  uint32
	followPaths               []game.Vec3
	pursuitPaths              []game.Vec3
	ActorFootprint            *game.NavigationFootprint
	UserID                    uint64
	PeerGeneration            uint64
	ObjectID                  uint32
	OwnerObjectID             uint32
	Noun                      uint32
	Position                  game.Vec3
	Facing                    game.Vec3
	FootprintRadius           float32
	AggroRadius               float32
	HitPoint                  float32
	MaximumHitPoint           float32
	DeathRevision             uint64
	lifeRevision              uint64
	BodyScale                 float32
	IsTargetable              bool
	IsCombatant               bool
	IsAbilityCooldown         bool
	IsAttackDisabled          bool
	IsSageCompanion           bool
	IsAbilityControlled       bool
	IsStationary              bool
	IsFollowManaged           bool
	Orbit                     Orbit
	SpawnMovementEndsAt       time.Time
	IsIntangible              bool
	AbilityAnimation          string
	EntrancePhase             EntrancePhase
	TargetObjectID            uint32
	PursuitObjectID           uint32
	PursuitPosition           game.Vec3
	PursuitRevision           uint64
	pursuitSource             game.Vec3
	pursuitStartedAt          time.Time
	pursuitDeadline           time.Time
	isForcedPursuit           bool
	CooldownEnd               time.Time
	AttackReleaseEnd          time.Time
	silenceExpiresAt          time.Time
	silenceModifiers          map[uint32]time.Time
	silenceLeases             map[uint32]struct{}
	silenceImmunity           float32
	poisonImmunity            float32
	DamageBuff                float32
	DirectAttackDamage        float32
	EnergyDamageBuff          float32
	AttackSpeed               float32
	CooldownReduction         float32
	MovementSpeedBuff         float32
	MirroredAttributes        MirroredAttributes
	buffModifiers             map[uint32]Buff
	maximumHitPointModifierID uint32
	maximumHitPointBase       float32
	movementModifierBuff      float32
	movementModifierExpiry    time.Time
	MovementSpeed             float32
	auraSpeedBonus            float32
	FollowDistance            float32
	FollowRevision            uint64
	IsFollowing               bool
	followPlan                Follow
	followStartedAt           time.Time
	followDeadline            time.Time
	followHoldUntil           time.Time
	forcedJumpUntil           time.Time
	forcedTravel              *game.ForcedTravel
	forcedJumpRevision        uint64
	cinematicUntil            time.Time
	cinematicRevision         uint64
	cinematicHolds            map[uint64]time.Time
}

func (e Actor) AcquisitionRange() float32 {
	if e.AggroRadius > 0 {
		return e.AggroRadius
	}
	return CompatibilityAggroRadius
}

type Buff struct {
	DamageBuff         float32
	DirectAttackDamage float32
	EnergyDamageBuff   float32
	AttackSpeed        float32
	CooldownReduction  float32
	MovementSpeedBuff  float32
}

type Follow struct {
	Waypoint              game.Vec3
	IsWaypointKnown       bool
	IsExact               bool
	ObjectID              uint32
	OwnerObjectID         uint32
	Position              game.Vec3
	Goal                  game.Vec3
	DesiredStopDistance   float32
	AttackTargetObjectID  uint32
	PursuitTargetObjectID uint32
	Destination           game.Vec3
	TravelDuration        time.Duration
	Deadline              time.Time
	Revision              uint64
}

type Attack struct {
	ObjectID           uint32
	TargetObjectID     uint32
	Position           game.Vec3
	TargetPosition     game.Vec3
	TargetHitPoint     float32
	CenterRange        float32
	CooldownEnd        time.Time
	DamageBuff         float32
	DirectAttackDamage float32
	EnergyDamageBuff   float32
	AttackSpeed        float32
	CooldownReduction  float32
}

type Pursuit struct {
	IsCharge            bool
	Waypoint            game.Vec3
	IsWaypointKnown     bool
	ObjectID            uint32
	TargetObjectID      uint32
	Position            game.Vec3
	TargetPosition      game.Vec3
	DesiredStopDistance float32
	TravelDuration      time.Duration
	Revision            uint64
}

type Session struct {
	navigationTeleports    []NavigationTeleport
	navigationMesh         *navigation.Mesh
	aggroRangesByNoun      map[uint32]float32
	movementModifierSource MovementModifierSource
	actorFootprints        map[uint32]game.NavigationFootprint
	mu                     sync.RWMutex
	actors                 map[uint32]Actor
	pursuitRevision        uint64
	followRevision         uint64
	motionRevision         uint64
	cinematicRevision      uint64
	npcTypesByNoun         map[uint32]uint32
	actorRevisions         map[uint32]uint64
	retainedActors         map[uint32]Actor
	lifeRevision           uint64
}

func NewSession() *Session {
	return &Session{actors: make(map[uint32]Actor)}
}

func (e *Session) Put(actor Actor) error {
	err := e.put(actor, false)
	if err != nil {
		return fmt.Errorf("actorPut: %w", err)
	}
	return nil
}

// RestoreRetained restores a server-owned snapshot after transient summon
// teardown. A replacement admitted since capture invalidates its life token.
func (e *Session) RestoreRetained(actor Actor) error {
	err := e.put(actor, true)
	if err != nil {
		e.discardRetained(actor)
		return fmt.Errorf("retainedPut: %w", err)
	}
	return nil
}

func (e *Session) put(actor Actor, isRetained bool) error {
	if e == nil {
		return errors.New("nil companion session")
	}
	if actor.UserID == 0 || actor.PeerGeneration == 0 ||
		actor.ObjectID == 0 || actor.OwnerObjectID == 0 || actor.Noun == 0 ||
		!isFinitePosition(actor.Position) ||
		!isFinitePositive(actor.FootprintRadius) ||
		!isFiniteNonNegative(actor.AggroRadius) ||
		!isFinitePositive(actor.MaximumHitPoint) ||
		!isFiniteNonNegative(actor.BodyScale) ||
		math.IsNaN(float64(actor.HitPoint)) ||
		math.IsInf(float64(actor.HitPoint), 0) ||
		actor.HitPoint < 0 || actor.HitPoint > actor.MaximumHitPoint {
		return errors.New("companion actor invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	footprint, isFootprintFound := e.actorFootprints[actor.Noun]
	if isFootprintFound {
		actor.ActorFootprint = &footprint
	}
	aggroRadius, isAggroFound := e.aggroRangesByNoun[actor.Noun]
	if isAggroFound && isFiniteNonNegative(aggroRadius) {
		actor.AggroRadius = aggroRadius
	}
	if actor.ActorFootprint != nil {
		radius, radiusErr := actor.ActorFootprint.ActorRadius(1)
		if radiusErr != nil {
			return fmt.Errorf("companionFootprint: %w", radiusErr)
		}
		if radius < 0 {
			return errors.New("negative companion footprint")
		}
	}
	current, isFound := e.actors[actor.ObjectID]
	if isRetained {
		retained, isCaptured := e.retainedActors[actor.ObjectID]
		if !isCaptured || retained.lifeRevision != actor.lifeRevision {
			return errors.New("retained companion capture stale")
		}
		if isFound {
			if current.lifeRevision != actor.lifeRevision {
				return errors.New("retained companion replacement")
			}
			actor = current
		} else {
			actor = retained
		}
	}
	if isRetained && (actor.lifeRevision == 0 ||
		e.actorRevisions[actor.ObjectID] != actor.lifeRevision ||
		(isFound && (!current.sameCinematicActor(actor) ||
			(current.HitPoint <= 0 && actor.HitPoint > 0) ||
			current.lifeRevision != actor.lifeRevision))) {
		return errors.New("retained companion identity stale")
	}
	if isFound && actor.PeerGeneration < current.PeerGeneration {
		return fmt.Errorf(
			"companion generation stale: got %d, want >= %d",
			actor.PeerGeneration, current.PeerGeneration,
		)
	}
	if isFound && actor.UserID == current.UserID &&
		actor.OwnerObjectID == current.OwnerObjectID && actor.Noun == current.Noun {
		actor.DeathRevision = max(actor.DeathRevision, current.DeathRevision)
		if current.HitPoint > 0 && actor.HitPoint == 0 {
			actor.DeathRevision++
		}
	}
	if isFound && actor.UserID == current.UserID && actor.OwnerObjectID == current.OwnerObjectID &&
		actor.Noun == current.Noun && actor.DeathRevision == current.DeathRevision &&
		actor.HitPoint > 0 && current.HitPoint > 0 {
		actor.cinematicUntil = current.cinematicUntil
		actor.cinematicRevision = current.cinematicRevision
		actor.cinematicHolds = current.cinematicHolds
		actor.lifeRevision = current.lifeRevision
		actor.silenceExpiresAt = current.silenceExpiresAt
		actor.silenceModifiers = current.silenceModifiers
		actor.silenceLeases = current.silenceLeases
		if actor.PeerGeneration != current.PeerGeneration {
			actor.lifeRevision = e.nextLifeRevision()
			actor.clearSilence()
		}
		if current.IsCinematicImmobilized(time.Now()) {
			actor.Position = current.Position
		}
	} else if !isRetained {
		actor.clearCinematic()
		actor.clearSilence()
		actor.lifeRevision = e.nextLifeRevision()
	}
	if actor.HitPoint <= 0 {
		actor.clearCinematic()
		actor.clearSilence()
		actor.clearForcedJump()
	}
	if !isRetained && isFound && (actor.UserID != current.UserID ||
		actor.PeerGeneration != current.PeerGeneration || actor.OwnerObjectID != current.OwnerObjectID ||
		actor.Noun != current.Noun || actor.DeathRevision != current.DeathRevision ||
		actor.HitPoint <= 0 || current.HitPoint <= 0) {
		actor = clearActorBuffModifiers(actor)
	}
	if e.actorRevisions == nil {
		e.actorRevisions = make(map[uint32]uint64)
	}
	e.actorRevisions[actor.ObjectID] = actor.lifeRevision
	delete(e.retainedActors, actor.ObjectID)
	// Replacement and ownership resets cannot retain a movement reservation.
	actor.clearFollow()
	actor.FollowRevision = e.nextFollowRevision()
	actor.clearPursuit()
	actor.PursuitRevision = e.nextPursuitRevision()
	actor = e.configureActorNavigation(actor)
	e.actors[actor.ObjectID] = actor
	return nil
}

func (e *Session) Snapshot(objectID uint32) (Actor, bool) {
	if e == nil || objectID == 0 {
		return Actor{}, false
	}
	return e.RefreshMovement(objectID, time.Now())
}

func (e *Session) SetPosition(objectID uint32, position game.Vec3) error {
	err := e.setPosition(objectID, position, time.Time{}, time.Time{})
	if err != nil {
		return fmt.Errorf("companionPosition: %w", err)
	}
	return nil
}

// Reemerge preserves the living pet and its buffs through the spawn animation.
func (e *Session) Reemerge(objectID uint32, position game.Vec3, at, until time.Time) error {
	if at.IsZero() || !until.After(at) {
		return errors.New("invalid emergence duration")
	}
	err := e.setPosition(objectID, position, at, until)
	if err != nil {
		return fmt.Errorf("emergePosition: %w", err)
	}
	return nil
}

func (e *Session) setPosition(objectID uint32, position game.Vec3, at, until time.Time) error {
	if e == nil {
		return errors.New("nil companion session")
	}
	if objectID == 0 || !isFinitePosition(position) {
		return errors.New("companion position invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound || actor.HitPoint <= 0 {
		return errors.New("companion actor unavailable")
	}
	if !until.IsZero() {
		if actor.IsAbilityControlled || actor.TargetObjectID != 0 || actor.isForcedJumpActive(at) ||
			actor.IsCinematicImmobilized(at) || at.Before(actor.SpawnMovementEndsAt) {
			return errors.New("companion busy")
		}
		actor.SpawnMovementEndsAt = until
	}
	actor.Position = position
	actor.hordeGateContactMarkerID = 0
	actor.clearForcedJump()
	actor.clearPursuit()
	actor.clearFollow()
	actor.FollowRevision = e.nextFollowRevision()
	e.actors[objectID] = actor
	return nil
}

func (e *Session) AddBuff(objectID uint32, buff Buff) error {
	if e == nil {
		return errors.New("nil companion session")
	}
	if objectID == 0 || !isFiniteNonNegative(buff.DamageBuff) ||
		!isFiniteNonNegative(buff.DirectAttackDamage) ||
		!isFiniteNonNegative(buff.EnergyDamageBuff) ||
		!isFiniteNonNegative(buff.AttackSpeed) ||
		!isFiniteNonNegative(buff.CooldownReduction) ||
		!isFiniteNonNegative(buff.MovementSpeedBuff) {
		return errors.New("companion buff invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound {
		return errors.New("companion actor unavailable")
	}
	actor.DamageBuff += buff.DamageBuff
	actor.DirectAttackDamage += buff.DirectAttackDamage
	actor.EnergyDamageBuff += buff.EnergyDamageBuff
	actor.AttackSpeed += buff.AttackSpeed
	actor.CooldownReduction += buff.CooldownReduction
	actor.MovementSpeedBuff += buff.MovementSpeedBuff
	e.actors[objectID] = actor
	return nil
}

func (e *Session) RemoveBuff(objectID uint32, buff Buff) {
	if e == nil || objectID == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound {
		return
	}
	actor.DamageBuff = max(float32(0), actor.DamageBuff-buff.DamageBuff)
	actor.DirectAttackDamage = max(float32(0), actor.DirectAttackDamage-buff.DirectAttackDamage)
	actor.EnergyDamageBuff = max(
		float32(0), actor.EnergyDamageBuff-buff.EnergyDamageBuff,
	)
	actor.AttackSpeed = max(float32(0), actor.AttackSpeed-buff.AttackSpeed)
	actor.CooldownReduction = max(
		float32(0), actor.CooldownReduction-buff.CooldownReduction,
	)
	actor.MovementSpeedBuff = max(
		float32(0), actor.MovementSpeedBuff-buff.MovementSpeedBuff,
	)
	e.actors[objectID] = actor
}

func (e *Session) Snapshots() []Actor {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	at := time.Now()
	actor := make([]Actor, 0, len(e.actors))
	for _, current := range e.actors {
		current = e.refreshMovementModifiersLocked(current, at)
		e.actors[current.ObjectID] = current
		current.Position = current.PositionAt(at)
		current = current.projectSpawnProtection(at)
		actor = append(actor, current)
	}
	sort.Slice(actor, func(left int, right int) bool {
		return actor[left].ObjectID < actor[right].ObjectID
	})
	return actor
}

func (e Actor) projectSpawnProtection(at time.Time) Actor {
	if at.Before(e.SpawnMovementEndsAt) {
		e.IsIntangible = true
		e.IsTargetable = false
	}
	return e
}

func (e *Session) SetHitPoint(
	objectID uint32, hitPoint float32,
) (Actor, Actor, error) {
	if e == nil {
		return Actor{}, Actor{}, errors.New("nil companion session")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound {
		return Actor{}, Actor{}, errors.New("companion actor unavailable")
	}
	if math.IsNaN(float64(hitPoint)) || math.IsInf(float64(hitPoint), 0) ||
		hitPoint < 0 || hitPoint > actor.MaximumHitPoint {
		return Actor{}, Actor{}, errors.New("companion hit point invalid")
	}
	previous := actor
	if actor.HitPoint > 0 && hitPoint == 0 {
		actor.DeathRevision++
		actor.lifeRevision = e.nextLifeRevision()
		e.actorRevisions[objectID] = actor.lifeRevision
		delete(e.retainedActors, objectID)
	}
	actor.HitPoint = hitPoint
	if hitPoint == 0 {
		actor.clearCinematic()
		actor.clearSilence()
		actor.clearForcedJump()
		actor.clearFollow()
		actor.FollowRevision = e.nextFollowRevision()
		actor.clearPursuit()
		actor.BodyScale = 0
	}
	e.storeCinematicActor(actor, true)
	return previous, actor, nil
}

func (e *Session) SetMaximumHitPoint(
	objectID uint32, maximumHitPoint float32,
) (Actor, Actor, error) {
	if e == nil {
		return Actor{}, Actor{}, errors.New("nil companion session")
	}
	if !isFinitePositive(maximumHitPoint) {
		return Actor{}, Actor{}, errors.New("companion maximum hit point invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound {
		return Actor{}, Actor{}, errors.New("companion actor unavailable")
	}
	previous := actor
	actor.MaximumHitPoint = maximumHitPoint
	actor.HitPoint = min(actor.HitPoint, maximumHitPoint)
	e.storeCinematicActor(actor, true)
	return previous, actor, nil
}

// HasOwnerFollower avoids collecting enemy targets for heroes without a follower.
func (e *Session) HasOwnerFollower(userID, peerGeneration uint64, ownerObjectID uint32) bool {
	if e == nil {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, actor := range e.actors {
		if !actor.IsFollowManaged && actor.canFollow(userID, peerGeneration, ownerObjectID) {
			return true
		}
	}
	return false
}

func (e *Actor) canFollow(userID, peerGeneration uint64, ownerObjectID uint32) bool {
	return e.UserID == userID && e.PeerGeneration == peerGeneration && e.OwnerObjectID == ownerObjectID &&
		e.HitPoint > 0 && !e.IsAbilityControlled && !e.IsStationary
}

func (e *Session) FollowOwner(
	userID uint64, peerGeneration uint64, ownerObjectID uint32,
	ownerPosition game.Vec3, targets []zonenpc.Snapshot,
	desiredStopDistance float32, movementSpeed float32, capturedTimes ...time.Time,
) ([]Follow, error) {
	plans, err := e.followActors(userID, peerGeneration, ownerObjectID, 0, ownerPosition,
		targets, desiredStopDistance, movementSpeed, capturedTimes...)
	if err != nil {
		return nil, fmt.Errorf("followOwner: %w", err)
	}
	return plans, nil
}

func (e *Session) FollowActor(
	userID uint64, peerGeneration uint64, ownerObjectID uint32, objectID uint32,
	ownerPosition game.Vec3, desiredStopDistance float32, movementSpeed float32, at time.Time,
) ([]Follow, error) {
	if objectID == 0 {
		return nil, errors.New("companion follow actor invalid")
	}
	plans, err := e.followActors(userID, peerGeneration, ownerObjectID, objectID,
		ownerPosition, nil, desiredStopDistance, movementSpeed, at)
	if err != nil {
		return nil, fmt.Errorf("followActor: %w", err)
	}
	return plans, nil
}

func (e *Session) followActors(
	userID uint64, peerGeneration uint64, ownerObjectID uint32, selectedObjectID uint32,
	ownerPosition game.Vec3, targets []zonenpc.Snapshot,
	desiredStopDistance float32, movementSpeed float32, capturedTimes ...time.Time,
) ([]Follow, error) {
	if e == nil {
		return nil, errors.New("nil companion session")
	}
	if userID == 0 || peerGeneration == 0 || ownerObjectID == 0 ||
		!isFinitePosition(ownerPosition) ||
		!isFinitePositive(desiredStopDistance) ||
		!isFinitePositive(movementSpeed) {
		return nil, errors.New("companion follow invalid")
	}
	at := time.Now()
	if len(capturedTimes) > 0 {
		at = capturedTimes[0]
	}
	if len(capturedTimes) > 1 || at.IsZero() {
		return nil, errors.New("companion follow time invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	follows := make([]Follow, 0)
	for objectID, actor := range e.actors {
		if selectedObjectID != 0 && objectID != selectedObjectID {
			continue
		}
		if selectedObjectID == 0 && actor.IsFollowManaged {
			continue
		}
		if !actor.canFollow(userID, peerGeneration, ownerObjectID) {
			continue
		}
		if at.Before(actor.SpawnMovementEndsAt) || at.Before(actor.followHoldUntil) ||
			actor.IsCinematicImmobilized(at) || actor.isForcedJumpActive(at) {
			continue
		}
		actor = e.refreshMovementModifiersLocked(actor, at)
		e.actors[objectID] = actor
		actor.Position = actor.followPosition(at)
		actorStopDistance := desiredStopDistance
		if actor.FollowDistance > 0 {
			actorStopDistance = actor.FollowDistance
		}
		delta := actor.Position.Sub(ownerPosition)
		distance := delta.Length()
		if distance <= actorStopDistance {
			continue
		}
		isCombatReserved := actor.TargetObjectID != 0 || actor.PursuitObjectID != 0
		if isCombatReserved && (distance <= desiredStopDistance*2 ||
			hasNearbyCombatTarget(actor, targets, actor.AcquisitionRange())) {
			continue
		}
		goal := ownerPosition.Add(delta.Scale(actorStopDistance / distance))
		actorMovementSpeed := actor.NonCombatSpeed(movementSpeed) * movementScale(actor)
		points, destination, pathErr := e.walkingPaths(actor, goal)
		if pathErr != nil {
			continue
		}
		travelDistance := distance - actorStopDistance
		if len(points) != 0 {
			travelDistance = walkingDistance(points, e.navigationMesh)
		}
		travelDuration := time.Duration(
			float64(travelDistance/actorMovementSpeed) *
				float64(time.Second),
		)
		travelDuration = max(travelDuration, minimumPursuitDuration)
		actor.FollowRevision = e.nextFollowRevision()
		plan := Follow{
			ObjectID: objectID, OwnerObjectID: ownerObjectID,
			Position: actor.Position, Goal: ownerPosition,
			DesiredStopDistance:   actorStopDistance,
			AttackTargetObjectID:  actor.TargetObjectID,
			PursuitTargetObjectID: actor.PursuitObjectID,
			Destination:           destination,
			TravelDuration:        travelDuration,
			Deadline:              at.Add(travelDuration),
			Revision:              actor.FollowRevision,
		}
		plan.Waypoint, plan.IsWaypointKnown = gateWaypointForPaths(points, e.navigationMesh)
		follows = append(follows, plan)
		actor.followPlan = plan
		actor.followPaths = points
		actor.followStartedAt = at
		actor.followDeadline = at.Add(travelDuration)
		actor.TargetObjectID = 0
		actor.clearPursuit()
		actor.IsFollowing = true
		e.actors[objectID] = actor
	}
	sort.Slice(follows, func(left int, right int) bool {
		return follows[left].ObjectID < follows[right].ObjectID
	})
	return follows, nil
}

func hasNearbyCombatTarget(
	actor Actor, targets []zonenpc.Snapshot, maximumRange float32,
) bool {
	targetObjectID := actor.TargetObjectID
	if targetObjectID == 0 {
		targetObjectID = actor.PursuitObjectID
	}
	if targetObjectID == 0 || maximumRange <= 0 {
		return false
	}
	for _, target := range targets {
		if target.Plan.ObjectID != targetObjectID || !target.IsPublished ||
			target.IsDefeated ||
			target.HitPoint <= 0 || target.Plan.IsFixture ||
			target.Faction == zonenpc.FactionPlayerAligned {
			continue
		}
		retentionRange := maximumRange + actor.ActorFootprintRadius() +
			max(float32(0), target.Plan.ActorFootprintRadius())
		return actor.Position.Sub(target.Plan.Position).Length() <= retentionRange
	}
	return false
}

func (e *Session) ReleaseFollow(
	objectID uint32, revision uint64, destination game.Vec3,
) bool {
	if e == nil || objectID == 0 || revision == 0 ||
		!isFinitePosition(destination) {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound || actor.HitPoint <= 0 || !actor.IsFollowing || actor.FollowRevision != revision {
		return false
	}
	actor.Position = actor.followPlan.Destination
	actor.clearFollow()
	e.motionRevision++
	e.actors[objectID] = actor
	return true
}

func (e *Session) CancelFollow(objectID uint32, revision uint64, capturedTimes ...time.Time) bool {
	if e == nil || objectID == 0 || revision == 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound || !actor.IsFollowing || actor.FollowRevision != revision {
		return false
	}
	at := time.Now()
	if len(capturedTimes) > 0 {
		at = capturedTimes[0]
	}
	if len(capturedTimes) > 1 || at.IsZero() {
		return false
	}
	actor = e.refreshMovementModifiersLocked(actor, at)
	actor.Position = actor.followPosition(at)
	actor.clearFollow()
	e.motionRevision++
	e.actors[objectID] = actor
	return true
}

func (e *Session) ReserveAttacks(
	targets []zonenpc.Snapshot, attackRange float32,
	at time.Time, cooldown time.Duration,
) ([]Attack, error) {
	if e == nil {
		return nil, errors.New("nil companion session")
	}
	if !isFinitePositive(attackRange) || at.IsZero() || cooldown <= 0 {
		return nil, errors.New("companion attack policy invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	attack := make([]Attack, 0)
	for objectID, actor := range e.actors {
		actor = e.refreshMovementModifiersLocked(actor, at)
		e.actors[objectID] = actor
		actor.Position = actor.followPosition(at)
		if !actor.IsCombatant || actor.IsAttackDisabled || actor.HitPoint <= 0 || actor.IsAbilityControlled ||
			actor.isSilenced(at) || actor.isForcedJumpActive(at) || at.Before(actor.SpawnMovementEndsAt) ||
			actor.TargetObjectID != 0 || actor.PursuitObjectID != 0 ||
			at.Before(actor.CooldownEnd) {
			continue
		}
		var selected zonenpc.Snapshot
		selectedDistance := float32(math.MaxFloat32)
		selectedRange := float32(0)
		for _, target := range targets {
			if !zoneability.IsHostileTarget(target) || target.Plan.IsFixture {
				continue
			}
			centerRange := attackRange + actor.ActorFootprintRadius() +
				max(float32(0), target.Plan.ActorFootprintRadius()) +
				attackRangeTolerance
			distance := actor.Position.Sub(target.Plan.Position).Length()
			if distance > centerRange || distance > selectedDistance ||
				!actor.IsInAcquisitionRange(target.Plan.Position, target.Plan.ActorFootprintRadius()) {
				continue
			}
			if distance == selectedDistance && selected.Plan.ObjectID != 0 &&
				target.Plan.ObjectID > selected.Plan.ObjectID {
				continue
			}
			selected = target
			selectedDistance = distance
			selectedRange = centerRange
		}
		if selected.Plan.ObjectID == 0 {
			continue
		}
		// Nearby combat takes precedence over an owner-follow segment. Bump the
		// revision so its scheduled arrival cannot later pull the companion away
		// from the target it just acquired.
		if actor.IsFollowing {
			actor.clearFollow()
			actor.FollowRevision = e.nextFollowRevision()
		}
		actor.TargetObjectID = selected.Plan.ObjectID
		attackSpeed := e.effectiveAttackSpeedLocked(actor, at)
		actorCooldown := actor.attackCooldown(cooldown, attackSpeed)
		actor.CooldownEnd = at.Add(actorCooldown)
		e.actors[objectID] = actor
		attack = append(attack, Attack{
			ObjectID: objectID, TargetObjectID: selected.Plan.ObjectID,
			Position: actor.Position, TargetPosition: selected.Plan.Position,
			TargetHitPoint: selected.HitPoint, CenterRange: selectedRange,
			CooldownEnd:        actor.CooldownEnd,
			DamageBuff:         actor.DamageBuff,
			DirectAttackDamage: actor.DirectAttackDamage,
			EnergyDamageBuff:   actor.EnergyDamageBuff,
			AttackSpeed:        attackSpeed,
			CooldownReduction:  actor.CooldownReduction,
		})
	}
	sort.Slice(attack, func(left int, right int) bool {
		return attack[left].ObjectID < attack[right].ObjectID
	})
	return attack, nil
}

// ReserveActorAttack reserves one attack for a specific companion. Specialized
// pets use this boundary so they cannot accidentally consume another pet's
// target or cooldown while sharing the same zone companion session.
func (e *Session) ReserveActorAttack(
	objectID uint32, targets []zonenpc.Snapshot, attackRange float32,
	at time.Time, cooldown time.Duration,
) (Attack, bool, error) {
	attack, isReserved, err := e.ReserveActorAttackWithHaste(objectID, targets, attackRange, at, cooldown, 0)
	if err != nil {
		return Attack{}, false, fmt.Errorf("actorAttack: %w", err)
	}
	return attack, isReserved, nil
}

func (e *Session) ReserveActorAttackWithHaste(
	objectID uint32, targets []zonenpc.Snapshot, attackRange float32,
	at time.Time, cooldown time.Duration, attackSpeedBonus float32,
) (Attack, bool, error) {
	if e == nil {
		return Attack{}, false, errors.New("nil companion session")
	}
	if objectID == 0 || !isFinitePositive(attackRange) ||
		at.IsZero() || cooldown <= 0 || !isFiniteNonNegative(attackSpeedBonus) {
		return Attack{}, false, errors.New("companion actor attack policy invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound || !actor.IsCombatant || actor.IsAttackDisabled || actor.HitPoint <= 0 || actor.IsAbilityControlled ||
		actor.isSilenced(at) || actor.isForcedJumpActive(at) || at.Before(actor.SpawnMovementEndsAt) ||
		actor.TargetObjectID != 0 || actor.PursuitObjectID != 0 ||
		at.Before(actor.CooldownEnd) {
		return Attack{}, false, nil
	}
	actor = e.refreshMovementModifiersLocked(actor, at)
	e.actors[objectID] = actor
	actor.Position = actor.followPosition(at)
	var selected zonenpc.Snapshot
	selectedDistance := float32(math.MaxFloat32)
	selectedRange := float32(0)
	for _, target := range targets {
		if !zoneability.IsHostileTarget(target) || target.Plan.IsFixture {
			continue
		}
		centerRange := attackRange + actor.ActorFootprintRadius() +
			max(float32(0), target.Plan.ActorFootprintRadius()) +
			attackRangeTolerance
		distance := actor.Position.Sub(target.Plan.Position).Length()
		if distance > centerRange || distance > selectedDistance ||
			!actor.IsInAcquisitionRange(target.Plan.Position, target.Plan.ActorFootprintRadius()) {
			continue
		}
		if distance == selectedDistance && selected.Plan.ObjectID != 0 &&
			target.Plan.ObjectID > selected.Plan.ObjectID {
			continue
		}
		selected = target
		selectedDistance = distance
		selectedRange = centerRange
	}
	if selected.Plan.ObjectID == 0 {
		return Attack{}, false, nil
	}
	if actor.IsFollowing {
		actor.clearFollow()
		actor.FollowRevision = e.nextFollowRevision()
	}
	actor.TargetObjectID = selected.Plan.ObjectID
	attackSpeed := e.effectiveAttackSpeedLocked(actor, at) + attackSpeedBonus
	actorCooldown := actor.attackCooldown(cooldown, attackSpeed)
	actor.CooldownEnd = at.Add(actorCooldown)
	e.actors[objectID] = actor
	return Attack{
		ObjectID: objectID, TargetObjectID: selected.Plan.ObjectID,
		Position: actor.Position, TargetPosition: selected.Plan.Position,
		TargetHitPoint: selected.HitPoint, CenterRange: selectedRange,
		CooldownEnd:        actor.CooldownEnd,
		DamageBuff:         actor.DamageBuff,
		DirectAttackDamage: actor.DirectAttackDamage,
		EnergyDamageBuff:   actor.EnergyDamageBuff,
		AttackSpeed:        attackSpeed,
		CooldownReduction:  actor.CooldownReduction,
	}, true, nil
}

func (e *Session) ReservePursuits(
	targets []zonenpc.Snapshot, attackRange float32,
	aggroRadius float32, movementSpeed float32, capturedTimes ...time.Time,
) ([]Pursuit, error) {
	if e == nil {
		return nil, errors.New("nil companion session")
	}
	if !isFinitePositive(attackRange) ||
		!isFinitePositive(aggroRadius) ||
		!isFinitePositive(movementSpeed) {
		return nil, errors.New("companion pursuit policy invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	pursuit := make([]Pursuit, 0)
	at := time.Now()
	if len(capturedTimes) > 0 {
		at = capturedTimes[0]
	}
	for objectID, actor := range e.actors {
		actor = e.refreshMovementModifiersLocked(actor, at)
		e.actors[objectID] = actor
		actor.Position = actor.followPosition(at)
		if !actor.IsCombatant || actor.IsAttackDisabled || actor.HitPoint <= 0 || actor.IsAbilityControlled ||
			actor.TargetObjectID != 0 || actor.PursuitObjectID != 0 || actor.IsCinematicImmobilized(at) || actor.isForcedJumpActive(at) {
			continue
		}
		selection := e.selectPursuit(actor, targets, attackRange, aggroRadius, false)
		if selection.target.Plan.ObjectID == 0 {
			continue
		}
		selected := selection.target
		selectedStopDistance := selection.stopDistance
		source := actor.Position
		points, destination := selection.paths, selection.destination
		actorMovementSpeed := actor.CombatSpeed(movementSpeed) * movementScale(actor)
		travelDistance := selection.distance - selection.stopDistance
		if len(points) != 0 {
			travelDistance = walkingDistance(points, e.navigationMesh)
		}
		travelDuration := time.Duration(
			float64(travelDistance/actorMovementSpeed) *
				float64(time.Second),
		)
		if travelDuration <= 0 && len(points) == 0 {
			continue
		}
		travelDuration = max(travelDuration, minimumPursuitDuration)
		if actor.IsFollowing {
			actor.clearFollow()
			actor.FollowRevision = e.nextFollowRevision()
		}
		actor.PursuitObjectID = selected.Plan.ObjectID
		actor.PursuitPosition = destination
		actor.PursuitRevision = e.nextPursuitRevision()
		actor.pursuitSource = source
		actor.pursuitPaths = points
		actor.pursuitStartedAt = at
		actor.pursuitDeadline = at.Add(travelDuration)
		e.actors[objectID] = actor
		pursuit = append(pursuit, Pursuit{
			ObjectID: objectID, TargetObjectID: selected.Plan.ObjectID,
			Position: source, TargetPosition: selected.Plan.Position,
			DesiredStopDistance: selectedStopDistance,
			TravelDuration:      travelDuration,
			Revision:            actor.PursuitRevision,
		})
		lastIndex := len(pursuit) - 1
		pursuit[lastIndex].Waypoint, pursuit[lastIndex].IsWaypointKnown = gateWaypointForPaths(points, e.navigationMesh)
	}
	sort.Slice(pursuit, func(left int, right int) bool {
		return pursuit[left].ObjectID < pursuit[right].ObjectID
	})
	return pursuit, nil
}

// ReserveActorPursuit reserves movement for one specialized companion without
// changing the state of other pets owned by the same player.
func (e *Session) ReserveActorPursuit(
	objectID uint32, targets []zonenpc.Snapshot, attackRange float32,
	aggroRadius float32, movementSpeed float32, capturedTimes ...time.Time,
) (Pursuit, bool, error) {
	plan, isFound, err := e.reserveActorPursuit(objectID, targets, attackRange, aggroRadius, movementSpeed, false, nil, capturedTimes...)
	if err != nil {
		return Pursuit{}, false, fmt.Errorf("actorPursuit: %w", err)
	}
	return plan, isFound, nil
}

func (e *Session) ReserveActorForcedPursuit(
	objectID uint32, targets []zonenpc.Snapshot, attackRange float32,
	aggroRadius float32, movementSpeed float32, capturedTimes ...time.Time,
) (Pursuit, bool, error) {
	plan, isFound, err := e.reserveActorPursuit(objectID, targets, attackRange, aggroRadius, movementSpeed, true, nil, capturedTimes...)
	if err != nil {
		return Pursuit{}, false, fmt.Errorf("forcedPursuit: %w", err)
	}
	return plan, isFound, nil
}

// ReserveChargeTo moves an ally to a fixed flank even when the cast has no enemy target.
func (e *Session) ReserveChargeTo(objectID uint32, destination game.Vec3, speed float32, at time.Time) (Pursuit, bool, error) {
	plan, isFound, err := e.reserveActorPursuit(objectID, nil, 0, 125, speed, true, &destination, at)
	if err != nil {
		return Pursuit{}, false, fmt.Errorf("chargeTo: %w", err)
	}
	return plan, isFound, nil
}

func (e *Session) reserveActorPursuit(
	objectID uint32, targets []zonenpc.Snapshot, attackRange float32,
	aggroRadius float32, movementSpeed float32, isForced bool, chargePoint *game.Vec3, capturedTimes ...time.Time,
) (Pursuit, bool, error) {
	if e == nil {
		return Pursuit{}, false, errors.New("nil companion session")
	}
	if objectID == 0 || (chargePoint == nil && !isFinitePositive(attackRange)) ||
		!isFinitePositive(aggroRadius) || !isFinitePositive(movementSpeed) {
		return Pursuit{}, false, errors.New("companion actor pursuit policy invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound || !actor.IsCombatant || actor.IsAttackDisabled || actor.HitPoint <= 0 || actor.IsAbilityControlled ||
		actor.TargetObjectID != 0 || actor.PursuitObjectID != 0 {
		return Pursuit{}, false, nil
	}
	at := time.Now()
	if len(capturedTimes) > 0 {
		at = capturedTimes[0]
	}
	if at.Before(actor.SpawnMovementEndsAt) || actor.IsCinematicImmobilized(at) || actor.isForcedJumpActive(at) {
		return Pursuit{}, false, nil
	}
	actor = e.refreshMovementModifiersLocked(actor, at)
	actor.Position = actor.followPosition(at)
	var selection pursuitSelection
	var targetID uint32
	var targetPosition game.Vec3
	if chargePoint != nil {
		// The owner anchors the reservation. Only the waypoint goes on the wire.
		targetID, targetPosition = actor.OwnerObjectID, *chargePoint
		selection.destination = targetPosition
		selection.distance = targetPosition.Sub(actor.Position).Length()
		if !isFinitePositive(selection.distance) || selection.distance > aggroRadius {
			return Pursuit{}, false, nil
		}
	} else {
		selection = e.selectPursuit(actor, targets, attackRange, aggroRadius, isForced)
		targetID, targetPosition = selection.target.Plan.ObjectID, selection.target.Plan.Position
	}
	if targetID == 0 {
		return Pursuit{}, false, nil
	}
	selectedStopDistance := selection.stopDistance
	source := actor.Position
	points, destination := selection.paths, selection.destination
	actorMovementSpeed := actor.CombatSpeed(movementSpeed) * movementScale(actor)
	if isForced {
		actorMovementSpeed = movementSpeed
	}
	travelDistance := selection.distance - selection.stopDistance
	if len(points) != 0 {
		travelDistance = walkingDistance(points, e.navigationMesh)
	}
	travelDuration := time.Duration(
		float64(travelDistance/actorMovementSpeed) *
			float64(time.Second),
	)
	if travelDuration <= 0 && len(points) == 0 {
		return Pursuit{}, false, nil
	}
	travelDuration = max(travelDuration, minimumPursuitDuration)
	if actor.IsFollowing {
		actor.clearFollow()
		actor.FollowRevision = e.nextFollowRevision()
	}
	actor.PursuitObjectID = targetID
	actor.isForcedPursuit = isForced
	actor.PursuitPosition = destination
	actor.PursuitRevision = e.nextPursuitRevision()
	actor.pursuitSource = source
	actor.pursuitPaths = points
	actor.pursuitStartedAt = at
	actor.pursuitDeadline = at.Add(travelDuration)
	e.actors[objectID] = actor
	plan := Pursuit{
		IsCharge: isForced,
		ObjectID: objectID, TargetObjectID: targetID,
		Position: source, TargetPosition: targetPosition,
		DesiredStopDistance: selectedStopDistance,
		TravelDuration:      travelDuration,
		Revision:            actor.PursuitRevision,
	}
	plan.Waypoint, plan.IsWaypointKnown = gateWaypointForPaths(points, e.navigationMesh)
	if chargePoint != nil {
		plan.Waypoint, plan.IsWaypointKnown = destination, true
	}
	return plan, true, nil
}

func (e Actor) attackCooldown(cooldown time.Duration, attackSpeed float32) time.Duration {
	// Build 103 0x9dfd34 scales only IsBasic attacks with attack speed.
	if e.IsAbilityCooldown {
		return time.Duration(float64(cooldown) * float64(max(float32(0), 1-e.CooldownReduction)))
	}
	return resolveCooldown(cooldown, attackSpeed)
}

func resolveCooldown(cooldown time.Duration, attackSpeed float32) time.Duration {
	attackScale := max(float32(0.05), 1+attackSpeed)
	return time.Duration(float64(cooldown) / float64(attackScale))
}

func isFiniteNonNegative(number float32) bool {
	return !math.IsNaN(float64(number)) && !math.IsInf(float64(number), 0) &&
		number >= 0
}

func (e *Session) ReleasePursuit(
	objectID uint32, targetObjectID uint32, revisions ...uint64,
) bool {
	if e == nil || objectID == 0 || targetObjectID == 0 ||
		len(revisions) != 1 || revisions[0] == 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound || actor.HitPoint <= 0 ||
		actor.PursuitObjectID != targetObjectID || actor.PursuitRevision != revisions[0] {
		return false
	}
	actor.Position = actor.PursuitPosition
	actor.clearPursuit()
	e.actors[objectID] = actor
	return true
}

func (e *Session) CancelPursuit(
	objectID uint32, targetObjectID uint32, position game.Vec3, revisions ...uint64,
) bool {
	if e == nil || objectID == 0 || targetObjectID == 0 ||
		!isFinitePosition(position) || len(revisions) != 1 || revisions[0] == 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound || actor.HitPoint <= 0 ||
		actor.PursuitObjectID != targetObjectID || actor.PursuitRevision != revisions[0] {
		return false
	}
	actor.clearPursuit()
	actor.Position = position
	e.actors[objectID] = actor
	return true
}

func (e *Session) ReleaseAttack(objectID uint32, targetObjectID uint32) bool {
	if e == nil || objectID == 0 || targetObjectID == 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound || actor.TargetObjectID != targetObjectID {
		return false
	}
	actor.TargetObjectID = 0
	actor.AttackReleaseEnd = time.Time{}
	e.actors[objectID] = actor
	return true
}

func (e *Session) Remove(objectID uint32) bool {
	if e == nil || objectID == 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, isFound := e.actors[objectID]; !isFound {
		return false
	}
	delete(e.actors, objectID)
	e.motionRevision++
	return true
}

func (e *Session) RemoveOwner(userID uint64, peerGeneration uint64) []Actor {
	if e == nil || userID == 0 || peerGeneration == 0 {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for objectID, retained := range e.retainedActors {
		if retained.UserID == userID && retained.PeerGeneration == peerGeneration {
			delete(e.retainedActors, objectID)
		}
	}
	removed := make([]Actor, 0)
	for objectID, actor := range e.actors {
		if actor.UserID != userID || actor.PeerGeneration != peerGeneration {
			continue
		}
		removed = append(removed, actor)
		delete(e.actors, objectID)
		e.motionRevision++
	}
	sort.Slice(removed, func(left int, right int) bool {
		return removed[left].ObjectID < removed[right].ObjectID
	})
	return removed
}

func isFinitePosition(position game.Vec3) bool {
	return isFinite(position.X) && isFinite(position.Y) && isFinite(position.Z)
}

func isFinitePositive(scalar float32) bool {
	return isFinite(scalar) && scalar > 0
}

func isFinite(scalar float32) bool {
	return !math.IsNaN(float64(scalar)) && !math.IsInf(float64(scalar), 0)
}
