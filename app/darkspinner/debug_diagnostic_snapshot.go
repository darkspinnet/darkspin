//go:build scenario

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/scenario/desktop"
	"github.com/darkspinnet/darkspin/server/snapshot"
)

type debugDiagnosticSnapshot struct {
	Request         string                    `json:"request"`
	IsComplete      bool                      `json:"is_complete"`
	IsAtomic        bool                      `json:"is_atomic"`
	StartedAt       time.Time                 `json:"started_at"`
	FinishedAt      time.Time                 `json:"finished_at"`
	StateCapturedAt time.Time                 `json:"state_captured_at"`
	Artifacts       []debugDiagnosticArtifact `json:"artifacts"`
}

type debugDiagnosticArtifact struct {
	Role   string `json:"role"`
	Path   string `json:"path"`
	Size   *int64 `json:"size"`
	SHA256 string `json:"sha256"`
}

func captureDebugDiagnosticSnapshot(
	ctx context.Context, host *debugHost, clientManager *debugClientManager,
	client debugClientState, profile debugProfileState, world debugWorldState,
) (debugDiagnosticSnapshot, error) {
	result := debugDiagnosticSnapshot{Artifacts: []debugDiagnosticArtifact{}}
	if !client.IsRunning || client.UserID <= 0 || profile.UserID != client.UserID ||
		!profile.IsAuthenticated || profile.SessionID == "" || profile.GameID == 0 ||
		world.UserID != client.UserID || world.GameID != profile.GameID || !world.IsAvailable {
		return result, errors.New("raw diagnostic requires the live owned gameplay identity")
	}
	// The native control broker scopes a capture to its launch-account token.
	// A second live launch for that account would make process attribution ambiguous.
	for _, owned := range clientManager.List() {
		if owned.UserID == client.UserID && owned.IsRunning && owned.InstanceID != client.InstanceID {
			return result, errors.New("raw diagnostic account has multiple live owned clients")
		}
	}
	dump, dumpErr := host.server.ScenarioDiagnosticDump(ctx, client.UserID)
	result.Request = dump.Request
	result.StartedAt = dump.StartedAt
	result.FinishedAt = dump.CompletedAt
	result.StateCapturedAt = dump.State.CapturedAt
	var failures []error
	if dumpErr != nil {
		failures = append(failures, fmt.Errorf("snapshotDump: %w", dumpErr))
	}
	for _, evidence := range dump.Evidences {
		artifact, artifactErr := debugDiagnosticSnapshotArtifact(host, dump, evidence)
		if artifactErr != nil {
			failures = append(failures, fmt.Errorf("snapshotArtifact: %w", artifactErr))
			continue
		}
		result.Artifacts = append(result.Artifacts, artifact)
	}
	if dump.ClientEvidence.Path == "" {
		failures = append(failures, errors.New("exact requested native snapshot boundary is unavailable"))
	}
	isStateBound := false
	for _, session := range dump.State.Sessions {
		if session.UserID != uint64(client.UserID) {
			continue
		}
		if isStateBound || session.GameID != world.GameID ||
			session.SessionGeneration != world.PeerGeneration ||
			session.TransportGeneration != world.TransportGeneration ||
			session.ZoneGeneration != world.ZoneGeneration ||
			world.Hero == nil || session.DeployedObjectID != world.Hero.ObjectID {
			failures = append(failures, errors.New("raw server snapshot gameplay identity changed"))
			continue
		}
		isStateBound = true
	}
	if !isStateBound || dump.StateEvidence.Path == "" {
		failures = append(failures, errors.New("raw server snapshot lacks the requested owned gameplay identity"))
	}
	current, stateErr := clientManager.State(client.ClientID)
	if stateErr != nil {
		failures = append(failures, fmt.Errorf("snapshotClient: %w", stateErr))
	} else if !current.IsRunning || current.ProcessID != client.ProcessID ||
		current.InstanceID != client.InstanceID || current.UserID != client.UserID ||
		current.ProfileName != client.ProfileName {
		failures = append(failures, errors.New("raw snapshot owned client changed during collection"))
	}
	after, profileErr := host.ProfileState(ctx, client.ProfileName)
	if profileErr != nil {
		failures = append(failures, fmt.Errorf("snapshotProfile: %w", profileErr))
	} else if !after.IsAuthenticated || after.UserID != client.UserID ||
		after.SessionID != profile.SessionID || after.GameID != world.GameID {
		failures = append(failures, errors.New("raw snapshot login or game changed during collection"))
	}
	afterWorld, worldErr := host.server.DebugWorldState(ctx, client.UserID, world.GameID)
	if worldErr != nil {
		failures = append(failures, fmt.Errorf("snapshotWorld: %w", worldErr))
	} else if !afterWorld.IsAvailable || afterWorld.PeerGeneration != world.PeerGeneration ||
		afterWorld.TransportGeneration != world.TransportGeneration || afterWorld.ZoneGeneration != world.ZoneGeneration ||
		afterWorld.Hero == nil || world.Hero == nil || afterWorld.Hero.ObjectID != world.Hero.ObjectID {
		failures = append(failures, errors.New("raw snapshot gameplay epoch or controlled hero changed during collection"))
	}
	result.IsComplete = len(failures) == 0
	if !result.IsComplete {
		return result, fmt.Errorf("snapshotCollect: %w", errors.Join(failures...))
	}
	return result, nil
}

func debugDiagnosticSnapshotArtifact(
	host *debugHost, dump snapshot.ScenarioDump, evidence snapshot.ScenarioEvidence,
) (debugDiagnosticArtifact, error) {
	result := debugDiagnosticArtifact{}
	if dump.Request == "" || filepath.Base(dump.Request) != dump.Request || evidence.Path == "" {
		return result, errors.New("raw diagnostic artifact request or path is unavailable")
	}
	name := filepath.Base(evidence.Path)
	parent := filepath.Join(host.reportDirectory, "snapshots", dump.Request)
	switch name {
	case "server-state.json", "client-memory.jsonl", "client.jsonl", "capture-metadata.json":
	case "raknet.jsonl":
		parent = filepath.Join(filepath.Dir(host.serverTracePath), "snapshots", dump.Request)
	default:
		return result, errors.New("raw diagnostic artifact role is unsupported")
	}
	if !filepath.IsAbs(evidence.Path) ||
		!strings.EqualFold(filepath.Clean(evidence.Path), filepath.Join(parent, name)) {
		return result, errors.New("raw diagnostic artifact escaped the owned report or protocol directory")
	}
	err := desktop.CheckAncestors(evidence.Path)
	if err != nil {
		return result, fmt.Errorf("artifactPath: %w", err)
	}
	result.Role = strings.TrimSuffix(name, ".jsonl")
	result.Role = strings.TrimSuffix(result.Role, ".json")
	result.Path, result.Size, result.SHA256 = evidence.Path, evidence.Size, evidence.SHA256
	return result, nil
}
