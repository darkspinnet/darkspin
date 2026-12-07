package gameplay

const sidekickLootFind = float32(0.1)

func (e *gameplayPeerSession) isSidekickActive() bool {
	return e != nil && e.binding.SidekickRule != nil && e.zone != nil && !e.binding.IsServerBot &&
		e.deployedHitPoint() > 0 && e.binding.SidekickRule.IsActive(e.binding, e.zone.ActiveHumanParticipantCount())
}

func (e *gameplayPeerSession) campaignLootFind() float32 {
	lootFind := e.campaignPartAttribute(campaignLootFindAttribute)
	if e.isSidekickActive() {
		lootFind += sidekickLootFind
	}
	return lootFind
}
