package raknet

import (
	"context"
	"fmt"
	"net"
)

type arrivalKey struct{}

// Arrival records a validated datagram acknowledged before gameplay dispatch.
type Arrival struct {
	generation uint64
	datagram   Datagram
	isAccepted bool
}

// WithArrival keeps cancellation tied to the peer worker.
func (e *Arrival) WithArrival(ctx context.Context) context.Context {
	if e == nil {
		return ctx
	}
	return context.WithValue(ctx, arrivalKey{}, e)
}

// HandleArrival keeps transport acknowledgements independent of gameplay.
// The peer worker still owns reliable message ordering and gameplay dispatch.
func (e *Server) HandleArrival(ctx context.Context, address *net.UDPAddr, packet []byte) (*Arrival, bool) {
	if address == nil || len(packet) == 0 || packet[0]&0x80 == 0 {
		return nil, false
	}
	if packet[0] == 0xc0 {
		sequences, err := DecodeACK(packet)
		if err != nil {
			return nil, false
		}
		responses, err := e.handleAcknowledgement(address, false, sequences)
		if err != nil || len(responses) > 0 {
			return nil, false
		}
		e.observeDatagram(ctx, ObservationClientToServer, ObservationDatagram, address, packet)
		return nil, true
	}
	e.mu.Lock()
	conn, current := e.conn, e.peers[address.String()]
	e.mu.Unlock()
	if conn == nil || current == nil {
		return nil, false
	}
	if packet[0] == 0xa0 {
		return nil, e.repairArrival(ctx, address, packet, current, conn)
	}
	datagram, err := DecodeDatagram(packet)
	if err != nil {
		return nil, false
	}
	ack := EncodeACK(datagram.Sequence)
	written, err := conn.WriteToUDP(ack, address)
	if err != nil {
		// Leave the normal queued ACK in place if the early write failed.
		e.reportScheduleError(fmt.Errorf("arrivalACK: %w", err))
		return nil, false
	}
	if written != len(ack) {
		return nil, false
	}
	e.observeDatagram(ctx, ObservationServerToClient, ObservationDatagram, address, ack)
	arrival := &Arrival{generation: current.generation, datagram: datagram}
	e.mu.Lock()
	if current != e.peers[address.String()] || conn != e.conn {
		e.mu.Unlock()
		return nil, true
	}
	// Leave initial sequence selection to the worker processing the handshake.
	if !current.isConnected || !current.receive.isDatagramInitialized {
		e.mu.Unlock()
		return arrival, false
	}
	isAccepted, gaps := current.acceptDatagram(datagram.Sequence)
	connGeneration := e.connGeneration
	e.mu.Unlock()
	if len(gaps) > 0 {
		nack := EncodeNACK(gaps...)
		err = e.writeDatagram(conn, address, nack)
		if err != nil {
			e.reportScheduleError(fmt.Errorf("arrivalNACK: %w", err))
		} else {
			e.observeDatagram(ctx, ObservationServerToClient, ObservationDatagram, address, nack)
		}
	}
	if !isAccepted {
		e.observeDatagram(ctx, ObservationClientToServer, ObservationDatagram, address, packet)
		return nil, true
	}
	arrival.isAccepted = true
	if len(datagram.Packets) == 1 && e.answerPing(ctx, address, current, conn, datagram, packet) {
		e.signalConnectedPoll(conn, connGeneration)
		return nil, true
	}
	return arrival, false
}

// Only standalone unreliable pings can bypass reassembly and message ordering.
func (e *Server) answerPing(ctx context.Context, address *net.UDPAddr, current *peer, conn *net.UDPConn, datagram Datagram, packet []byte) bool {
	ping := datagram.Packets[0]
	if ping.Reliability != Unreliable || ping.IsSplit || len(ping.Payload) != 9 || ping.Payload[0] != 0 ||
		!current.outboundMu.TryLock() {
		return false
	}
	defer current.outboundMu.Unlock()
	if !e.outboundMu.TryRLock() {
		return false
	}
	defer e.outboundMu.RUnlock()
	e.mu.Lock()
	isCurrent := e.conn == conn && e.peers[address.String()] == current
	e.mu.Unlock()
	if !isCurrent {
		return true
	}
	pong, err := e.connectedPongPayload(address, ping.Payload)
	if err != nil {
		return false
	}
	response, err := e.encodeConnectedOnChannel(address, ReliableOrdered, 1, pong)
	if err != nil {
		e.reportScheduleError(fmt.Errorf("arrivalPong: %w", err))
		return false
	}
	e.observeDatagram(ctx, ObservationClientToServer, ObservationDatagram, address, packet)
	e.observeApplication(ctx, address, datagram.Sequence, ping)
	err = e.writeDatagram(conn, address, response)
	if err != nil {
		e.reportScheduleError(fmt.Errorf("arrivalPongWrite: %w", err))
	} else {
		e.observeDatagram(ctx, ObservationServerToClient, ObservationDatagram, address, response)
	}
	return true
}

func (e *Server) repairArrival(ctx context.Context, address *net.UDPAddr, packet []byte, current *peer, conn *net.UDPConn) bool {
	// Fall back to the worker instead of blocking the shared socket on a busy peer.
	if !current.outboundMu.TryLock() {
		return false
	}
	defer current.outboundMu.Unlock()
	if !e.outboundMu.TryRLock() {
		return false
	}
	defer e.outboundMu.RUnlock()
	e.mu.Lock()
	isCurrent := e.conn == conn && e.peers[address.String()] == current
	e.mu.Unlock()
	if !isCurrent {
		return true
	}
	sequences, err := DecodeACK(packet)
	if err != nil {
		return false
	}
	responses, err := e.handleAcknowledgement(address, true, sequences)
	if err != nil {
		return false
	}
	e.observeDatagram(ctx, ObservationClientToServer, ObservationDatagram, address, packet)
	for _, response := range responses {
		err = e.writeDatagram(conn, address, response)
		if err != nil {
			e.reportScheduleError(fmt.Errorf("arrivalRepair: %w", err))
			break
		}
		e.observeDatagram(ctx, ObservationServerToClient, ObservationRetransmit, address, response)
	}
	return true
}
