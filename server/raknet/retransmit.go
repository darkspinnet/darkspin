package raknet

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"time"
)

const (
	maxPendingDatagram         = 4096
	retransmissionMinimumDelay = 100 * time.Millisecond
	retransmissionMaximumDelay = time.Second
	retransmissionSweepDelay   = 50 * time.Millisecond
	connectedPollInterval      = 100 * time.Millisecond
	connectedPollMinimumRest   = 5 * time.Millisecond
	connectedPollMaximumRest   = 50 * time.Millisecond
	maxRetransmissionsPerSweep = 64
	reliablePeerTimeout        = 20 * time.Second
	peerIdleTimeout            = 2 * time.Minute
	writeFailureReportDelay    = 5 * time.Second
)

type outboundDatagram struct {
	sequence   uint32
	payload    []byte
	lastSent   time.Time
	retryCount uint8
}

// isDue applies one exponential backoff: the datagram's own attempts or the
// silence of the whole peer, whichever is longer.
func (e outboundDatagram) isDue(now time.Time, delay time.Duration, peerBackoff uint8) bool {
	return now.Sub(e.lastSent) >= backedOffDelay(delay, max(e.retryCount, peerBackoff))
}

func backedOffDelay(delay time.Duration, backoff uint8) time.Duration {
	return min(retransmissionMaximumDelay, delay<<backoff)
}

func (e *outboundDatagram) markResent(now time.Time) {
	e.lastSent = now
	e.retryCount = min(e.retryCount+1, 4)
}

type retransmissionPublication struct {
	address  *net.UDPAddr
	peer     *peer
	sequence uint32
	payload  []byte
}

type peerExpiryCandidate struct {
	address *net.UDPAddr
	peer    *peer
}

func newOutboundDatagram(sequence uint32, payload []byte) outboundDatagram {
	return outboundDatagram{
		sequence: sequence, payload: append([]byte(nil), payload...),
		lastSent: time.Now(),
	}
}

// Connected messages survive a transient send failure in the resend window.
func (s *Server) writeDatagram(
	conn *net.UDPConn, address *net.UDPAddr, datagram []byte,
) error {
	written, err := conn.WriteToUDP(datagram, address)
	if err == nil {
		if written != len(datagram) {
			return fmt.Errorf("socketShortWrite: %d of %d", written, len(datagram))
		}
		return nil
	}
	if errors.Is(err, net.ErrClosed) || !isConnectedDataDatagram(datagram) {
		return fmt.Errorf("socketWrite: %w", err)
	}
	now := time.Now()
	s.mu.Lock()
	isReportDue := now.Sub(s.lastWriteFailure) >= writeFailureReportDelay
	if isReportDue {
		s.lastWriteFailure = now
	}
	s.mu.Unlock()
	if isReportDue {
		s.reportScheduleError(fmt.Errorf("datagram to %s lost, will be repeated: %w", address, err))
	}
	return nil
}

func advanceTriad(index uint32, count uint32) uint32 {
	return (index + count) & 0x00ffffff
}

func (s *Server) retainDatagrams(
	address *net.UDPAddr, expectedPeer *peer, datagrams []outboundDatagram,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	currentPeer := s.peers[address.String()]
	if currentPeer == nil || currentPeer != expectedPeer {
		return errors.New("retransmission peer changed")
	}
	if currentPeer.pendingDatagrams == nil {
		currentPeer.pendingDatagrams = make(map[uint32]outboundDatagram)
	}
	if len(currentPeer.pendingDatagrams)+len(datagrams) > maxPendingDatagram {
		return errors.New("retransmission window full")
	}
	for _, datagram := range datagrams {
		if _, isFound := currentPeer.pendingDatagrams[datagram.sequence]; isFound {
			return fmt.Errorf("retransmission sequence %d retained twice", datagram.sequence)
		}
		currentPeer.pendingDatagrams[datagram.sequence] = datagram
	}
	return nil
}

