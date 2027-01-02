package ability

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type AreaPlan struct {
	SourceObjectID                  uint32
	AbilityID                       uint32
	Definition                      sim.AbilityDefinition
	Damage                          game.DamageRange
	Center                          game.Vec3
	Facing                          game.Vec3
	Target                          []zonenpc.Snapshot
	DamageScale                     map[uint32]float32
	TargetDamage                    map[uint32]game.DamageRange
	TargetEffects                   map[uint32]string
	StatusRank                      uint32
	InitiatorDebuffDurationIncrease *float32
	// Single-target secondary hits can share damage selection and publication
	// without inheriting area mitigation from this executor.
	IsSingleTarget bool
}

type AreaResult struct {
	// ActivationID follows the initiator attribute snapshot, independently of
	// the definition executing this particular damage callback.
	ActivationID           uint64
	ActivationDefinitionID uint32
	SourceRank             uint32
	SourceCreature         game.GameplayCreature
	Snapshot               zonenpc.Snapshot
	Damage                 zonenpc.DamageResult
	IsCritical             bool
	Definition             sim.AbilityDefinition
}

func projectAreaRadius(
	creature game.GameplayCreature, definition sim.AbilityDefinition,
) (sim.AbilityDefinition, error) {
	if !definition.IsAreaRadiusScaled {
		return definition, nil
	}
	radius, err := ProjectAreaRadius(creature, definition.Radius)
	if err != nil {
		return sim.AbilityDefinition{}, fmt.Errorf("areaRadius: %w", err)
	}
	definition.Radius = radius
	// Impact may re-query the admitted plan with the same caster snapshot.
	definition.IsAreaRadiusScaled = false
	return definition, nil
}

func PlanShockwave(
	enemies TargetReader, sourceObjectID uint32, targetObjectID uint32,
	sourcePosition game.Vec3, targetPosition game.Vec3, sourceFootprint float32, creature game.GameplayCreature,
	definition sim.AbilityDefinition,
) (AreaPlan, error) {
	if enemies == nil || sourceObjectID == 0 || creature.Noun == 0 ||
		definition.Name == "" || definition.Kind != sim.AbilityKindMelee ||
		definition.Radius <= 0 || definition.AnimationName == "" ||
		definition.HitDelay < 0 || definition.ReleaseDelay < definition.HitDelay ||
		!isFinitePosition(sourcePosition) ||
		!isFinitePosition(targetPosition) {
		return AreaPlan{}, errors.New("invalid Shockwave ability")
	}
	primaryArc, err := NewMeleeArc(sourcePosition, targetPosition.Sub(sourcePosition), definition.Radius+sourceFootprint, 180)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("shockwavePrimaryArc: %w", err)
	}
	// Build 103's primary arc adds the caster footprint to its length.
	// The additional area keeps its own length and advances its origin instead.
	secondaryOrigin := sourcePosition.Add(primaryArc.Facing.Scale(sourceFootprint))
	secondaryArc, err := NewMeleeArc(secondaryOrigin, primaryArc.Facing, 4.5, 180)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("shockwaveSecondaryArc: %w", err)
	}
	projected, err := ProjectTiming(creature, definition)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("shockwaveTiming: %w", err)
	}
	damage, err := ProjectDamage(
		creature, projected, projected.MinimumDamage, projected.MaximumDamage,
	)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("shockwaveDamage: %w", err)
	}
	primary, isPrimaryFound := enemies.NPC(targetObjectID)
	if !isPrimaryFound || !IsHostileMeleeTarget(primary) ||
		!primaryArc.Contains(primary.Plan.Position, primary.Plan.ActorFootprintRadius()) {
		primary, isPrimaryFound = primaryArc.BestTarget(enemies, sourcePosition, primaryArc.Facing)
	}
	var targets []zonenpc.Snapshot
	if isPrimaryFound {
		targets = append(targets, primary)
	}
	additionalCount := 0
	for _, enemy := range enemies.LiveSnapshots() {
		if enemy.Plan.ObjectID == primary.Plan.ObjectID || !IsHostileMeleeTarget(enemy) {
			continue
		}
		footprint := enemy.Plan.ActorFootprintRadius()
		if positionDistance(secondaryOrigin, enemy.Plan.Position) >= secondaryArc.Length+footprint ||
			!secondaryArc.Contains(enemy.Plan.Position, footprint) {
			continue
		}
		targets = append(targets, enemy)
		additionalCount++
		if additionalCount == 999 {
			break
		}
	}
	return AreaPlan{
		SourceObjectID: sourceObjectID, AbilityID: util.HashID(projected.Name),
		Definition: projected, Damage: damage, Center: sourcePosition, Target: targets,
	}, nil
}

