package sim

import (
	"errors"
	"fmt"
	"time"
)

// ProjectileBurstInput is one authored activation with independently owned
// projectile launches. ShotDelays are cumulative activation-time deadlines.
type ProjectileBurstInput struct {
	ActorRole             Role
	TargetRole            Role
	ProjectileRoles       []Role
	AscentRoles           []Role
	AscentOrigins         []Position
	AscentDelay           time.Duration
	AscentDistance        float32
	AbilityName           string
	AnimationName         string
	ProjectileNoun        string
	MuzzleEffectName      string
	TrailEffectName       string
	ImpactEffectName      string
	MissEffectName        string
	ActorPosition         Position
	ActorFacing           Position
	TargetPosition        Position
	FootprintRadius       float32
	ShotDelays            []time.Duration
	ReleaseDelay          time.Duration
	Cooldown              time.Duration
	ProjectileSpeed       float32
	ProjectileDistance    float32
	IsHoming              bool
	IsSwept               bool
	HomingDelay           time.Duration
	Damage                float32
	TargetHitPoint        float32
	IsTargetValid         bool
	IsImpactFacingOmitted bool
	IsCooldownSuppressed  bool
	Provenance            Provenance
}

type projectileBurstShot struct {
	role               Role
	actorPosition      Position
	targetPosition     Position
	actorFacing        Position
	isTargetValid      bool
	isAscending        bool
	isLaunched         bool
	isResolved         bool
	motionElapsed      time.Duration
	motionUpdated      time.Duration
	speedScale         float32
	motionSpeed        float32
	isGravityDeflected bool
	motionPosition     Position
	motionDirection    Position
	motionDistance     float32
	motionSegments     []ProjectileMotionSegment
}

type ProjectileBurstBehavior struct {
	simulator          *Simulator
	scope              CancelScope
	input              ProjectileBurstInput
	shots              []projectileBurstShot
	tasks              []TaskID
	isReleased         bool
	isCanceled         bool
	areLaunchesStopped bool
}

// ProjectileBurstShotSnapshot is one active burst projectile projected at a
// wall-clock offset from the activation boundary.
type ProjectileBurstShotSnapshot struct {
	SpeedScale         float32
	Index              int
	Position           Position
	Direction          Position
	TargetPosition     Position
	RemainingDistance  float32
	IsTargetValid      bool
	IsActive           bool
	IsGravityDeflected bool
}

// Snapshots projects every launched, unresolved shot without advancing or
// mutating the retained simulator.
func (b *ProjectileBurstBehavior) Snapshots(
	elapsed time.Duration,
) []ProjectileBurstShotSnapshot {
	if b == nil || elapsed < 0 || b.isCanceled {
		return nil
	}
	snapshots := make([]ProjectileBurstShotSnapshot, 0, len(b.shots))
	for index, shot := range b.shots {
		if !shot.isLaunched || shot.isResolved {
			continue
		}
		if b.IsSwept() {
			snapshots = append(snapshots, b.sweptShotSnapshot(index, elapsed))
			continue
		}
		launchPosition := addPosition(
			shot.actorPosition,
			scalePosition(shot.actorFacing, b.input.FootprintRadius),
		)
		direction, err := normalizePosition(
			subtractPosition(shot.targetPosition, launchPosition),
		)
		if err != nil {
			continue
		}
		flightDuration := b.shotFlightDuration(index, elapsed)
		if flightDuration < 0 {
			flightDuration = 0
		}
		travelDistance := b.input.ProjectileSpeed * float32(flightDuration.Seconds())
		travelDistance = min(b.input.ProjectileDistance, max(float32(0), travelDistance))
		position := addPosition(
			launchPosition, scalePosition(direction, travelDistance),
		)
		snapshots = append(snapshots, ProjectileBurstShotSnapshot{
			SpeedScale: shot.speedScale,
			Index:      index, Position: position, Direction: direction,
			TargetPosition:    shot.targetPosition,
			RemainingDistance: b.input.ProjectileDistance - travelDistance,
			IsTargetValid:     shot.isTargetValid, IsActive: true,
		})
	}
	return snapshots
}