func (s *Server) handleAcknowledgement(
	address *net.UDPAddr, isNACK bool, sequences []uint32,
) ([][]byte, error) {
	if address == nil {
		return nil, errors.New("acknowledgement address missing")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	currentPeer := s.peers[address.String()]
	if currentPeer == nil {
		return nil, nil
	}
	now := time.Now()
	currentPeer.lastReceive = now
	if !isNACK {
		// The client collects acknowledgements for tens of milliseconds, so the
		// oldest datagram in one ACK describes the slowest normal answer. Using
		// the newest one would settle on a delay that resends healthy traffic.
		sample := time.Duration(0)
		for _, sequence := range sequences {
			datagram, isPending := currentPeer.pendingDatagrams[sequence]
			if isPending && datagram.retryCount == 0 {
				sample = max(sample, now.Sub(datagram.lastSent))
			}
			delete(currentPeer.pendingDatagrams, sequence)
		}
		if sample > 0 {
			currentPeer.resendBackoff = 0
			if currentPeer.ackRoundTrip == 0 {
				currentPeer.ackRoundTrip = sample
			} else {
				currentPeer.ackRoundTrip += (sample - currentPeer.ackRoundTrip) / 8
			}
		}
		return nil, nil
	}
	responses := make([][]byte, 0, min(len(sequences), maxRetransmissionsPerSweep))
	for _, sequence := range sequences {
		if len(responses) == maxRetransmissionsPerSweep {
			break
		}
		datagram, isFound := currentPeer.pendingDatagrams[sequence]
		if !isFound || datagram.retryCount != 0 && now.Sub(datagram.lastSent) < retransmissionMinimumDelay {
			continue
		}
		datagram.markResent(now)
		currentPeer.pendingDatagrams[sequence] = datagram
		responses = append(responses, append([]byte(nil), datagram.payload...))
	}
	return responses, nil
}

func (e *peer) retransmissionDelay() time.Duration {
	if e.ackRoundTrip <= 0 || e.ackRoundTrip >= retransmissionMaximumDelay/3 {
		return retransmissionMaximumDelay
	}
	return max(retransmissionMinimumDelay, 3*e.ackRoundTrip)
}

// noteResendTimeout slows every pending and future datagram of a silent peer.
// A resent datagram never yields a round-trip sample, so without this a peer
// that became slower than the current delay would be resent to forever.
func (e *peer) noteResendTimeout(now time.Time, delay time.Duration) {
	if now.Sub(e.lastResendTimeout) < delay {
		return
	}
	e.lastResendTimeout = now
	e.resendBackoff = min(e.resendBackoff+1, 4)
}

func (e *peer) isExpiredAt(now time.Time) bool {
	if e.lastReceive.IsZero() {
		return false
	}
	timeout := peerIdleTimeout
	if e.isConnected && len(e.pendingDatagrams) != 0 {
		timeout = reliablePeerTimeout
	}
	return now.Sub(e.lastReceive) >= timeout
}

func (s *Server) collectDueRetransmissions(
	now time.Time, expectedConn *net.UDPConn, expectedGeneration uint64,
) ([]retransmissionPublication, []peerExpiryCandidate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != expectedConn || s.connGeneration != expectedGeneration {
		return nil, nil
	}
	publications := make([]retransmissionPublication, 0)
	expired := make([]peerExpiryCandidate, 0)
	for _, currentPeer := range s.peers {
		if currentPeer.address == nil {
			continue
		}
		if currentPeer.isExpiredAt(now) {
			expired = append(expired, peerExpiryCandidate{
				address: cloneUDPAddress(currentPeer.address), peer: currentPeer,
			})
			continue
		}
		resendDelay := currentPeer.retransmissionDelay()
		var dueDatagrams []outboundDatagram
		for _, datagram := range currentPeer.pendingDatagrams {
			if datagram.isDue(now, resendDelay, currentPeer.resendBackoff) {
				dueDatagrams = append(dueDatagrams, datagram)
			}
		}
		// Prioritize the oldest attempt so each pending packet gets a turn
		// even while new traffic arrives.
		slices.SortFunc(dueDatagrams, compareRetransmission)
		for _, datagram := range dueDatagrams[:min(len(dueDatagrams), maxRetransmissionsPerSweep)] {
			publications = append(publications, retransmissionPublication{
				address: currentPeer.address,
				peer:    currentPeer, sequence: datagram.sequence,
			})
		}
	}
	return publications, expired
}

func compareRetransmission(left, right outboundDatagram) int {
	if order := left.lastSent.Compare(right.lastSent); order != 0 {
		return order
	}
	return int(left.sequence) - int(right.sequence)
}

func (s *Server) removeExpiredPeer(
	candidate peerExpiryCandidate, now time.Time,
) bool {
	if candidate.address == nil || candidate.peer == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	currentPeer := s.peers[candidate.address.String()]
	if currentPeer != candidate.peer || !currentPeer.isExpiredAt(now) {
		return false
	}
	s.notifyCloseLocked(currentPeer)
	delete(s.peers, candidate.address.String())
	return true
}

func (s *Server) runRetransmission(
	ctx context.Context,
	conn *net.UDPConn, generation uint64,
) {
	ticker := time.NewTicker(retransmissionSweepDelay)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			publications, expiryCandidate := s.collectDueRetransmissions(
				now, conn, generation,
			)
			expired := make([]peerDeparture, 0, len(expiryCandidate))
			timedOutPeers := make(map[*peer]time.Duration)
			for _, publication := range publications {
				if !publication.peer.outboundMu.TryLock() {
					continue
				}
				s.outboundMu.RLock()
				s.mu.Lock()
				isCurrent := s.peers[publication.address.String()] == publication.peer &&
					s.conn == conn && s.connGeneration == generation
				datagram, isPending := publication.peer.pendingDatagrams[publication.sequence]
				sendTime := time.Now()
				resendDelay := publication.peer.retransmissionDelay()
				isDue := isPending && datagram.isDue(
					sendTime, resendDelay, publication.peer.resendBackoff,
				)
				if isCurrent && isDue {
					timedOutPeers[publication.peer] = backedOffDelay(
						resendDelay, publication.peer.resendBackoff,
					)
					datagram.markResent(sendTime)
					publication.peer.pendingDatagrams[publication.sequence] = datagram
					publication.payload = append([]byte(nil), datagram.payload...)
				}
				s.mu.Unlock()
				if !isCurrent || !isDue {
					s.outboundMu.RUnlock()
					publication.peer.outboundMu.Unlock()
					continue
				}
				err := s.writeDatagram(conn, publication.address, publication.payload)
				if err == nil {
					s.observeDatagram(
						ctx, ObservationServerToClient, ObservationRetransmit,
						publication.address, publication.payload,
					)
				}
				s.outboundMu.RUnlock()
				publication.peer.outboundMu.Unlock()
				if err != nil {
					isRemoved := s.removeExpectedPeer(
						publication.address, publication.peer,
					)
					if isRemoved {
						expired = append(expired, peerDeparture{
							address:    publication.address,
							generation: publication.peer.generation,
						})
					}
				}
			}
			if len(timedOutPeers) != 0 {
				// Apply the backoff after the sweep, so that datagrams which were
				// due together are also resent together.
				s.mu.Lock()
				for timedOutPeer, resendDelay := range timedOutPeers {
					timedOutPeer.noteResendTimeout(now, resendDelay)
				}
				s.mu.Unlock()
			}
			for _, candidate := range expiryCandidate {
				if !candidate.peer.outboundMu.TryLock() {
					continue
				}
				isRemoved := s.removeExpiredPeer(candidate, time.Now())
				candidate.peer.outboundMu.Unlock()
				if isRemoved {
					expired = append(expired, peerDeparture{
						address:    candidate.address,
						generation: candidate.peer.generation,
					})
				}
			}
			if len(expired) != 0 {
				departures := append([]peerDeparture(nil), expired...)
				go s.notifyExpiredPeers(departures)
			}
		}
	}
}

