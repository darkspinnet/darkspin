package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/util"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
)

func (e *beastPetResurrectionRun) syncSign(isEligible bool, at time.Time) ([][]byte, error) {
	if !isEligible || e.signInstanceID != 0 {
		if !isEligible {
			packets, err := e.removeSign()
			if err != nil {
				return nil, fmt.Errorf("ineligibleSign: %w", err)
			}
			return packets, nil
		}
		return nil, nil
	}
	packets, err := e.createOwnerMarker(&e.signInstanceID, util.HashID("BeastPetResSign"), at)
	if err != nil {
		return nil, fmt.Errorf("signCreate: %w", err)
	}
	return packets, nil
}

func (e *beastPetResurrectionRun) createOwnerMarker(id *uint32, guid uint32, at time.Time) ([][]byte, error) {
	instanceID, err := e.runtime.modifierPool.Allocate()
	if err != nil {
		return nil, fmt.Errorf("markerAllocate: %w", err)
	}
	packet, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: e.petObjectID, TargetObjectID: e.ownerObjectID,
		ModifierID: guid, InstanceID: instanceID, Timestamp: e.timestamp(at), StackCount: 1, IsIndefinite: true,
	})
	if err != nil {
		releaseErr := e.runtime.modifierPool.Release(instanceID)
		return nil, fmt.Errorf("markerCreate: %w", errors.Join(err, releaseErr))
	}
	*id = instanceID
	if e.arenaWorld != nil {
		return [][]byte{packet}, nil
	}
	err = e.zone.Effect().Put(zoneeffect.Modifier{InstanceID: instanceID, GUID: guid, SourceObjectID: e.petObjectID, TargetObjectID: e.ownerObjectID, Rank: 1, Kind: zoneeffect.ModifierKindBuff, IsIndefinite: true, StackCount: 1})
	if err != nil {
		releaseErr := e.runtime.modifierPool.Release(instanceID)
		*id = 0
		return nil, fmt.Errorf("markerRecord: %w", errors.Join(err, releaseErr))
	}
	return [][]byte{packet}, nil
}

func (e *beastPetResurrectionRun) removeSign() ([][]byte, error) {
	packets, err := e.removeOwnerMarker(&e.signInstanceID, util.HashID("BeastPetResSign"))
	if err != nil {
		return nil, fmt.Errorf("signRemove: %w", err)
	}
	return packets, nil
}

func (e *beastPetResurrectionRun) removeOwnerMarker(id *uint32, guid uint32) ([][]byte, error) {
	if *id == 0 {
		return nil, nil
	}
	if e.arenaWorld == nil {
		for _, modifier := range e.zone.Effect().Snapshot() {
			if modifier.InstanceID == *id &&
				(modifier.TargetObjectID != e.ownerObjectID || modifier.SourceObjectID != e.petObjectID || modifier.GUID != guid) {
				return nil, errors.New("beast marker identity changed")
			}
		}
	}
	packet, err := effectraknet.ModifierDelete(e.ownerObjectID, *id)
	if err != nil {
		return nil, fmt.Errorf("markerDelete: %w", err)
	}
	err = e.runtime.modifierPool.Release(*id)
	if err != nil {
		return nil, fmt.Errorf("markerRelease: %w", err)
	}
	if e.arenaWorld == nil {
		removed, isRemoved := e.zone.Effect().Remove(*id)
		if isRemoved && removed.TargetObjectID != e.ownerObjectID {
			return nil, errors.New("beast marker target changed")
		}
	}
	*id = 0
	return [][]byte{packet}, nil
}

// Replay only markers whose retained pet and owner still match. The sign is
// indefinite and belongs to the owner object even while that owner is dead.
func marshalBeastResurrectionSigns(peerSession gameplayPeerSession, ownerUserID uint64) ([][]byte, error) {
	packets := make([][]byte, 0)
	for _, modifier := range peerSession.zone.Effect().Snapshot() {
		if !modifier.IsIndefinite || (modifier.GUID != util.HashID("BeastPetResSign") && modifier.GUID != util.HashID("BeastPetTracker")) {
			continue
		}
		pet, isPetFound := peerSession.zone.Companion().Snapshot(modifier.SourceObjectID)
		owner, isOwnerFound := peerSession.zone.Hero().SnapshotByObjectID(modifier.TargetObjectID)
		if !isPetFound || !isOwnerFound || pet.HitPoint <= 0 || pet.OwnerObjectID != owner.ObjectID ||
			pet.UserID != owner.UserID || pet.PeerGeneration != owner.PeerGeneration ||
			(ownerUserID != 0 && pet.UserID != ownerUserID) {
			continue
		}
		packet, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
			SourceObjectID: pet.ObjectID, TargetObjectID: owner.ObjectID, ModifierID: modifier.GUID,
			InstanceID: modifier.InstanceID, StackCount: 1, IsIndefinite: true,
		})
		if err != nil {
			return nil, fmt.Errorf("signBaseline: %w", err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}