func StartProjectileBurst(
	simulator *Simulator, scope CancelScope, input ProjectileBurstInput,
) (*ProjectileBurstBehavior, error) {
	if simulator == nil {
		return nil, errors.New("nil simulator")
	}
	if input.ActorRole == "" || input.TargetRole == "" || input.AbilityName == "" ||
		input.AnimationName == "" || input.ProjectileNoun == "" ||
		len(input.ShotDelays) == 0 ||
		len(input.ProjectileRoles) != len(input.ShotDelays) || input.FootprintRadius < 0 ||
		input.ReleaseDelay < 0 || input.Cooldown < 0 || input.ProjectileSpeed <= 0 ||
		input.ProjectileDistance <= 0 || input.Damage <= 0 || input.TargetHitPoint < 0 || input.HomingDelay < 0 {
		return nil, fmt.Errorf("burst input: %#v", input)
	}
	if !isFinitePosition(input.ActorPosition) || !isFinitePosition(input.ActorFacing) ||
		!isFinitePosition(input.TargetPosition) {
		return nil, errors.New("non-finite burst input")
	}
	if !simulator.isScopeActive(scope) {
		return nil, errors.New("inactive scope")
	}
	if input.AscentDelay != 0 && (input.AscentDelay < 0 || input.AscentDistance <= 0 ||
		len(input.AscentRoles) != len(input.ShotDelays) || len(input.AscentOrigins) != len(input.ShotDelays)) {
		return nil, errors.New("invalid burst ascent")
	}
	previousDelay := time.Duration(-1)
	for index, delay := range input.ShotDelays {
		if input.ProjectileRoles[index] == "" || delay < previousDelay || delay > input.ReleaseDelay {
			return nil, fmt.Errorf("shot[%d]: role=%q delay=%s", index, input.ProjectileRoles[index], delay)
		}
		previousDelay = delay
	}
	facing, err := normalizePosition(input.ActorFacing)
	if err != nil {
		return nil, fmt.Errorf("facingNormalize: %w", err)
	}
	input.ActorFacing = facing
	behavior := &ProjectileBurstBehavior{
		simulator: simulator, scope: scope, input: input,
		shots: make([]projectileBurstShot, len(input.ShotDelays)),
	}
	for index, role := range input.ProjectileRoles {
		behavior.shots[index] = projectileBurstShot{
			speedScale: 1, motionUpdated: input.ShotDelays[index] + input.AscentDelay,
			role: role, actorPosition: input.ActorPosition,
			targetPosition: input.TargetPosition, actorFacing: facing,
			isTargetValid: input.IsTargetValid,
		}
	}
	err = behavior.emit(AnimationIntent{Role: input.ActorRole, AnimationName: input.AnimationName})
	if err != nil {
		return nil, fmt.Errorf("animationEmit: %w", err)
	}
	err = behavior.emit(TargetValidationIntent{
		ActorRole: input.ActorRole, TargetRole: input.TargetRole,
		Stage: "activation", IsValid: input.IsTargetValid,
	})
	if err != nil {
		return nil, fmt.Errorf("activationValidate: %w", err)
	}
	for index, delay := range input.ShotDelays {
		shotIndex := index
		err = behavior.schedule(delay, func() error { return behavior.launch(shotIndex) })
		if err != nil {
			return nil, fmt.Errorf("launchSchedule[%d]: %w", index, err)
		}
	}
	if input.AscentDelay > 0 {
		for index, delay := range input.ShotDelays {
			step := burstDescent{burst: behavior, index: index}
			err = behavior.schedule(delay+input.AscentDelay, step.start)
			if err != nil {
				return nil, fmt.Errorf("descentSchedule[%d]: %w", index, err)
			}
		}
	}
	err = behavior.schedule(input.ReleaseDelay, behavior.release)
	if err != nil {
		return nil, fmt.Errorf("releaseSchedule: %w", err)
	}
	return behavior, nil
}

// PrepareLaunch refreshes target position and caster facing before a launch
// continuation. Already launched shots retain their own motion state.
func (b *ProjectileBurstBehavior) PrepareLaunch(
	index int, actorPosition Position, targetPosition Position, actorFacing Position, isTargetValid bool,
) error {
	if b == nil || b.simulator == nil || index < 0 || index >= len(b.shots) {
		return errors.New("invalid burst launch")
	}
	if b.shots[index].isLaunched || b.shots[index].isAscending || b.isCanceled || !isFinitePosition(actorPosition) ||
		!isFinitePosition(targetPosition) ||
		!isFinitePosition(actorFacing) {
		return errors.New("burst launch unavailable")
	}
	facing, err := normalizePosition(actorFacing)
	if err != nil {
		return fmt.Errorf("facingNormalize: %w", err)
	}
	b.shots[index].actorPosition = actorPosition
	b.shots[index].targetPosition = targetPosition
	b.shots[index].actorFacing = facing
	b.shots[index].isTargetValid = isTargetValid
	return nil
}

func (b *ProjectileBurstBehavior) launch(index int) error {
	if b.areLaunchesStopped {
		return nil
	}
	return b.fire(index, b.input.AscentDelay > 0)
}

type burstDescent struct {
	burst *ProjectileBurstBehavior
	index int
}

