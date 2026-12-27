package gameplay

func (e *arenaHitStatus) attachCompanionLocked(packets [][]byte) {
	world := e.companionWorld
	if world.companionStatuses == nil {
		world.companionStatuses = make(map[uint32]map[arenaHitStatusKey]*arenaHitStatus)
	}
	if previous := world.companionStatuses[e.objectID][e.key()]; previous != nil && previous != e {
		previous.retire(nil)
	}
	if world.companionStatuses[e.objectID] == nil {
		world.companionStatuses[e.objectID] = make(map[arenaHitStatusKey]*arenaHitStatus)
	}
	world.companionStatuses[e.objectID][e.key()] = e
	e.runtime.registry.queueArenaForcePulsePacketsLocked(e.gameID, packets)
}

func (e *arenaAbilityWorld) retireCompanionStatusesLocked(objectID uint32) {
	for _, status := range e.companionStatuses[objectID] {
		status.retire(nil)
	}
}

func (e *arenaHitStatus) isCurrentCompanionLocked(match *arenaMatchState) bool {
	return !e.isRetired && match != nil && e.companionWorld != nil && match.abilityWorld == e.companionWorld &&
		e.companionWorld.companionStatuses[e.objectID][e.key()] == e
}
