package game

import (
	"errors"
	"strings"
)

const SecuritySwitchAbility = "InteractWithSecuritySwitch"
const SecuritySwitchClearUseCount = 3

type CampaignInteractableEvents struct {
	StartHash    uint32
	EndHash      uint32
	OptionalHash uint32
}

func (e CampaignDirector) isPlacedSecuritySwitch(nounName string) bool {
	switch strings.ToLower(e.Level) {
	case "tnx173_3":
		return strings.EqualFold(nounName, "SecurityDoorSwitch.Noun")
	case "test_ai_arena":
		return strings.EqualFold(nounName, "tnx_object_interactivecover_switch.Noun")
	default:
		return false
	}
}

// SecuritySwitchUse holds the selected target through the accepted action.
// The installed switch placements allow one attempt; the Lua hit callback
// writes one raw use on failure and three on success.
type SecuritySwitchUse struct {
	use   CampaignScriptUse
	isHit bool
}

func (e *CampaignScriptRegistry) ReserveSecuritySwitch(use CampaignScriptUse) (*SecuritySwitchUse, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	objectID := use.Invocation.TargetObjectID
	registration, isFound := e.registrationsByObjectID[objectID]
	if !isFound || registration.MarkerID != use.Invocation.MarkerID || registration.CallbackName != SecuritySwitchAbility ||
		use.Invocation.CallbackName != SecuritySwitchAbility || registration.UseLimit != 1 || use.UseLimit != 1 ||
		use.UseCount != 1 || e.useCountsByObjectID[objectID] != 0 || e.securitySwitchesByID[objectID] != nil {
		return nil, errors.New("security switch unavailable")
	}
	reservation := &SecuritySwitchUse{use: use}
	if e.securitySwitchesByID == nil {
		e.securitySwitchesByID = make(map[uint32]*SecuritySwitchUse)
	}
	e.securitySwitchesByID[objectID] = reservation
	return reservation, nil
}

func (e *CampaignScriptRegistry) CommitSecuritySwitchHit(reservation *SecuritySwitchUse, isSecurityZoneClear bool) (CampaignScriptUse, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if reservation == nil {
		return CampaignScriptUse{}, errors.New("security switch use missing")
	}
	use := reservation.use
	objectID := use.Invocation.TargetObjectID
	if e.securitySwitchesByID[objectID] != reservation || reservation.isHit {
		return CampaignScriptUse{}, errors.New("security switch use stale")
	}
	if isSecurityZoneClear {
		use.UseCount = SecuritySwitchClearUseCount
	}
	e.useCountsByObjectID[objectID] = use.UseCount
	reservation.isHit = true
	return use, nil
}

func (e *CampaignScriptRegistry) ReleaseSecuritySwitch(reservation *SecuritySwitchUse) {
	if reservation == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	objectID := reservation.use.Invocation.TargetObjectID
	if e.securitySwitchesByID[objectID] == reservation {
		delete(e.securitySwitchesByID, objectID)
	}
}
