package snapshot

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	clientProbePollInterval       = 100 * time.Millisecond
	automaticNPCDriftDistance     = 5.0
	automaticNPCDriftSampleCount  = 3
	automaticStateCaptureDeadline = 500 * time.Millisecond
	minimumDriftCaptureInterval   = 400 * time.Millisecond
)

type clientObjectProbe struct {
	source          string
	networkObjectID uint32
	clientObjectID  uint32
	position        [3]float32
	timeMS          uint64
	line            int
	sampleAt        time.Time
	goal            *[3]float32
	partialGoal     *[3]float32
	flags           uint32
	targetHandle    uint32
	desiredStop     float32
}

type clientTraceSource struct {
	offset        int64
	pending       []byte
	objectMapper  clientObjectMapper
	isInitialized bool
	lineCount     int
}

type clientProbeMonitor struct {
	sourcesByPath map[string]*clientTraceSource
}

type clientObjectDriftFlow struct {
	clientPosition [3]float32
	outlierCount   uint8
	isInitialized  bool
	firstOutlierAt time.Time
	lastSampleAt   time.Time
}

type serverNPCProbe struct {
	actor  Actor
	object ObjectState
}

func newClientProbeMonitor() *clientProbeMonitor {
	return &clientProbeMonitor{
		sourcesByPath: make(map[string]*clientTraceSource),
	}
}

func (e *clientProbeMonitor) poll(traceDirectory string) ([]clientObjectProbe, error) {
	if strings.TrimSpace(traceDirectory) == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(traceDirectory)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("probeDirectory: %w", err)
	}
	probes := make([]clientObjectProbe, 0)
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".jsonl") ||
			strings.EqualFold(entry.Name(), "server.jsonl") {
			continue
		}
		path := filepath.Join(traceDirectory, entry.Name())
		source := e.sourcesByPath[path]
		if source == nil {
			source = &clientTraceSource{
				objectMapper: clientObjectMapper{
					networkObjectIDsByHandle: make(map[uint32]uint32),
					provenanceByHandle:       make(map[uint32]string),
				},
			}
			e.sourcesByPath[path] = source
		}
		currentProbes, pollErr := source.poll(path)
		if pollErr != nil {
			return nil, fmt.Errorf("probeSource[%s]: %w", entry.Name(), pollErr)
		}
		probes = append(probes, currentProbes...)
	}
	return probes, nil
}

func (e *clientTraceSource) poll(path string) ([]clientObjectProbe, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("probeStat: %w", err)
	}
	if fi.Size() < e.offset {
		e.offset = 0
		e.pending = nil
		e.objectMapper = clientObjectMapper{
			networkObjectIDsByHandle: make(map[uint32]uint32),
			provenanceByHandle:       make(map[uint32]string),
		}
		e.isInitialized = false
		e.lineCount = 0
	}
	if time.Since(fi.ModTime()) > 5*time.Second {
		return nil, nil
	}
	r, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("probeOpen: %w", err)
	}
	isPreviouslyInitialized := e.isInitialized
	// Freeze this poll's boundary while the client continues appending. Keep
	// only one record in memory, rather than copying the entire unread trace.
	reader := bufio.NewReader(io.NewSectionReader(r, e.offset, fi.Size()-e.offset))
	// Drift detection consumes only the newest probe for each object. Reduce
	// here too so a delayed poll cannot retain every historical probe.
	latestProbesByObjectID := make(map[uint32]clientObjectProbe)
	for {
		line, readErr := reader.ReadBytes('\n')
		e.offset += int64(len(line))
		if len(e.pending) > 0 {
			e.pending = append(e.pending, line...)
			line = e.pending
		}
		if readErr != nil {
			e.pending = line
			closeErr := r.Close()
			if !errors.Is(readErr, io.EOF) {
				return nil, fmt.Errorf("probeRead: %w", errors.Join(readErr, closeErr))
			}
			if closeErr != nil {
				return nil, fmt.Errorf("probeClose: %w", closeErr)
			}
			break
		}
		e.pending = nil
		probe, isProbe := e.readProbeLine(path, line, isPreviouslyInitialized)
		if !isProbe {
			continue
		}
		current, isFound := latestProbesByObjectID[probe.networkObjectID]
		if isFound && current.timeMS > probe.timeMS {
			continue
		}
		latestProbesByObjectID[probe.networkObjectID] = probe
	}
	e.isInitialized = true
	probes := make([]clientObjectProbe, 0, len(latestProbesByObjectID))
	for _, probe := range latestProbesByObjectID {
		probes = append(probes, probe)
	}
	return probes, nil
}

