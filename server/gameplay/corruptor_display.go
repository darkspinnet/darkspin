package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/zone"
	bossraknet "github.com/darkspinnet/darkspin/server/zone/boss/raknet103"
)

func (e campaignNPCActionRuntime) clearCorruptorDisplayLocked(world *zone.Zone, leaderObjectID uint32) error {
	packet, err := setCorruptorDisplay(world, leaderObjectID, 0)
	if err != nil {
		return fmt.Errorf("corruptorDisplayClear: %w", err)
	}
	if len(packet) == 0 {
		return nil
	}
	for sessionKey, member := range e.registry.sessions {
		if member.zone == world && !member.isZoneTerminal() {
			member.queueCampaignPackets([][]byte{packet})
			e.registry.sessions[sessionKey] = member
		}
	}
	for _, retained := range e.registry.retainedSessions {
		if retained.peerSession.zone == world && !retained.peerSession.isZoneTerminal() {
			retained.peerSession.queueCampaignPackets([][]byte{packet})
		}
	}
	return nil
}

func (e *corruptorDeathRun) clearJobDisplayLocked() error {
	if e.world.Boss().DisplayedBoss(e.job.OwnerObjectID) != e.job.ObjectID {
		return nil
	}
	packet, err := setCorruptorDisplay(e.world, e.job.OwnerObjectID, 0)
	if err != nil {
		return fmt.Errorf("corruptorDisplayRetire: %w", err)
	}
	if len(packet) != 0 {
		e.queueLocked([][]byte{packet})
	}
	return nil
}

func setCorruptorDisplay(world *zone.Zone, leaderObjectID, objectID uint32) ([]byte, error) {
	packet, err := bossraknet.DisplayedBoss(objectID)
	if err != nil {
		return nil, fmt.Errorf("corruptorDisplayPacket: %w", err)
	}
	if !world.Boss().SetDisplayedBoss(leaderObjectID, objectID) {
		return nil, nil
	}
	return packet, nil
}