func PlanZetawattBeam(
	enemies TargetReader, sourceObjectID uint32, targetObjectID uint32, sourcePosition game.Vec3,
	targetPosition game.Vec3, creature game.GameplayCreature, definition sim.AbilityDefinition,
) (AreaPlan, error) {
	if enemies == nil || sourceObjectID == 0 || creature.Noun == 0 ||
		definition.Name == "" || definition.Range <= 0 || definition.AnimationName == "" ||
		definition.HitDelay < 0 || definition.ReleaseDelay < definition.HitDelay ||
		!isFinitePosition(sourcePosition) ||
		!isFinitePosition(targetPosition) {
		return AreaPlan{}, errors.New("invalid Zetawatt Beam ability")
	}
	// Build 103 resolves a still-hostile selected object at hit time before
	// falling back to the submitted ground position.
	if targetObjectID != 0 {
		target, isFound := enemies.NPC(targetObjectID)
		if isFound && !target.IsDefeated && target.HitPoint > 0 && target.Faction == zonenpc.FactionNonPlayerAligned {
			targetPosition = target.Plan.Position
		}
	}
	directionX := targetPosition.X - sourcePosition.X
	directionY := targetPosition.Y - sourcePosition.Y
	directionZ := targetPosition.Z - sourcePosition.Z
	directionLength := float32(math.Sqrt(float64(
		directionX*directionX + directionY*directionY + directionZ*directionZ,
	)))
	admissionRange := creature.AbilityAdmissionRange(
		definition.Range, definition.DescriptorMask,
		definition.IsDescriptorFound,
	)
	if directionLength <= 0 || directionLength > admissionRange {
		return AreaPlan{}, errors.New("Zetawatt Beam direction unavailable or out of range")
	}
	directionX /= directionLength
	directionY /= directionLength
	directionZ /= directionLength
	projected, err := ProjectTiming(creature, definition)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("zetawattTiming: %w", err)
	}
	damage, err := ProjectDamage(
		creature, projected, projected.MinimumDamage, projected.MaximumDamage,
	)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("zetawattDamage: %w", err)
	}
	endpoint := game.Vec3{
		X: sourcePosition.X + directionX*projected.Range,
		Y: sourcePosition.Y + directionY*projected.Range,
		Z: sourcePosition.Z + directionZ*projected.Range,
	}
	target := make([]zonenpc.Snapshot, 0)
	for _, enemy := range enemies.LiveSnapshots() {
		if enemy.Faction != zonenpc.FactionNonPlayerAligned {
			continue
		}
		if !zonegeometry.SegmentIntersectsSphere(sourcePosition, endpoint, enemy.Plan.Position, enemy.Plan.SpatialRadius()) {
			continue
		}
		target = append(target, enemy)
	}
	return AreaPlan{
		SourceObjectID: sourceObjectID, AbilityID: util.HashID(projected.Name),
		Definition: projected, Damage: damage, Center: endpoint,
		Facing: game.Vec3{X: directionX, Y: directionY, Z: directionZ}, Target: target,
	}, nil
}

func PlanArea(
	enemies TargetReader, sourceObjectID uint32, sourcePosition game.Vec3,
	creature game.GameplayCreature, definition sim.AbilityDefinition,
) (AreaPlan, error) {
	if enemies == nil || sourceObjectID == 0 || creature.Noun == 0 {
		return AreaPlan{}, errors.New("invalid area ability identity")
	}
	if definition.Name == "" ||
		definition.Kind != sim.AbilityKindPointBlank &&
			definition.Kind != sim.AbilityKindTimedArea ||
		definition.Radius <= 0 || definition.AnimationName == "" || definition.HitDelay < 0 ||
		definition.ReleaseDelay < definition.HitDelay {
		return AreaPlan{}, errors.New("invalid area ability definition")
	}
	projected, err := ProjectTiming(creature, definition)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("areaTiming: %w", err)
	}
	projected, err = projectAreaRadius(creature, projected)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("areaProjection: %w", err)
	}
	damage, err := ProjectDamage(
		creature, projected, projected.MinimumDamage, projected.MaximumDamage,
	)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("areaDamage: %w", err)
	}
	target := make([]zonenpc.Snapshot, 0)
	for _, enemy := range enemies.LiveSnapshots() {
		if enemy.Faction != zonenpc.FactionNonPlayerAligned ||
			positionDistance(sourcePosition, enemy.Plan.Position) >= projected.Radius+enemy.Plan.SpatialRadius() {
			continue
		}
		target = append(target, enemy)
	}
	return AreaPlan{
		SourceObjectID: sourceObjectID, AbilityID: util.HashID(projected.Name),
		Definition: projected, Damage: damage, Center: sourcePosition, Target: target,
	}, nil
}

