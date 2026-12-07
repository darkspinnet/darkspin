package raknet

import (
	"context"
	"fmt"
	"net"
)

// ClosePeerGeneration attempts the native graceful-close notification for an
// explicit administrative retirement. A stalled peer can still be retired
// when its ordinary outbound path cannot send another datagram.
func (e *Server) ClosePeerGeneration(address *net.UDPAddr, generation uint64) (bool, error) {
	if address == nil || generation == 0 {
		return false, nil
	}
	key := address.String()
	e.mu.Lock()
	current := e.peers[key]
	isCurrent := current != nil && current.generation == generation
	e.mu.Unlock()
	if !isCurrent {
		return false, nil
	}
	if !current.outboundMu.TryLock() {
		return e.RetirePeerGeneration(address, generation), nil
	}
	defer current.outboundMu.Unlock()
	isRetired, datagram, err := e.sendPeerClose(address, current)
	if !isRetired {
		return false, nil
	}
	remote := cloneUDPAddress(address)
	go e.notifyExpiredPeers([]peerDeparture{{address: remote, generation: generation}})
	if err != nil {
		return true, fmt.Errorf("peerClose: %w", err)
	}
	if len(datagram) != 0 {
		e.observeDatagram(context.Background(), ObservationServerToClient, ObservationDatagram, remote, datagram)
	}
	return true, nil
}

func (e *Server) sendPeerClose(address *net.UDPAddr, current *peer) (bool, []byte, error) {
	e.outboundMu.RLock()
	defer e.outboundMu.RUnlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	key := address.String()
	if e.peers[key] != current {
		return false, nil, nil
	}
	defer delete(e.peers, key)
	if !current.isConnected || e.conn == nil {
		return true, nil, nil
	}
	// Build 103 closes with a reliable-ordered one-byte 0x13 on channel 1.
	const channel = 1
	sequence := current.nextDatagram
	if _, isPending := current.pendingDatagrams[sequence]; isPending {
		return true, nil, fmt.Errorf("closeSequence: %d remains unacknowledged", sequence)
	}
	datagram, err := EncodeDatagram(Datagram{
		Flags: 0x84, Sequence: sequence,
		Packets: []EncapsulatedPacket{{
			Reliability: ReliableOrdered, MessageIndex: current.nextMessageIndex,
			OrderIndex: current.nextOrderIndex[channel], OrderChannel: channel, Payload: []byte{0x13},
		}},
	})
	if err != nil {
		return true, nil, fmt.Errorf("closeEncode: %w", err)
	}
	// Keep generation replacement outside the final write so a new connection
	// using this address never receives a close intended for the previous peer.
	count, err := e.conn.WriteToUDP(datagram, address)
	if err != nil {
		return true, nil, fmt.Errorf("closeWrite: %w", err)
	}
	if count != len(datagram) {
		return true, nil, fmt.Errorf("closeWrite: sent %d of %d bytes", count, len(datagram))
	}
	return true, datagram, nil
}
