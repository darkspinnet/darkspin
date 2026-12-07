package gameplay

import (
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

// Build 103 FieldMedicSupport searches ten units around the target position.
const fieldMedicSearchRadius = 10

type fieldMedicHealingTarget struct {
	sessionKey    string
	generation    uint64
	userID        uint64
	objectID      uint32
	creatureIndex uint32
	binding       game.GameplayBinding
	position      game.Vec3
	isCompanion   bool
}

func fieldMedicSupportTargetLocked(
	registry *gameplaySessionRegistry, sourceSessionKey string,
	sourceSession gameplayPeerSession,
	requestedObjectID uint32, targetPosition game.Vec3, at time.Time,
) fieldMedicHealingTarget {
	fallback := fieldMedicHealingTarget{
		sessionKey: sourceSessionKey,
		generation: sourceSession.generation, userID: sourceSession.binding.UserID,
		objectID:      sourceSession.deployedObjectID,
		creatureIndex: sourceSession.deployedCreatureIndex,
		binding:       sourceSession.binding, position: game.Vec3(sourceSession.playerPosition),
	}
	if registry == nil || (sourceSession.zone == nil && sourceSession.binding.Mode != game.ModeArena) {
		return fallback
	}
	nearestDistance := float32(fieldMedicSearchRadius * fieldMedicSearchRadius)
	selected := fieldMedicHealingTarget{}
	for sessionKey, candidate := range registry.sessions {
		if !isActivePartyRecipient(candidate, sourceSession) ||
			candidate.deployedObjectID == 0 ||
			candidate.deployedHitPoint() <= 0 ||
			candidate.isHeroIntangible(at) ||
			candidate.deployedCreatureIndex >= uint32(len(candidate.binding.Creatures)) {
			continue
		}
		current := fieldMedicHealingTarget{
			sessionKey: sessionKey, generation: candidate.generation,
			userID: candidate.binding.UserID, objectID: candidate.deployedObjectID,
			creatureIndex: candidate.deployedCreatureIndex, binding: candidate.binding,
			position: game.Vec3(candidate.playerPosition),
		}
		if requestedObjectID != 0 && candidate.deployedObjectID == requestedObjectID {
			return current
		}
		distance := zonegeometry.DistanceSquared(targetPosition, current.position)
		if !zonegeometry.IsFiniteScalar(distance) || distance > nearestDistance ||
			(distance == nearestDistance && selected.objectID != 0 && current.objectID >= selected.objectID) {
			continue
		}
		nearestDistance = distance
		selected = current
	}
	if sourceSession.zone == nil {
		if selected.objectID != 0 {
			return selected
		}
		return fallback
	}
	for _, companion := range sourceSession.zone.Companion().Snapshots() {
		if !companion.IsTargetable || companion.HitPoint <= 0 || companion.IsIntangible {
			continue
		}
		ownerSessionKey := ""
		ownerSession := gameplayPeerSession{}
		for sessionKey, candidate := range registry.sessions {
			if isPartyCompanionOwner(companion, candidate) &&
				isActivePartyRecipient(candidate, sourceSession) {
				ownerSessionKey = sessionKey
				ownerSession = candidate
				break
			}
		}
		if ownerSessionKey == "" {
			continue
		}
		current := fieldMedicHealingTarget{
			sessionKey: ownerSessionKey, generation: companion.PeerGeneration,
			userID: companion.UserID, objectID: companion.ObjectID,
			binding: ownerSession.binding, position: companion.Position,
			isCompanion: true,
		}
		if requestedObjectID != 0 && companion.ObjectID == requestedObjectID {
			return current
		}
		distance := zonegeometry.DistanceSquared(targetPosition, current.position)
		if !zonegeometry.IsFiniteScalar(distance) || distance > nearestDistance ||
			(distance == nearestDistance && selected.objectID != 0 && current.objectID >= selected.objectID) {
			continue
		}
		nearestDistance = distance
		selected = current
	}
	if selected.objectID != 0 {
		return selected
	}
	return fallback
}
