package sporenet

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

var ErrAssociationMemberMissing = errors.New("association member missing")

// UpdateUserAssociations applies and durably stores one association-list
// mutation. A failed save restores the accepted in-memory aggregate.
func (m *UserManager) UpdateUserAssociations(
	ctx context.Context, user *User, listType uint32, members []AssociationMember, isAddition bool,
) error {
	if user == nil {
		return errors.New("association user missing")
	}
	if listType == 0 {
		return errors.New("association list missing")
	}
	if isAddition {
		for _, member := range members {
			if member.ID == user.Account.ID {
				return errors.New("association self target")
			}
		}
	}
	if len(members) == 0 {
		return nil
	}
	user.mutation.Lock()
	defer user.mutation.Unlock()
	previous := user.associationSnapshot()
	if !isAddition {
		for _, member := range members {
			isPresent := slices.ContainsFunc(previous[listType], func(current AssociationMember) bool {
				return current.ID == member.ID
			})
			if !isPresent {
				return fmt.Errorf("removeAssociation[%d]: %w", member.ID, ErrAssociationMemberMissing)
			}
		}
	}
	user.UpdateAssociations(listType, members, isAddition)
	var eventAppend userEventAppend
	if isAddition && listType == FriendAssociationList {
		eventAppend = user.appendEvents(friendAddedEvents(previous[listType], members)...)
	}
	err := m.repository.Save(ctx, user.Record())
	if err != nil {
		user.restoreAssociations(previous)
		if eventAppend.isChanged {
			user.restoreEvents(eventAppend.previousEvents)
		}
		return fmt.Errorf("associationSave: %w", err)
	}
	return nil
}

func (u *User) associationSnapshot() map[uint32][]AssociationMember {
	u.mu.RLock()
	associations := cloneAssociations(u.Associations)
	u.mu.RUnlock()
	return associations
}

// HasAssociationMember reports whether a saved association still names a user.
func (u *User) HasAssociationMember(userID int64) bool {
	if u == nil || userID <= 0 {
		return false
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	for _, members := range u.Associations {
		for _, member := range members {
			if member.ID == userID {
				return true
			}
		}
	}
	return false
}

func (u *User) restoreAssociations(associations map[uint32][]AssociationMember) {
	u.mu.Lock()
	u.Associations = cloneAssociations(associations)
	u.mu.Unlock()
}
