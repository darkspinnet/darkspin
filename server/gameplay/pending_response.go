package gameplay

// A managed response can contain several application frames and polls before
// its final transport commit. Select pending bytes once across that whole scope.
// Batches appended after selection wait for the next response; no queued bytes
// are removed here, so a failed write remains retryable under a fresh response ID.
// The caller holds registry.mutex, and managed peer responses are serialized.
func (e *gameplayPeerSession) pendingPacketsForResponse(responseID uint64) ([][]byte, uint64) {
	if e == nil || (responseID != 0 && e.pendingPacketResponseID == responseID) {
		return nil, 0
	}
	packets, batchID := e.pendingPackets()
	if responseID != 0 && len(packets) != 0 {
		e.pendingPacketResponseID = responseID
	}
	return packets, batchID
}

// isBaselineDeferred marks batches that are refreshed or bound to an object at
// delivery. They must follow a baseline, never precede it.
func (e pendingPeerPacketBatch) isBaselineDeferred() bool {
	return e.overdriveFrame != nil || e.questFrame != nil || e.mutationElite != nil ||
		e.mutationEvent != nil || e.mutationFeedback != nil ||
		e.channelCreation != nil || e.channelRemoval != nil || e.isPassiveAuraPresentation
}

// pendingPacketsBeforeBaseline selects the plain batches that are older than a
// baseline. The other batches keep their order, get newer IDs so that the commit
// of the selection cannot remove them, and stay queued for the next response.
func (e *gameplayPeerSession) pendingPacketsBeforeBaseline(responseID uint64) ([][]byte, uint64) {
	if e == nil || (responseID != 0 && e.pendingPacketResponseID == responseID) {
		return nil, 0
	}
	plain := make([]pendingPeerPacketBatch, 0, len(e.pendingPacketBatches))
	deferred := make([]pendingPeerPacketBatch, 0)
	isOrderHeld := false
	for _, batch := range e.pendingPacketBatches {
		// These two keep their original packets. A newer plain batch may cancel
		// what they create, so nothing behind them may overtake them.
		isOrderHeld = isOrderHeld || batch.isPassiveAuraPresentation ||
			batch.mutationFeedback != nil && len(batch.mutationFeedback.packets) != 0
		if isOrderHeld || batch.isBaselineDeferred() {
			e.nextPendingPacketID++
			batch.id = e.nextPendingPacketID
			deferred = append(deferred, batch)
			continue
		}
		plain = append(plain, batch)
	}
	e.pendingPacketBatches = plain
	packets, batchID := e.pendingPacketsForResponse(responseID)
	e.pendingPacketBatches = append(e.pendingPacketBatches, deferred...)
	return packets, batchID
}
