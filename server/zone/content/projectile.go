package content

import (
	"strings"

	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
)

type ProjectileTargetType uint32

const (
	ProjectileTargetsEnemies ProjectileTargetType = iota
	ProjectileTargetsAllies
	ProjectileTargetsAny
	ProjectileTargetsNone
)

type ProjectileDefinition struct {
	CreatureVolume sim.ProjectileVolume
	OtherVolume    sim.ProjectileVolume
	TargetType     ProjectileTargetType
}

func (e ProjectileDefinition) CanContactCreature(isAlly bool) bool {
	if e.CreatureVolume.Kind == sim.ProjectileVolumeNone {
		return false
	}
	switch e.TargetType {
	case ProjectileTargetsEnemies:
		return !isAlly
	case ProjectileTargetsAllies:
		return isAlly
	case ProjectileTargetsNone:
		return false
	default:
		return true
	}
}

func (e ProjectileDefinition) CreatureVolumeFor(isAlly bool) sim.ProjectileVolume {
	if !e.CanContactCreature(isAlly) {
		return sim.ProjectileVolume{Kind: sim.ProjectileVolumeNone}
	}
	return e.CreatureVolume
}

func (e *Programs) ProjectileDefinition(noun string, heightOverride float32) ProjectileDefinition {
	instanceID := util.HashID(strings.TrimSuffix(strings.ToLower(noun), ".noun"))
	definition, isFound := e.ProjectileDefinitions[instanceID]
	if !isFound {
		definition = ProjectileDefinition{CreatureVolume: sim.ProjectileVolume{HalfExtent: e.ProjectileHalfExtent}}
		physics, isPhysicsFound := e.NounPhysics[noun]
		if isPhysicsFound && physics.ProjectileQueryHalfExtent.X > 0 && physics.ProjectileQueryHalfExtent.Y > 0 && physics.ProjectileQueryHalfExtent.Z > 0 {
			definition.CreatureVolume.HalfExtent = physics.ProjectileQueryHalfExtent
		}
	}
	if heightOverride > 0 && (definition.CreatureVolume.Kind == sim.ProjectileVolumeBox || definition.CreatureVolume.Kind == sim.ProjectileVolumeLegacyBox) {
		definition.CreatureVolume.HalfExtent.Z = heightOverride
	}
	return definition
}