func (e burstDescent) start() error {
	if !e.burst.shots[e.index].isAscending {
		return nil
	}
	err := e.burst.emit(DespawnIntent{Role: e.burst.input.AscentRoles[e.index]})
	if err != nil {
		return fmt.Errorf("ascentEnd: %w", err)
	}
	return e.burst.fire(e.index, false)
}

func (b *ProjectileBurstBehavior) fire(index int, isAscent bool) error {
	shot := &b.shots[index]
	role := shot.role
	distance := b.input.ProjectileDistance
	launchPosition := addPosition(shot.actorPosition, scalePosition(shot.actorFacing, b.input.FootprintRadius))
	aim := subtractPosition(shot.targetPosition, launchPosition)
	if isAscent {
		role = b.input.AscentRoles[index]
		distance = b.input.AscentDistance
		launchPosition = b.input.AscentOrigins[index]
		ground := Position{X: shot.actorPosition.X, Y: shot.actorPosition.Y, Z: shot.targetPosition.Z}
		toward, err := normalizePosition(subtractPosition(ground, launchPosition))
		if err != nil {
			return fmt.Errorf("ascentAim: %w", err)
		}
		aim = Position{X: toward.X * 0.15, Y: toward.Y * 0.15, Z: 1}
	}
	direction, err := normalizePosition(aim)
	if err != nil {
		return fmt.Errorf("directionNormalize[%d]: %w", index, err)
	}
	err = b.emit(TargetValidationIntent{
		ActorRole: b.input.ActorRole, TargetRole: b.input.TargetRole,
		Stage: fmt.Sprintf("launch[%d]", index), IsValid: shot.isTargetValid,
	})
	if err != nil {
		return fmt.Errorf("launchValidate[%d]: %w", index, err)
	}
	if !shot.isAscending && index == 0 && !b.input.IsCooldownSuppressed {
		err = b.emit(CooldownIntent{
			Role: b.input.ActorRole, AbilityName: b.input.AbilityName, Duration: b.input.Cooldown,
		})
		if err != nil {
			return fmt.Errorf("cooldownEmit: %w", err)
		}
	}
	targetRole := Role("")
	if shot.isTargetValid {
		targetRole = b.input.TargetRole
	}
	intent := make([]Intent, 0, 3)
	if !shot.isAscending && b.input.MuzzleEffectName != "" {
		intent = append(intent, PositionedEffectIntent{
			EffectName: b.input.MuzzleEffectName, Position: launchPosition, Facing: direction,
		})
	}
	intent = append(intent, ProjectileLaunchIntent{
		Role: role, ActorRole: b.input.ActorRole, TargetRole: targetRole,
		NounName: b.input.ProjectileNoun, Position: launchPosition, Direction: direction,
		Speed: b.input.ProjectileSpeed, Distance: distance,
		IsHoming:                b.input.IsHoming && shot.isTargetValid,
		IsOrientationRecomputed: true,
	})
	if b.input.TrailEffectName != "" {
		intent = append(intent, EffectIntent{
			Role: role, EffectName: b.input.TrailEffectName,
		})
	}
	intent = append(intent, ProjectileMotionIntent{
		Role: role, TargetRole: targetRole, Direction: direction, Speed: b.input.ProjectileSpeed,
		Distance: distance,
		IsHoming: b.input.IsHoming && shot.isTargetValid, HomingDelay: b.input.HomingDelay,
	})
	for intentIndex, emitted := range intent {
		err = b.emit(emitted)
		if err != nil {
			return fmt.Errorf("launchEmit[%d/%d]: %w", index, intentIndex, err)
		}
	}
	shot.isAscending = isAscent
	if isAscent {
		return nil
	}
	shot.isLaunched = true
	shot.motionSpeed = b.input.ProjectileSpeed
	shot.motionPosition = launchPosition
	shot.motionDirection = direction
	return nil
}