func PlanCursorArea(
	enemies TargetReader, sourceObjectID uint32, targetObjectID uint32,
	sourcePosition game.Vec3, center game.Vec3, creature game.GameplayCreature,
	definition sim.AbilityDefinition,
) (AreaPlan, error) {
	admissionRange := creature.AbilityAdmissionRange(
		definition.Range, definition.DescriptorMask,
		definition.IsDescriptorFound,
	)
	plan, err := PlanCursorAreaWithAdmission(
		enemies, sourceObjectID, targetObjectID, sourcePosition, center,
		creature, definition, admissionRange,
	)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("cursorAdmission: %w", err)
	}
	return plan, nil
}

func PlanCursorAreaWithAdmission(
	enemies TargetReader, sourceObjectID uint32, targetObjectID uint32,
	sourcePosition game.Vec3, center game.Vec3, creature game.GameplayCreature,
	definition sim.AbilityDefinition, admissionRange float32,
) (AreaPlan, error) {
	if enemies == nil || sourceObjectID == 0 || creature.Noun == 0 {
		return AreaPlan{}, errors.New("invalid cursor area identity")
	}
	isCursorKind := definition.Kind == sim.AbilityKindCursorArea ||
		definition.Kind == sim.AbilityKindTeleportArea
	if definition.Name == "" || !isCursorKind ||
		!definition.IsAlwaysUseCursorPosition || definition.Range <= 0 || definition.Radius <= 0 ||
		definition.AnimationName == "" || definition.HitEffectName == "" ||
		definition.HitDelay < 0 || definition.ReleaseDelay < definition.HitDelay {
		return AreaPlan{}, errors.New("invalid cursor area definition")
	}
	if !isFinitePosition(sourcePosition) || !isFinitePosition(center) {
		return AreaPlan{}, errors.New("invalid cursor area position")
	}
	if invalidNumber(admissionRange) || admissionRange <= 0 {
		return AreaPlan{}, errors.New("invalid cursor area admission range")
	}
	admissionDistance := positionDistance(sourcePosition, center)
	if admissionDistance > admissionRange {
		return AreaPlan{}, TargetRangeError{Distance: admissionDistance, Maximum: admissionRange}
	}
	projected, err := ProjectTiming(creature, definition)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("cursorAreaTiming: %w", err)
	}
	projected, err = projectAreaRadius(creature, projected)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("cursorAreaProjection: %w", err)
	}
	damage, err := ProjectDamage(
		creature, projected, projected.MinimumDamage, projected.MaximumDamage,
	)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("cursorAreaDamage: %w", err)
	}
	isSingleTarget := projected.Name == "FireTempestBasic"
	var target []zonenpc.Snapshot
	if isSingleTarget {
		// Build 103 Fire Tempest Basic checks the selected hostile first. Its
		// cursor radius is only used to find a fallback when that target
		// is gone, and that fallback takes at most one hit.
		selected, isFound := enemies.NPC(targetObjectID)
		if isFound && IsHostileTarget(selected) {
			target = []zonenpc.Snapshot{selected}
		} else {
			for _, candidate := range enemies.LiveSnapshots() {
				if candidate.Plan.ObjectID != sourceObjectID && IsHostileTarget(candidate) &&
					positionDistance(center, candidate.Plan.Position) < projected.Radius+candidate.Plan.SpatialRadius() {
					target = append(target, candidate)
					break
				}
			}
		}
	} else {
		target = cursorAreaTargets(enemies, sourceObjectID, targetObjectID, center, projected.Radius)
	}
	targetDamage := make(map[uint32]game.DamageRange)
	if projected.SecondaryMinimumDamage > 0 && projected.SecondaryMaximumDamage > 0 {
		secondaryDefinition := projected
		secondaryDefinition.DamageCoefficient = projected.SecondaryDamageCoefficient
		secondaryDamage, secondaryErr := ProjectDamage(
			creature, secondaryDefinition, projected.SecondaryMinimumDamage,
			projected.SecondaryMaximumDamage,
		)
		if secondaryErr != nil {
			return AreaPlan{}, fmt.Errorf("cursorSecondaryDamage: %w", secondaryErr)
		}
		for _, npc := range target {
			if npc.Plan.ObjectID != targetObjectID {
				targetDamage[npc.Plan.ObjectID] = secondaryDamage
			}
		}
	}
	return AreaPlan{
		SourceObjectID: sourceObjectID, AbilityID: util.HashID(projected.Name),
		Definition: projected, Damage: damage, Center: center, Target: target,
		TargetDamage: targetDamage, IsSingleTarget: isSingleTarget,
	}, nil
}