func (e *clientTraceSource) readProbeLine(
	path string, line []byte, isInitialized bool,
) (clientObjectProbe, bool) {
	e.lineCount++
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return clientObjectProbe{}, false
	}
	event := clientTraceEvent{}
	err := json.Unmarshal(line, &event)
	if err != nil || event.Kind == "" {
		return clientObjectProbe{}, false
	}
	packetID, payloadObjectID := clientApplicationIdentity(event)
	networkObjectID := e.objectMapper.mapEvent(event, packetID, payloadObjectID)
	if !isInitialized || event.Kind != "object_probe" ||
		networkObjectID == 0 || event.ObjectID == 0 || len(event.PositionBits) != 3 {
		return clientObjectProbe{}, false
	}
	position, isValid := decodePosition(event.PositionBits)
	if !isValid {
		return clientObjectProbe{}, false
	}
	probe := clientObjectProbe{
		source:          filepath.Base(path),
		networkObjectID: networkObjectID,
		clientObjectID:  event.ObjectID,
		position:        position,
		timeMS:          event.TimeMS,
		line:            e.lineCount, flags: event.LocomotionFlags,
		targetHandle: event.TargetObjectID,
	}
	if event.SampleUnixNano > 0 {
		probe.sampleAt = time.Unix(0, event.SampleUnixNano).UTC()
	}
	goal, isGoalValid := decodePosition(event.GoalBits)
	if isGoalValid {
		probe.goal = &goal
	}
	partialGoal, isPartialGoalValid := decodePosition(event.PartialGoalBits)
	if isPartialGoalValid {
		probe.partialGoal = &partialGoal
	}
	stop, isStopValid := decodePosition([]uint32{event.DesiredStopBits, 0, 0})
	if isStopValid {
		probe.desiredStop = stop[0]
	}
	return probe, true
}

func (e *Service) pollClientObjectDrift() {
	e.mu.Lock()
	traceDirectory := e.traceDirectory
	e.mu.Unlock()
	probes, err := e.clientMonitor.poll(traceDirectory)
	if err != nil {
		e.logger.Printf("Sync Snapshot client drift probe failed: %v", err)
		return
	}
	if len(probes) == 0 {
		return
	}
	e.mu.Lock()
	mode := e.mode
	provider := e.provider
	e.mu.Unlock()
	if mode == ModeOff || provider == nil {
		return
	}
	// A full state capture holds the gameplay lock. Drift detection only works
	// with a single client and needs samples at most one second apart.
	for _, probe := range probes[1:] {
		if probe.source != probes[0].source {
			return
		}
	}
	requestedAt := time.Now().UTC()
	e.mu.Lock()
	if requestedAt.Sub(e.driftCapturedAt) < minimumDriftCaptureInterval {
		e.mu.Unlock()
		return
	}
	e.driftCapturedAt = requestedAt
	e.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), automaticStateCaptureDeadline)
	state, err := provider.SyncSnapshot(ctx, StateRequest{})
	cancel()
	if err != nil {
		e.logger.Printf("Sync Snapshot authoritative drift probe failed: %v", err)
		return
	}
	requests := e.detectNPCDriftRequests(state, probes)
	if len(requests) == 0 {
		return
	}
	completedAt := time.Now().UTC()
	transport := e.captureTransportDiagnostics(state)
	for _, request := range requests {
		request.triggerState = &state
		request.triggerCapture = stateCapture{
			Status: "complete", RequestedAt: requestedAt, CompletedAt: completedAt,
			DurationMS: float64(completedAt.Sub(requestedAt)) / float64(time.Millisecond),
		}
		request.triggerTransport = transport
		e.retainAutomatic(request)
	}
}