// ResolveCollision completes one independently owned projectile at the
// simulator's current deadline.
func (b *ProjectileBurstBehavior) ResolveCollision(
	index int, isDirectHit bool, isTargetValid bool, targetHitPoint float32,
	damage float32, isCritical bool, impactPosition Position, facing Position,
) error {
	if b == nil || b.simulator == nil || index < 0 || index >= len(b.shots) {
		return errors.New("invalid burst collision")
	}
	shot := &b.shots[index]
	if !shot.isLaunched || shot.isResolved || targetHitPoint < 0 || damage < 0 ||
		!isFinitePosition(impactPosition) || !isFinitePosition(facing) {
		return errors.New("burst collision unavailable")
	}
	normalizedFacing, err := normalizePosition(facing)
	if err != nil {
		return fmt.Errorf("facingNormalize: %w", err)
	}
	err = b.emit(TargetValidationIntent{
		ActorRole: b.input.ActorRole, TargetRole: b.input.TargetRole,
		Stage: fmt.Sprintf("impact[%d]", index), IsValid: isTargetValid,
	})
	if err != nil {
		return fmt.Errorf("impactValidate[%d]: %w", index, err)
	}
	targetRole := Role("")
	if isDirectHit && isTargetValid {
		targetRole = b.input.TargetRole
	}
	err = b.emit(ProjectileImpactIntent{
		Role: shot.role, TargetRole: targetRole, Position: impactPosition,
		Facing: normalizedFacing, IsDirect: targetRole != "",
	})
	if err != nil {
		return fmt.Errorf("impactEmit[%d]: %w", index, err)
	}
	effectName := b.input.ImpactEffectName
	if !isDirectHit && b.input.MissEffectName != "" {
		effectName = b.input.MissEffectName
	}
	if effectName != "" {
		err = b.emit(PositionedEffectIntent{
			EffectName: effectName, Position: impactPosition, Facing: normalizedFacing,
			IsFacingOmitted: b.input.IsImpactFacingOmitted,
		})
		if err != nil {
			return fmt.Errorf("effectEmit[%d]: %w", index, err)
		}
	}
	// A blocked or fully absorbed collision still impacts and retires the
	// projectile. It must not abort the burst or invent a health change.
	if targetRole != "" && damage > 0 {
		err = b.emit(DamageIntent{
			ActorRole: b.input.ActorRole, TargetRole: targetRole,
			DeltaHealth: damage, IntegerHitPointChange: -int32(damage), IsCritical: isCritical,
		})
		if err != nil {
			return fmt.Errorf("damageEmit[%d]: %w", index, err)
		}
		err = b.emit(HitPointIntent{Role: targetRole, HitPoints: max(0, targetHitPoint-damage)})
		if err != nil {
			return fmt.Errorf("hitPointEmit[%d]: %w", index, err)
		}
	}
	err = b.emit(DespawnIntent{Role: shot.role})
	if err != nil {
		return fmt.Errorf("despawnEmit[%d]: %w", index, err)
	}
	shot.isResolved = true
	return nil
}

func (b *ProjectileBurstBehavior) release() error {
	if b.areLaunchesStopped {
		return nil
	}
	b.isReleased = true
	return b.emit(AbilityReleaseIntent{Role: b.input.ActorRole, AbilityName: b.input.AbilityName})
}

// StopLaunching preserves already launched projectiles and their collisions.
func (e *ProjectileBurstBehavior) StopLaunching() {
	if e != nil {
		e.areLaunchesStopped = true
	}
}

func (e *ProjectileBurstBehavior) IsShotLaunched(index int) bool {
	return e != nil && index >= 0 && index < len(e.shots) && (e.shots[index].isLaunched || e.shots[index].isAscending)
}

// ResetActorAnimation releases presentation without canceling projectiles that
// are still traveling or waiting for their authored launch deadline.
func (b *ProjectileBurstBehavior) ResetActorAnimation() error {
	if b == nil || b.simulator == nil || b.isCanceled {
		return errors.New("burst animation unavailable")
	}
	err := b.emit(AnimationResetIntent{Role: b.input.ActorRole})
	if err != nil {
		return fmt.Errorf("animationReset: %w", err)
	}
	return nil
}

func (b *ProjectileBurstBehavior) Cancel() error {
	if b == nil || b.simulator == nil || b.isCanceled {
		return nil
	}
	for _, taskID := range b.tasks {
		b.simulator.Cancel(taskID)
	}
	b.tasks = nil
	for index := range b.shots {
		if b.shots[index].isAscending {
			err := b.emit(DespawnIntent{Role: b.input.AscentRoles[index]})
			if err != nil {
				return fmt.Errorf("ascentCancel[%d]: %w", index, err)
			}
			b.shots[index].isAscending = false
		}
		if !b.shots[index].isLaunched || b.shots[index].isResolved {
			continue
		}
		err := b.emit(DespawnIntent{Role: b.shots[index].role})
		if err != nil {
			return fmt.Errorf("despawnEmit[%d]: %w", index, err)
		}
		b.shots[index].isResolved = true
	}
	b.isCanceled = true
	return nil
}

func (b *ProjectileBurstBehavior) emit(intent Intent) error {
	err := b.simulator.EmitScoped(intent, b.input.Provenance, b.scope)
	if err != nil {
		return fmt.Errorf("emitScoped: %w", err)
	}
	return nil
}

func (b *ProjectileBurstBehavior) schedule(delay time.Duration, callback func() error) error {
	taskID, err := b.simulator.Schedule(delay, b.scope, func(*Simulator) error {
		err := callback()
		if err != nil {
			return fmt.Errorf("burstContinue: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("simSchedule: %w", err)
	}
	b.tasks = append(b.tasks, taskID)
	return nil
}