func PlanCone(
	enemies TargetReader, sourceObjectID uint32, sourcePosition game.Vec3,
	targetPosition game.Vec3, creature game.GameplayCreature,
	definition sim.AbilityDefinition,
) (AreaPlan, error) {
	if enemies == nil || sourceObjectID == 0 || creature.Noun == 0 {
		return AreaPlan{}, errors.New("invalid cone ability identity")
	}
	if definition.Name == "" || definition.Kind != sim.AbilityKindCone ||
		definition.Radius <= 0 || definition.Angle <= 0 || definition.Angle > 360 ||
		definition.AnimationName == "" || definition.HitDelay < 0 ||
		definition.ReleaseDelay < definition.HitDelay {
		return AreaPlan{}, errors.New("invalid cone ability definition")
	}
	if !isFinitePosition(sourcePosition) || !isFinitePosition(targetPosition) {
		return AreaPlan{}, errors.New("invalid cone ability position")
	}
	directionX := targetPosition.X - sourcePosition.X
	directionY := targetPosition.Y - sourcePosition.Y
	directionZ := targetPosition.Z - sourcePosition.Z
	directionLength := float32(math.Sqrt(float64(
		directionX*directionX + directionY*directionY + directionZ*directionZ,
	)))
	if directionLength <= 0 {
		return AreaPlan{}, errors.New("cone direction unavailable")
	}
	directionX /= directionLength
	directionY /= directionLength
	directionZ /= directionLength
	projected, err := ProjectTiming(creature, definition)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("coneTiming: %w", err)
	}
	projected, err = projectAreaRadius(creature, projected)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("coneProjection: %w", err)
	}
	damage, err := ProjectDamage(
		creature, projected, projected.MinimumDamage, projected.MaximumDamage,
	)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("coneDamage: %w", err)
	}
	minimumScale := projected.MinimumDamagePercent
	if minimumScale <= 0 || minimumScale > 1 {
		minimumScale = 1
	}
	minimumDot := float32(math.Cos(float64(projected.Angle) * math.Pi / 360))
	target := make([]zonenpc.Snapshot, 0)
	damageScale := make(map[uint32]float32)
	for _, enemy := range enemies.LiveSnapshots() {
		if enemy.Faction != zonenpc.FactionNonPlayerAligned {
			continue
		}
		deltaX := enemy.Plan.Position.X - sourcePosition.X
		deltaY := enemy.Plan.Position.Y - sourcePosition.Y
		deltaZ := enemy.Plan.Position.Z - sourcePosition.Z
		distance := float32(math.Sqrt(float64(
			deltaX*deltaX + deltaY*deltaY + deltaZ*deltaZ,
		)))
		if distance <= 0 || distance >= projected.Radius+enemy.Plan.SpatialRadius() {
			continue
		}
		dot := (deltaX*directionX + deltaY*directionY + deltaZ*directionZ) / distance
		if dot < minimumDot {
			continue
		}
		target = append(target, enemy)
		distanceRatio := min(distance/projected.Radius, 1)
		targetScale := 1 - (1-minimumScale)*distanceRatio
		switch definition.Name {
		case "BinarySentinelActive":
			targetScale = minimumScale + (1-minimumScale)*min(distance/definition.Radius, 1)
		case "BinarySentinelSupport":
			targetScale = 1 - (1-minimumScale)*min(distance/definition.Radius, 1)
		}
		if projected.IsFixedDamageScale {
			targetScale = minimumScale
		}
		if projected.LargeTargetDamageMultiplier > 0 &&
			(enemy.Plan.IsEliteModifierApplied() ||
				(enemy.Plan.NPCProfile.IsClassKnown && enemy.Plan.NPCProfile.NPCType != 0)) {
			targetScale *= projected.LargeTargetDamageMultiplier
		}
		damageScale[enemy.Plan.ObjectID] = targetScale
	}
	return AreaPlan{
		SourceObjectID: sourceObjectID, AbilityID: util.HashID(projected.Name),
		Definition: projected, Damage: damage, Center: sourcePosition,
		Facing: game.Vec3{X: directionX, Y: directionY, Z: directionZ},
		Target: target, DamageScale: damageScale,
	}, nil
}

