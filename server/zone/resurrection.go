package zone

import "time"

// Build 103 sub_9F5660 checks these strict thresholds. The original counter
// writers are unknown, so use mission defeats since a loss or substitution.
const (
	resurrectionWait            = 30 * time.Second
	resurrectionDefeatThreshold = 20
	resurrectionDropLimit       = 3
)

func (e *Zone) syncResurrectionGateLocked() {
	gate := &e.resurrectionGate
	if gate.DropCount >= resurrectionDropLimit {
		return
	}
	for userID, memberSquad := range e.checkpointSquads {
		if !e.members[userID].IsConnected {
			continue
		}
		for _, character := range memberSquad.State.Characters {
			if !character.IsAvailable || character.HitPoints > 0 {
				continue
			}
			if gate.ReadyAfter == 0 {
				gate.ReadyAfter = time.Since(e.startedAt) + resurrectionWait
				gate.DefeatBaseline = e.info.ObjectiveProgress.DefeatCountIncluding(0)
			}
			return
		}
	}
	gate.ReadyAfter = 0
	gate.DefeatBaseline = 0
	gate.AuxiliaryDefeatCount = 0
}

// CanDropResurrection checks the shared mission budget before a health roll.
func (e *Zone) CanDropResurrection(now time.Time, objectID uint32, isAuxiliary bool) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.syncResurrectionGateLocked()
	gate := e.resurrectionGate
	if gate.DropCount >= resurrectionDropLimit || gate.ReadyAfter == 0 ||
		now.Sub(e.startedAt) <= gate.ReadyAfter {
		return false
	}
	count := e.info.ObjectiveProgress.DefeatCountIncluding(objectID) + gate.AuxiliaryDefeatCount
	if isAuxiliary {
		count++
	}
	return count-gate.DefeatBaseline > resurrectionDefeatThreshold
}

// RecordResurrectionRoll counts committed summon kills separately from mission objectives.
func (e *Zone) RecordResurrectionRoll(now time.Time, objectID uint32, isAuxiliary, isDropped bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	gate := &e.resurrectionGate
	if !isDropped {
		if isAuxiliary && gate.ReadyAfter != 0 && gate.DropCount < resurrectionDropLimit {
			gate.AuxiliaryDefeatCount++
		}
		return
	}
	gate.DropCount++
	gate.AuxiliaryDefeatCount = 0
	gate.ReadyAfter = now.Sub(e.startedAt) + resurrectionWait
	gate.DefeatBaseline = e.info.ObjectiveProgress.DefeatCountIncluding(objectID)
}