// runConnectedPoll drives the world poll apart from the resend sweep. A long
// world scan must not postpone the recovery of a lost datagram: all application
// traffic is ordered, so everything after a gap waits on the client.
func (s *Server) runConnectedPoll(
	ctx context.Context, conn *net.UDPConn, generation uint64,
) {
	ticker := time.NewTicker(connectedPollInterval)
	defer ticker.Stop()
	rest := time.NewTimer(0)
	defer rest.Stop()
	<-rest.C
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.pollWake:
		case <-ticker.C:
		}
		startedAt := time.Now()
		s.pollConnectedCandidates(ctx, conn, generation)
		// Every scheduled publication requests a poll. Let input and scheduled
		// work run at least as long as the poll itself before the next one; a
		// request that arrives meanwhile stays queued in pollWake.
		rest.Reset(min(connectedPollMaximumRest,
			max(connectedPollMinimumRest, time.Since(startedAt))))
		select {
		case <-ctx.Done():
			return
		case <-rest.C:
		}
	}
}

// Coalesce scheduled completions without blocking producers. The connection
// context owns the receiver; the channel is never closed or shared with a
// different Server, and generation checks reject retired connection signals.
func (e *Server) signalConnectedPoll(conn *net.UDPConn, generation uint64) {
	e.mu.Lock()
	isCurrent := e.conn == conn && e.connGeneration == generation && e.pollHandler != nil
	e.mu.Unlock()
	if !isCurrent {
		return
	}
	select {
	case e.pollWake <- struct{}{}:
	default:
	}
}