func (e *Service) detectNPCDriftRequests(
	state StateFrame, probes []clientObjectProbe,
) []autoRequest {
	probeSources := make(map[string]struct{})
	for _, probe := range probes {
		probeSources[probe.source] = struct{}{}
	}
	// A client trace source cannot be assigned to one server-side peer until
	// the capture carries an explicit connection identity. Avoid comparing one
	// client's probes with another player's authoritative state in co-op.
	if len(probeSources) != 1 || len(state.Sessions) != 1 {
		return nil
	}
	latestProbesByObjectID := make(map[uint32]clientObjectProbe)
	for _, probe := range probes {
		current, isFound := latestProbesByObjectID[probe.networkObjectID]
		if isFound && current.timeMS > probe.timeMS {
			continue
		}
		latestProbesByObjectID[probe.networkObjectID] = probe
	}
	npcsByObjectID := make(map[uint32]serverNPCProbe)
	for _, session := range state.Sessions {
		actor := Actor{
			UserID: int64(session.UserID), GameID: session.GameID,
			Remote: session.Remote,
		}
		for _, object := range session.Objects {
			if (object.Kind != "npc" && object.Kind != "hero" &&
				object.Kind != "companion" && object.Kind != "projectile") ||
				object.ObjectID == 0 || object.IsDefeated ||
				!object.IsPublished {
				continue
			}
			if _, isFound := npcsByObjectID[object.ObjectID]; isFound {
				continue
			}
			npcsByObjectID[object.ObjectID] = serverNPCProbe{actor: actor, object: object}
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.mode == ModeOff {
		return nil
	}
	requests := make([]autoRequest, 0, 1)
	for objectID, npc := range npcsByObjectID {
		if isClientOrbitPresentedObject(state, npc.object) {
			continue
		}
		probe, isFound := latestProbesByObjectID[objectID]
		if !isFound {
			continue
		}
		sample := newMovementSample(state, state.Sessions[0], npc.object, probe)
		e.retainMovementLocked(sample)
		// A hero's authoritative position is the origin of its current movement
		// intent while the client advances the rendered root toward GoalPosition.
		// Retain those samples for manual diagnosis, but do not treat normal
		// client-side traversal as an automatic position divergence.
		if e.mode != ModeAuto || npc.object.Kind == "hero" {
			continue
		}
		key := movementIdentity(sample)
		fingerprint := key + ":object-position-drift"
		if !sample.IsTimingValid {
			delete(e.clientObjectDriftFlows, key)
			continue
		}
		distance := sample.Distance
		if distance <= sample.AllowedDistance {
			e.resolveAutomaticIncidentLocked(fingerprint, state.CapturedAt)
			delete(e.clientObjectDriftFlows, key)
			continue
		}
		flow := e.clientObjectDriftFlows[key]
		if flow.firstOutlierAt.IsZero() || state.CapturedAt.Sub(flow.lastSampleAt) > time.Second {
			flow = clientObjectDriftFlow{firstOutlierAt: state.CapturedAt}
		}
		flow.lastSampleAt = state.CapturedAt
		flow.clientPosition = probe.position
		flow.isInitialized = true
		if flow.outlierCount < ^uint8(0) {
			flow.outlierCount++
		}
		e.clientObjectDriftFlows[key] = flow
		if flow.outlierCount < automaticNPCDriftSampleCount {
			continue
		}
		if distance <= automaticNPCDriftDistance && state.CapturedAt.Sub(flow.firstOutlierAt) < 2*time.Second {
			continue
		}
		contextText := fmt.Sprintf(
			"client/server %s position divergence object=%d noun=%q distance=%.2f allowance=%.2f client_handle=%d",
			npc.object.Kind, objectID, npc.object.NounName, distance, sample.AllowedDistance,
			probe.clientObjectID,
		)
		category := npc.object.Kind + "_position_drift"
		requests = append(requests, autoRequest{anomaly: anomaly{
			Actor: npc.actor, Context: contextText,
			Fingerprint: fingerprint, ObjectID: objectID,
			Category: category, PeerGeneration: state.Sessions[0].TransportGeneration,
			TriggeredAt: state.CapturedAt, Detector: "object_position_drift",
			Threshold: sample.AllowedDistance, Measured: distance,
		}})
	}
	e.pruneMovementsLocked(state.CapturedAt)
	for key, flow := range e.clientObjectDriftFlows {
		if state.CapturedAt.Sub(flow.lastSampleAt) > time.Second {
			delete(e.clientObjectDriftFlows, key)
		}
	}
	return requests
}

func isClientOrbitPresentedObject(state StateFrame, object ObjectState) bool {
	if strings.EqualFold(object.NounName, "NomadDrone") ||
		strings.EqualFold(object.NounName, "NomadDrone.Noun") {
		return true
	}
	if object.Kind != "companion" || object.ObjectID == 0 {
		return false
	}
	for _, session := range state.Sessions {
		for _, runtime := range session.AbilityRuntimes {
			if runtime.ObjectID == object.ObjectID &&
				strings.EqualFold(runtime.Kind, "field_medic_drone") {
				return true
			}
		}
	}
	return false
}