func cursorAreaTargets(
	enemies TargetReader, sourceObjectID uint32, targetObjectID uint32,
	center game.Vec3, radius float32,
) []zonenpc.Snapshot {
	target := make([]zonenpc.Snapshot, 0)
	if targetObjectID != 0 {
		enemy, isFound := enemies.NPC(targetObjectID)
		if isFound && !enemy.IsDefeated && enemy.HitPoint > 0 &&
			enemy.Faction == zonenpc.FactionNonPlayerAligned &&
			positionDistance(center, enemy.Plan.Position) < radius+enemy.Plan.SpatialRadius() {
			target = append(target, enemy)
		}
	}
	for _, enemy := range enemies.LiveSnapshots() {
		if enemy.Plan.ObjectID == targetObjectID ||
			enemy.Faction != zonenpc.FactionNonPlayerAligned ||
			positionDistance(center, enemy.Plan.Position) >= radius+enemy.Plan.SpatialRadius() {
			continue
		}
		target = append(target, enemy)
	}
	return target
}

func PlanTargetedAOEPulse(
	enemies TargetReader, sourceObjectID uint32, center game.Vec3,
	creature game.GameplayCreature, definition sim.AbilityDefinition,
	minimum float32, maximum float32, coefficient float32,
) (AreaPlan, error) {
	if enemies == nil || sourceObjectID == 0 || creature.Noun == 0 ||
		definition.Name == "" || definition.Kind != sim.AbilityKindTargetedAOE ||
		definition.Radius <= 0 || !isFinitePosition(center) {
		return AreaPlan{}, errors.New("invalid targeted AOE pulse")
	}
	projected := definition
	projected.DamageCoefficient = coefficient
	damage, err := ProjectDamage(
		creature, projected, minimum, maximum,
	)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("targetedAOEDamage: %w", err)
	}
	return AreaPlan{
		SourceObjectID: sourceObjectID, AbilityID: util.HashID(projected.Name),
		Definition: projected, Damage: damage, Center: center,
		Target: cursorAreaTargets(enemies, sourceObjectID, 0, center, projected.Radius),
	}, nil
}

func PlanPointBlankBasic(
	enemies TargetReader, sourceObjectID uint32,
	sourcePosition game.Vec3, creature game.GameplayCreature, definition sim.AbilityDefinition,
) (AreaPlan, error) {
	if enemies == nil || sourceObjectID == 0 || creature.Noun == 0 {
		return AreaPlan{}, errors.New("invalid point blank identity")
	}
	if definition.Name == "" || definition.Kind != sim.AbilityKindPointBlank ||
		definition.IsTargeted || definition.Range <= 0 || definition.Radius <= 0 ||
		definition.BonusDamageMultiplier <= 0 || definition.AnimationName == "" ||
		definition.ImpactEffectName == "" || definition.HitDelay < 0 ||
		definition.ReleaseDelay < definition.HitDelay {
		return AreaPlan{}, errors.New("invalid point blank definition")
	}
	if !isFinitePosition(sourcePosition) {
		return AreaPlan{}, errors.New("invalid point blank position")
	}
	return ResolvePointBlankBasicHit(
		enemies, sourceObjectID, sourcePosition, creature, definition,
	)
}

