package raknet

import (
	"errors"
	"fmt"
	"net"
)

const (
	datagramHeaderLength = 4
	// A complete ReliableOrdered message has flags, bit length, message number,
	// order number and channel in front of its payload.
	orderedMessageHeaderLength = 1 + 2 + 3 + 3 + 1
)

// encodeOrderedBatch encodes payloads in order on the ordered application
// channel. Neighbouring payloads share one datagram up to the negotiated MTU;
// the client reads messages from a datagram until it is empty. Oversized
// payloads keep their own split datagrams. The caller holds the peer's outbound
// lock, which makes the message and order numbers of the whole batch contiguous.
func (s *Server) encodeOrderedBatch(
	address *net.UDPAddr, payloads [][]byte,
) ([][]byte, error) {
	if address == nil {
		return nil, errors.New("batch address missing")
	}
	s.mu.Lock()
	currentPeer := s.peers[address.String()]
	if currentPeer == nil {
		s.mu.Unlock()
		return nil, errors.New("batch peer unknown")
	}
	mtu := currentPeer.mtu
	s.mu.Unlock()
	if mtu <= 0 {
		mtu = 1464
	}
	responses := make([][]byte, 0, len(payloads))
	for first := 0; first < len(payloads); {
		length := datagramHeaderLength
		last := first
		for last < len(payloads) {
			messageLength := orderedMessageHeaderLength + len(payloads[last])
			if length+messageLength > mtu {
				break
			}
			length += messageLength
			last++
		}
		if last-first < 2 {
			encoded, err := s.encodeConnectedPackets(address, ReliableOrdered, payloads[first])
			if err != nil {
				return nil, fmt.Errorf("batchSingle[%d]: %w", first, err)
			}
			responses = append(responses, encoded...)
			first++
			continue
		}
		encoded, err := s.encodeSharedDatagram(address, currentPeer, payloads[first:last])
		if err != nil {
			return nil, fmt.Errorf("batchShared[%d]: %w", first, err)
		}
		responses = append(responses, encoded)
		first = last
	}
	return responses, nil
}

func (s *Server) encodeSharedDatagram(
	address *net.UDPAddr, expectedPeer *peer, payloads [][]byte,
) ([]byte, error) {
	const orderChannel uint8 = 1
	count := uint32(len(payloads))
	s.mu.Lock()
	currentPeer := s.peers[address.String()]
	if currentPeer == nil || currentPeer != expectedPeer {
		s.mu.Unlock()
		return nil, errors.New("shared datagram peer changed")
	}
	if len(currentPeer.pendingDatagrams) >= maxPendingDatagram {
		s.mu.Unlock()
		return nil, errors.New("shared datagram retransmission window full")
	}
	sequence := currentPeer.nextDatagram
	if _, isFound := currentPeer.pendingDatagrams[sequence]; isFound {
		s.mu.Unlock()
		return nil, fmt.Errorf("shared datagram sequence %d remains unacknowledged", sequence)
	}
	messageIndex := currentPeer.nextMessageIndex
	orderIndex := currentPeer.nextOrderIndex[orderChannel]
	currentPeer.nextDatagram = advanceTriad(sequence, 1)
	currentPeer.nextMessageIndex = advanceTriad(messageIndex, count)
	currentPeer.nextOrderIndex[orderChannel] = advanceTriad(orderIndex, count)
	s.mu.Unlock()

	packets := make([]EncapsulatedPacket, len(payloads))
	for index, payload := range payloads {
		packets[index] = EncapsulatedPacket{
			Reliability:  ReliableOrdered,
			MessageIndex: advanceTriad(messageIndex, uint32(index)),
			OrderIndex:   advanceTriad(orderIndex, uint32(index)),
			OrderChannel: orderChannel, Payload: payload,
		}
	}
	response, err := EncodeDatagram(Datagram{Flags: 0x84, Sequence: sequence, Packets: packets})
	if err != nil {
		return nil, fmt.Errorf("sharedEncode: %w", err)
	}
	err = s.retainDatagrams(address, currentPeer, []outboundDatagram{
		newOutboundDatagram(sequence, response),
	})
	if err != nil {
		return nil, fmt.Errorf("sharedRetain: %w", err)
	}
	return response, nil
}
