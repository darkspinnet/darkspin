package npc

import "time"

// Build 103 sub_9DE030 chooses the hard category when both masks match.
type ControlCategory uint8

const (
	RootControlCategory ControlCategory = iota
	HardControlCategory
	controlCategoryCount
)

type controlHistory struct {
	deadline time.Time
	count    uint8
}

// PlayerControlAdmission represents a fresh, authored control instance from a
// player-controlled source. Its caller serializes admission through commit.
type PlayerControlAdmission struct {
	Duration time.Duration
	objectID uint32
	category ControlCategory
	at       time.Time
	previous controlHistory
}

func (e *Session) PlanPlayerControl(
	objectID uint32, category ControlCategory, at time.Time, duration time.Duration,
) (PlayerControlAdmission, bool) {
	if e == nil || category >= controlCategoryCount || at.IsZero() || duration <= 0 {
		return PlayerControlAdmission{}, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated {
		return PlayerControlAdmission{}, false
	}
	history := actor.status.controlHistories[category]
	count := history.count
	if !at.Before(history.deadline) {
		count = 0
	}
	if count >= 3 {
		return PlayerControlAdmission{}, false
	}
	return PlayerControlAdmission{
		Duration: max(time.Millisecond, duration/(1<<count)),
		objectID: objectID, category: category, at: at, previous: history,
	}, true
}

func (e *Session) RecordPlayerControl(admission PlayerControlAdmission) {
	if e == nil || admission.objectID == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[admission.objectID]
	if !isFound || actor.IsDefeated {
		return
	}
	history := &actor.status.controlHistories[admission.category]
	if *history != admission.previous {
		return
	}
	if !admission.at.Before(history.deadline) {
		history.count = 0
	}
	history.count++
	history.deadline = admission.at.Add(15 * time.Second)
	e.npcs[admission.objectID] = actor
}
