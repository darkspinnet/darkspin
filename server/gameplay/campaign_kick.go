package gameplay

import (
	"context"
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
)

func (e campaignResultRuntime) isKickPeer(packet raknet.Packet, peer gameplayPeerSession) bool {
	if !peer.stage.IsDungeon() || peer.isRejoinPending || peer.binding.Mode != game.ModeChain ||
		peer.binding.IsServerBot || packet.TransportGeneration == 0 || packet.TransportGeneration != peer.transportGeneration {
		return false
	}
	key := gameplaySessionMemberKey(peer)
	e.registry.mutex.RLock()
	isCurrent := e.registry.memberEndpoints[key] == packet.Address.String() &&
		e.registry.memberTransports[key] == packet.TransportGeneration
	e.registry.mutex.RUnlock()
	return isCurrent
}

func (e campaignResultRuntime) handleKick(ctx context.Context, packet raknet.Packet, peer gameplayPeerSession) ([][]byte, error) {
	if !e.isKickPeer(packet, peer) {
		return nil, nil
	}
	command, err := raknet.DecodeChainPlayerCommand(packet.Payload)
	if err != nil {
		return nil, nil
	}
	var targetSlot *uint16
	if command.Type == raknet.ChainPlayerSlotUpdate {
		slot := uint16(command.PlayerSlot)
		targetSlot = &slot
	}
	err = e.gameplayJoin.VoteCampaignKick(ctx, peer.binding, targetSlot, command.PlayerFlag)
	if err != nil {
		return nil, fmt.Errorf("campaignKick: %w", err)
	}
	return nil, nil
}

func (e campaignResultRuntime) kickPrompt(packet raknet.Packet, peer gameplayPeerSession) ([][]byte, error) {
	if !e.isKickPeer(packet, peer) {
		return nil, nil
	}
	slot, isPrompted := e.gameplayJoin.CampaignKickPrompt(peer.binding)
	if !isPrompted {
		return nil, nil
	}
	prompt, err := raknet.MarshalApplication(raknet.VoteKickStartedMessage{TargetPlayerSlot: uint8(slot)})
	if err != nil {
		return nil, fmt.Errorf("kickPrompt: %w", err)
	}
	return [][]byte{prompt}, nil
}
