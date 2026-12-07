package gameplay

import (
	"context"
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
)

func (e gameplayPeerSession) isContinuedPartyDeployment() bool {
	return e.binding.Mode == game.ModeChain && !e.binding.IsServerBot &&
		e.chainPlanetsCompleted != 0 && e.binding.ParticipantCount > 1
}

// Gate GameStart on the continuing roster's loaded status. Each client can
// load independently, but nobody enters the dungeon while a teammate loads.
func (e gameplayStatusRuntime) startContinuedCampaign(
	ctx context.Context, packet raknet.Packet, peerSession gameplayPeerSession,
) ([][]byte, error) {
	if peerSession.stage.IsDungeon() || peerSession.lastPlayerStatus.Status&8 == 0 {
		return nil, nil
	}
	expectedMask := peerSession.binding.PlayerMask & e.gameplayJoin.CampaignPlayerMask(peerSession.binding.GameID)
	if expectedMask&(uint32(1)<<peerSession.binding.Slot) == 0 {
		return nil, nil
	}
	var readyMask uint32
	e.registry.mutex.RLock()
	for _, member := range e.registry.sessions {
		if !member.binding.IsServerBot && isSameCampaignStage(member.binding, peerSession.binding) &&
			(member.stage.IsDungeon() || member.lastPlayerStatus.Status&8 != 0) {
			readyMask |= uint32(1) << member.binding.Slot
		}
	}
	e.registry.mutex.RUnlock()
	if readyMask&expectedMask != expectedMask {
		return nil, nil
	}
	packets, err := e.startCampaign(ctx, packet, peerSession, peerSession.lastPlayerStatus)
	if err != nil {
		return nil, fmt.Errorf("continueStart: %w", err)
	}
	err = e.startServerBotDungeons(ctx, packet, peerSession)
	if err != nil {
		return nil, fmt.Errorf("continueStartBots: %w", err)
	}
	return packets, nil
}