func ResolvePointBlankBasicHit(
	enemies TargetReader, sourceObjectID uint32, sourcePosition game.Vec3,
	creature game.GameplayCreature, definition sim.AbilityDefinition,
) (AreaPlan, error) {
	if enemies == nil || sourceObjectID == 0 || creature.Noun == 0 ||
		definition.Kind != sim.AbilityKindPointBlank || definition.Radius <= 0 ||
		definition.BonusDamageMultiplier <= 0 {
		return AreaPlan{}, errors.New("invalid point blank hit")
	}
	projected, err := ProjectTiming(creature, definition)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("pointBlankTiming: %w", err)
	}
	projected, err = projectAreaRadius(creature, projected)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("pointBlankProjection: %w", err)
	}
	target := make([]zonenpc.Snapshot, 0)
	for _, enemy := range enemies.LiveSnapshots() {
		if enemy.Faction != zonenpc.FactionNonPlayerAligned {
			continue
		}
		radius := projected.Radius
		if projected.Name == "TCShieldedSentinelBasic" {
			// Build 103 queries for overlapping object spheres.
			radius += enemy.Plan.SpatialRadius()
		}
		if positionDistance(sourcePosition, enemy.Plan.Position) > radius {
			continue
		}
		target = append(target, enemy)
	}
	if len(target) == 0 {
		return AreaPlan{
			SourceObjectID: sourceObjectID, AbilityID: util.HashID(projected.Name),
			Definition: projected, Center: sourcePosition,
		}, nil
	}
	targetDivisor := float32(len(target))
	minimum, maximum := projected.MinimumDamage, projected.MaximumDamage
	if projected.Name == "TCShieldedSentinelBasic" {
		// Build-103 chunk 660 reads GetWeaponDamage at impact, then splits
		// that range between targets and adds the per-target weapon bonus.
		minimum, maximum = creature.MinimumWeaponDamage, creature.MaximumWeaponDamage
		// ProjectDamage must not replace the transformed range with the
		// unsplit weapon bounds a second time.
		projected.IsWeaponDamageRange = false
	}
	minimum = minimum*projected.BonusDamageMultiplier + minimum/targetDivisor
	maximum = maximum*projected.BonusDamageMultiplier + maximum/targetDivisor
	projected.DamageCoefficient /= targetDivisor
	damage, err := ProjectDamage(
		creature, projected, minimum, maximum,
	)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("pointBlankDamage: %w", err)
	}
	return AreaPlan{
		SourceObjectID: sourceObjectID, AbilityID: util.HashID(projected.Name),
		Definition: projected, Damage: damage, Center: sourcePosition, Target: target,
	}, nil
}

func CommitArea(
	random *sim.SimulatorRandom, enemies DamageTargets, plan AreaPlan,
	creature game.GameplayCreature, difficulty uint32, tuning sim.CriticalTuning,
) ([]AreaResult, error) {
	if random == nil || enemies == nil || plan.SourceObjectID == 0 || plan.AbilityID == 0 {
		return nil, errors.New("invalid area ability commit")
	}
	if plan.IsSingleTarget && len(plan.Target) > 1 {
		return nil, errors.New("single target hit has multiple targets")
	}
	metadata := NPCDamageMetadata(plan.Definition)
	// Build 103 gives both Magnos cones mask 0x88 despite neither firing a projectile.
	switch plan.Definition.Kind {
	case sim.AbilityKindCone, sim.AbilityKindCursorArea, sim.AbilityKindPointBlank,
		sim.AbilityKindTimedArea, sim.AbilityKindChannelArea, sim.AbilityKindAuraArea,
		sim.AbilityKindStatusArea, sim.AbilityKindTargetedAOE, sim.AbilityKindTeleportArea:
		metadata.IsFieldDamage = !plan.IsSingleTarget
	}
	results := make([]AreaResult, 0, len(plan.Target))
	for _, target := range plan.Target {
		live, isFound := enemies.NPC(target.Plan.ObjectID)
		if !isFound || live.IsDefeated || !live.IsPublished ||
			live.Faction != zonenpc.FactionNonPlayerAligned {
			continue
		}
		damageScale := float32(1)
		targetDamage := plan.Damage
		if projectedDamage, isProjected := plan.TargetDamage[target.Plan.ObjectID]; isProjected {
			targetDamage = projectedDamage
		}
		if scaledDamage, isScaled := plan.DamageScale[target.Plan.ObjectID]; isScaled {
			damageScale = scaledDamage
		}
		selectedDamage, err := targetDamage.Select(random, damageScale)
		if err != nil {
			return nil, fmt.Errorf("areaSelect[%d]: %w", target.Plan.ObjectID, err)
		}
		critical, err := sim.ResolveCriticalDamage(
			random, selectedDamage, difficulty,
			sim.CriticalProfile{
				Rating: creature.CriticalRating, AutoCrit: creature.AutoCrit,
				DamageIncrease: creature.CriticalDamageIncrease,
			},
			tuning,
		)
		if err != nil {
			return nil, fmt.Errorf("areaCritical[%d]: %w", target.Plan.ObjectID, err)
		}
		damage, err := enemies.Hit(zonenpc.HitRequest{
			SourceObjectID: plan.SourceObjectID, TargetObjectID: target.Plan.ObjectID, Damage: critical.Damage,
			IsCritical: critical.IsCritical,
			IsArea:     !plan.IsSingleTarget, SourcePosition: &plan.Center, Metadata: metadata,
		})
		if err != nil {
			return nil, fmt.Errorf("areaApply[%d]: %w", target.Plan.ObjectID, err)
		}
		definition := plan.Definition
		if effect, isFound := plan.TargetEffects[target.Plan.ObjectID]; isFound {
			definition.HitEffectName = effect
		}
		results = append(results, AreaResult{
			Snapshot: live, Damage: damage, IsCritical: critical.IsCritical,
			Definition: definition,
		})
	}
	return results, nil
}

