package checkpoint

import (
	"context"
	"fmt"
)

// ExcludeCampaignMember retires this player's durable resume and filters
// captures already queued or taken later in the same mission.
func (e *Manager) ExcludeCampaignMember(ctx context.Context, zoneID, userID uint64) error {
	if e == nil || e.store == nil {
		return nil
	}
	e.memberMu.Lock()
	defer e.memberMu.Unlock()
	e.storeMu.Lock()
	defer e.storeMu.Unlock()
	stored, isStored, err := e.store.Load(ctx, zoneID)
	if err != nil {
		return fmt.Errorf("kickLoad: %w", err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	exclusions := map[uint64]struct{}{userID: {}}
	pending, isPending := e.pendingSnapshots[zoneID]
	if isPending {
		pending, err = checkpointWithoutMembers(pending, exclusions)
		if err != nil {
			return fmt.Errorf("kickPending: %w", err)
		}
	}
	if isStored {
		member, isFound := checkpointMember(stored, userID)
		if isFound && member.UserID == userID {
			stored, err = checkpointWithoutMembers(stored, exclusions)
			if err != nil {
				return fmt.Errorf("kickStored: %w", err)
			}
			if len(stored.Members) == 0 {
				err = e.store.Delete(ctx, zoneID)
			} else {
				err = e.store.Save(ctx, stored)
			}
			if err != nil {
				return fmt.Errorf("kickWrite: %w", err)
			}
		}
	}
	if e.declinedMembers[zoneID] == nil {
		e.declinedMembers[zoneID] = make(map[uint64]struct{})
	}
	e.declinedMembers[zoneID][userID] = struct{}{}
	if isPending {
		if len(pending.Members) == 0 {
			delete(e.pendingSnapshots, zoneID)
		} else {
			e.pendingSnapshots[zoneID] = pending
		}
	}
	return nil
}