func (e *Server) pollConnectedCandidates(ctx context.Context, conn *net.UDPConn, generation uint64) {
	for _, candidate := range e.connectedPollCandidates(conn, generation) {
		err := e.pollAndWriteConnected(ctx, conn, generation, candidate)
		if err != nil {
			e.reportScheduleError(fmt.Errorf("connectedPoll: %w", err))
		}
	}
}

func (s *Server) connectedPollCandidates(
	conn *net.UDPConn, generation uint64,
) []peerExpiryCandidate {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != conn || s.connGeneration != generation || s.pollHandler == nil {
		return nil
	}
	candidates := make([]peerExpiryCandidate, 0, len(s.peers))
	for _, currentPeer := range s.peers {
		if !currentPeer.isConnected || currentPeer.address == nil {
			continue
		}
		candidates = append(candidates, peerExpiryCandidate{
			address: cloneUDPAddress(currentPeer.address), peer: currentPeer,
		})
	}
	return candidates
}

func (s *Server) pollAndWriteConnected(
	ctx context.Context, conn *net.UDPConn, generation uint64,
	candidate peerExpiryCandidate,
) error {
	if candidate.address == nil || candidate.peer == nil ||
		!candidate.peer.applicationResponseMu.TryLock() {
		return nil
	}
	defer candidate.peer.applicationResponseMu.Unlock()
	s.mu.Lock()
	isCurrent := s.conn == conn && s.connGeneration == generation &&
		s.peers[candidate.address.String()] == candidate.peer &&
		candidate.peer.isConnected
	s.mu.Unlock()
	if !isCurrent {
		return nil
	}
	commitCollector := newResponseCommitCollector()
	transport := &responseTransport{
		peer: candidate.peer, ready: make(chan struct{}),
	}
	defer transport.unlock()
	defer transport.release()
	pollContext := context.WithValue(
		ctx, responseCommitContextKey{}, commitCollector,
	)
	pollContext = context.WithValue(
		pollContext, responseTransportContextKey{}, transport,
	)
	// Gameplay polling may scan the world. Collect its application payloads
	// without blocking ACKs or scheduled publications on the outbound lock.
	responses, err := s.pollConnected(pollContext, candidate.address)
	if err != nil {
		return fmt.Errorf("pollHandle: %w", err)
	}
	err = s.lockResponseTransport(pollContext, candidate.address)
	if err != nil {
		return fmt.Errorf("pollOutbound: %w", err)
	}
	s.outboundMu.RLock()
	s.mu.Lock()
	isCurrent = s.conn == conn && s.connGeneration == generation &&
		s.peers[candidate.address.String()] == candidate.peer &&
		candidate.peer.isConnected
	s.mu.Unlock()
	if !isCurrent {
		s.outboundMu.RUnlock()
		return errors.New("pollEpoch: changed")
	}
	encoded, err := s.encodeResponsePayloads(candidate.address, transport.payloads)
	if err != nil {
		s.outboundMu.RUnlock()
		return fmt.Errorf("pollEncode: %w", err)
	}
	responses = append(responses, encoded...)
	for index, response := range responses {
		err = s.writeDatagram(conn, candidate.address, response)
		if err != nil {
			s.outboundMu.RUnlock()
			return fmt.Errorf("pollWrite[%d]: %w", index, err)
		}
		s.observeDatagram(pollContext, ObservationServerToClient, ObservationDatagram, candidate.address, response)
	}
	s.outboundMu.RUnlock()
	err = commitCollector.commit()
	if err != nil {
		return fmt.Errorf("pollCommit: %w", err)
	}
	return nil
}

func (s *Server) notifyExpiredPeers(departures []peerDeparture) {
	if len(departures) == 0 {
		return
	}
	s.mu.Lock()
	handler := s.peerReplaced
	s.mu.Unlock()
	if handler == nil {
		return
	}
	for index, departure := range departures {
		err := invokeCommit(func() {
			handler(departure.address, departure.generation)
		})
		if err != nil {
			s.reportScheduleError(fmt.Errorf(
				"peerExpiryCallback[%d]: %w", index, err,
			))
		}
	}
}