func PlanTrapArea(
	enemies TargetReader, sourceObjectID uint32, center game.Vec3,
	creature game.GameplayCreature, definition sim.AbilityDefinition,
) (AreaPlan, error) {
	if enemies == nil || sourceObjectID == 0 || creature.Noun == 0 ||
		definition.Name == "" || definition.Kind != sim.AbilityKindTrap ||
		definition.Radius <= 0 || !isFinitePosition(center) {
		return AreaPlan{}, errors.New("invalid trap area")
	}
	damage, err := ProjectDamage(
		creature, definition, definition.MinimumDamage, definition.MaximumDamage,
	)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("trapDamage: %w", err)
	}
	isCreatureOnly := definition.Name == "ClaymoreTrap" || definition.Name == "PipeBomb"
	target := make([]zonenpc.Snapshot, 0)
	for _, npc := range enemies.LiveSnapshots() {
		if npc.Faction != zonenpc.FactionNonPlayerAligned || isCreatureOnly && npc.Plan.IsFixture ||
			positionDistance(center, npc.Plan.Position) >= definition.Radius+npc.Plan.SpatialRadius() {
			continue
		}
		target = append(target, npc)
	}
	return AreaPlan{
		SourceObjectID: sourceObjectID, AbilityID: util.HashID(definition.Name),
		Definition: definition, Damage: damage, Center: center, Target: target,
	}, nil
}

func PlanFixedArea(
	enemies TargetReader, sourceObjectID uint32, center game.Vec3,
	creature game.GameplayCreature, definition sim.AbilityDefinition,
) (AreaPlan, error) {
	if enemies == nil || sourceObjectID == 0 || creature.Noun == 0 ||
		definition.Name == "" || definition.Kind != sim.AbilityKindAuraArea ||
		definition.Radius <= 0 || !isFinitePosition(center) {
		return AreaPlan{}, errors.New("invalid fixed area")
	}
	damage, err := ProjectDamage(
		creature, definition, definition.MinimumDamage, definition.MaximumDamage,
	)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("fixedAreaDamage: %w", err)
	}
	target := make([]zonenpc.Snapshot, 0)
	for _, npc := range enemies.LiveSnapshots() {
		if npc.Faction != zonenpc.FactionNonPlayerAligned {
			continue
		}
		if definition.Name == "Psistorm" {
			if npc.Plan.AuraDistance(center) > definition.Radius {
				continue
			}
		} else if positionDistance(center, npc.Plan.Position) >= definition.Radius+npc.Plan.SpatialRadius() {
			continue
		}
		target = append(target, npc)
	}
	return AreaPlan{
		SourceObjectID: sourceObjectID, AbilityID: util.HashID(definition.Name),
		Definition: definition, Damage: damage, Center: center, Target: target,
	}, nil
}
