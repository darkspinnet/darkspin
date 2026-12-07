package party

import (
	"context"
	"fmt"
	"maps"
)

type AttributeRequest struct {
	PartyID    uint32
	ActorID    int64
	MemberID   int64 // Zero selects party-wide attributes.
	Attributes map[string]string
}

func (e *Service) SetAttributes(ctx context.Context, req AttributeRequest) (Snapshot, error) {
	err := ctx.Err()
	if err != nil {
		return Snapshot{}, fmt.Errorf("attributeContext: %w", err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	group := e.parties[req.PartyID]
	if group == nil {
		return Snapshot{}, fmt.Errorf("attributeParty: %w", ErrPartyMissing)
	}
	member, isMember := group.members[req.ActorID]
	if !isMember || (req.MemberID != 0 && req.MemberID != req.ActorID) ||
		(req.MemberID == 0 && group.leaderID != req.ActorID) {
		return Snapshot{}, fmt.Errorf("attributeActor: %w", ErrNotAuthorized)
	}
	if len(req.Attributes) != 0 {
		if req.MemberID != 0 {
			member.Attributes = mergeAttributes(member.Attributes, req.Attributes)
			group.members[req.ActorID] = member
		} else {
			group.attributes = mergeAttributes(group.attributes, req.Attributes)
		}
		group.revision++
	}
	return snapshot(group), nil
}

func mergeAttributes(attributes, changes map[string]string) map[string]string {
	if attributes == nil {
		return maps.Clone(changes)
	}
	maps.Copy(attributes, changes)
	return attributes
}
